package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	enrollmentTTL      = 10 * time.Minute
	enrollmentInterval = 5
	userCodeAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// RequestEnrollmentInput holds parameters for POST /api/v3/enroll.
type RequestEnrollmentInput struct {
	Machine     string
	Account     string
	Kind        string
	RequestedIP string
}

// RequestEnrollmentResult is returned to the enrolling machine.
type RequestEnrollmentResult struct {
	Enrollment domain.Enrollment
	DeviceCode string
	ExpiresIn  int
}

// ExchangeTokenResult is returned once an approved enrollment exchanges its device code.
type ExchangeTokenResult struct {
	Token    string
	Machine  string
	Kind     string
	Replaced bool
}

// EnrollmentService manages the machine device-flow enrollment lifecycle.
type EnrollmentService struct {
	tx       ports.TxManager
	auth     ports.AuthRepository
	machines ports.MachineRepository
	clock    ports.Clock
}

// NewEnrollmentService wires an EnrollmentService with its required ports.
func NewEnrollmentService(
	tx ports.TxManager,
	auth ports.AuthRepository,
	machines ports.MachineRepository,
	clk ports.Clock,
) *EnrollmentService {
	return &EnrollmentService{
		tx:       tx,
		auth:     auth,
		machines: machines,
		clock:    clk,
	}
}

// RequestEnrollment creates a new pending enrollment request and returns the
// user code (to approve) and device code (to exchange for a token).
func (s *EnrollmentService) RequestEnrollment(ctx context.Context, in RequestEnrollmentInput) (RequestEnrollmentResult, error) {
	machineName, refusal := domain.ValidateMachineName(in.Machine)
	if refusal != nil {
		return RequestEnrollmentResult{}, refusal
	}
	account := strings.ToLower(strings.TrimSpace(in.Account))
	if len(account) < 1 || len(account) > 63 {
		return RequestEnrollmentResult{}, domain.InvalidInput(
			apiv3.CodeInvalidAccount,
			"Account login is required for enrollment.",
			"Specify the target account login in the enrollment request.",
			apiv3.FieldProblem{Name: "account", Problem: "must be between 1 and 63 characters"},
		)
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "machine"
	}
	if kind != "machine" && kind != "application" {
		return RequestEnrollmentResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Enrollment kind must be 'machine' or 'application'.",
			"Use kind='machine' or kind='application'.",
			apiv3.FieldProblem{Name: "kind", Problem: "must be machine or application"},
		)
	}

	user, err := s.auth.GetUserByLogin(ctx, account)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RequestEnrollmentResult{}, domain.NotFound(
				apiv3.CodeUnknownAccount,
				fmt.Sprintf("Account %q was not found.", account),
				"Verify the account login and retry.",
			)
		}
		return RequestEnrollmentResult{}, fmt.Errorf("lookup enrollment account %q: %w", account, err)
	}

	deviceCode, err := randomHex(32)
	if err != nil {
		return RequestEnrollmentResult{}, fmt.Errorf("generate device code: %w", err)
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(enrollmentTTL)

	var created domain.Enrollment
	for attempt := 0; attempt < 5; attempt++ {
		userCode, err := randomFromAlphabet(userCodeAlphabet, 6)
		if err != nil {
			return RequestEnrollmentResult{}, err
		}
		ownerID := user.ID
		created, err = s.machines.CreateEnrollment(ctx, domain.Enrollment{
			OwnerUserID:     &ownerID,
			DeviceCodeHash:  SHA256Hex(deviceCode),
			UserCode:        userCode,
			MachineName:     machineName,
			Account:         user.Login,
			Kind:            kind,
			RequestedAt:     now,
			ExpiresAt:       expiresAt,
			RequestedIP:     in.RequestedIP,
			IntervalSeconds: enrollmentInterval,
		})
		if err == nil {
			break
		}
		if !errors.Is(err, domain.ErrConflict) {
			return RequestEnrollmentResult{}, err
		}
	}
	if created.ID == 0 {
		return RequestEnrollmentResult{}, fmt.Errorf("allocate unique enrollment user_code: %w", domain.ErrConflict)
	}

	return RequestEnrollmentResult{
		Enrollment: created,
		DeviceCode: deviceCode,
		ExpiresIn:  int(enrollmentTTL.Seconds()),
	}, nil
}

// GetEnrollmentByCode fetches an enrollment by its 6-character user code.
func (s *EnrollmentService) GetEnrollmentByCode(ctx context.Context, rawCode string) (domain.Enrollment, error) {
	code := domain.NormalizeUserCode(rawCode)
	if len(code) != 6 {
		return domain.Enrollment{}, domain.InvalidInput(
			apiv3.CodeMalformedCode,
			"Enrollment code must be 6 alphanumeric characters.",
			"Check the enrollment code and retry.",
		)
	}
	enr, err := s.machines.GetEnrollmentByUserCode(ctx, code)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Enrollment{}, domain.NotFound(
				apiv3.CodeUnknownCode,
				"Enrollment code was not found.",
				"Verify the code or start a new enrollment.",
			)
		}
		return domain.Enrollment{}, err
	}
	return enr, nil
}

// ApproveEnrollmentOptions holds optional parameters for approving an enrollment.
type ApproveEnrollmentOptions struct {
	Machine string
	Replace bool
}

// ApproveEnrollment marks a pending enrollment as approved by an operator.
func (s *EnrollmentService) ApproveEnrollment(ctx context.Context, actor domain.Actor, rawCode string) (domain.Enrollment, error) {
	return s.ApproveEnrollmentWithOptions(ctx, actor, rawCode, ApproveEnrollmentOptions{})
}

// ApproveEnrollmentWithOptions validates ownership, machine kind, and active-token
// replacement rules before approving a pending enrollment.
func (s *EnrollmentService) ApproveEnrollmentWithOptions(ctx context.Context, actor domain.Actor, rawCode string, opts ApproveEnrollmentOptions) (domain.Enrollment, error) {
	if !actor.CanAdmin() {
		return domain.Enrollment{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Operator privileges are required to approve enrollments.",
			"Authenticate as a platform operator and retry.",
		)
	}
	code := domain.NormalizeUserCode(rawCode)
	if len(code) != 6 {
		return domain.Enrollment{}, domain.InvalidInput(
			apiv3.CodeMalformedCode,
			"Enrollment code must be 6 alphanumeric characters.",
			"Check the enrollment code and retry.",
		)
	}

	now := s.clock.Now().UTC()
	var updated domain.Enrollment
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		enr, err := s.machines.GetEnrollmentByUserCode(txCtx, code)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeUnknownCode,
					"Enrollment code was not found.",
					"Verify the code or start a new enrollment.",
				)
			}
			return err
		}
		if !enr.ExpiresAt.After(now) {
			return domain.NewRefusal(410, apiv3.CodeExpired,
				"This enrollment request has expired.",
				"Start a new enrollment from the machine.",
			)
		}
		if enr.State != "pending" {
			return domain.Conflict(
				apiv3.CodeAlreadyDecided,
				fmt.Sprintf("Enrollment is already in state %q.", enr.State),
				"No further approval is needed.",
			)
		}

		targetMachine := strings.TrimSpace(opts.Machine)
		if targetMachine == "" {
			targetMachine = enr.MachineName
		}
		targetMachine, refusal := domain.ValidateMachineName(targetMachine)
		if refusal != nil {
			return refusal
		}

		// Verify the requested account matches the approving actor's account.
		requestedAccount := strings.ToLower(strings.TrimSpace(enr.Account))
		if requestedAccount == "" {
			return domain.Conflict(
				apiv3.CodeInvalidAccount,
				"This enrollment request does not name the target account.",
				"Deny this code and enroll again with an explicit account login.",
			)
		}
		approverLogin := strings.ToLower(strings.TrimSpace(actor.UserLogin))
		if approverLogin == "" && actor.UserID > 0 {
			if u, uErr := s.auth.GetUserByID(txCtx, actor.UserID); uErr == nil {
				approverLogin = strings.ToLower(strings.TrimSpace(u.Login))
			}
		}
		if approverLogin == "" || requestedAccount != approverLogin {
			return domain.Conflict(
				apiv3.CodeNotSameAccount,
				fmt.Sprintf("This enrollment request targets account %q, not %q.", requestedAccount, approverLogin),
				"Deny this code; the target account must install its own machine.",
			)
		}
		if enr.OwnerUserID != nil && actor.UserID > 0 && *enr.OwnerUserID != actor.UserID {
			return domain.Conflict(
				apiv3.CodeNotSameAccount,
				"This enrollment request belongs to another account.",
				"Deny this code; only the named account owner may approve it.",
			)
		}

		// Check existing machine kind mismatch and active-token replacement guard.
		if actor.UserID > 0 {
			existing, mErr := s.machines.GetMachineByOwnerAndName(txCtx, actor.UserID, targetMachine)
			if mErr == nil {
				if existing.IsOperator {
					return domain.OperatorEntryNotEnrollable()
				}
				if existing.Kind != enr.Kind {
					return domain.Conflict(
						apiv3.CodeMachineMismatch,
						fmt.Sprintf("Machine %q already exists as %q, whereas this request is for %q.", targetMachine, existing.Kind, enr.Kind),
						"Approve under a different machine name or deny the request.",
					)
				}
				if approvalRepo, ok := s.machines.(ports.EnrollmentApprovalRepository); ok {
					back, lErr := approvalRepo.LockMachineReturn(txCtx, existing.ID)
					if lErr != nil {
						return lErr
					}
					if refusal := back.Check(now); refusal != nil {
						return refusal
					}
					hasActive, aErr := approvalRepo.HasActiveMachineToken(txCtx, existing.ID)
					if aErr != nil {
						return aErr
					}
					if hasActive && !opts.Replace {
						return domain.Conflict(
							apiv3.CodeMachineActive,
							fmt.Sprintf("Machine %q already has an active token.", targetMachine),
							"Approve with replace=true to revoke the current token on delivery, or choose another machine name.",
						)
					}
				}
			} else if !errors.Is(mErr, domain.ErrNotFound) {
				return mErr
			}
		}

		decidedBy := actor.UserLogin
		if decidedBy == "" {
			decidedBy = actor.Handle()
		}
		if approvalRepo, ok := s.machines.(ports.EnrollmentApprovalRepository); ok {
			updated, err = approvalRepo.ApproveEnrollmentWithOptions(txCtx, enr.ID, actor.UserID, targetMachine, opts.Replace, decidedBy, now)
		} else {
			updated, err = s.machines.ApproveEnrollment(txCtx, enr.ID, actor.UserID, decidedBy, now)
		}
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Conflict(
				apiv3.CodeAlreadyDecided,
				"Enrollment was already decided.",
				"Refresh the enrollment list.",
			)
		}
		return err
	})
	if err != nil {
		return domain.Enrollment{}, err
	}
	return updated, nil
}

// DenyEnrollment marks a pending enrollment as rejected by an operator.
func (s *EnrollmentService) DenyEnrollment(ctx context.Context, actor domain.Actor, rawCode, reason string) (domain.Enrollment, error) {
	if !actor.CanAdmin() {
		return domain.Enrollment{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Operator privileges are required to deny enrollments.",
			"Authenticate as a platform operator and retry.",
		)
	}
	code := domain.NormalizeUserCode(rawCode)
	now := s.clock.Now().UTC()

	var updated domain.Enrollment
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		enr, err := s.machines.GetEnrollmentByUserCode(txCtx, code)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeUnknownCode,
					"Enrollment code was not found.",
					"Verify the code and retry.",
				)
			}
			return err
		}
		if enr.State != "pending" {
			return domain.Conflict(
				apiv3.CodeAlreadyDecided,
				fmt.Sprintf("Enrollment is already in state %q.", enr.State),
				"No further action is needed.",
			)
		}
		decidedBy := actor.UserLogin
		if decidedBy == "" {
			decidedBy = actor.Handle()
		}
		updated, err = s.machines.DenyEnrollment(txCtx, enr.ID, decidedBy, strings.TrimSpace(reason), now)
		return err
	})
	if err != nil {
		return domain.Enrollment{}, err
	}
	return updated, nil
}

// ExchangeToken exchanges an approved device_code for a freshly minted machine token.
func (s *EnrollmentService) ExchangeToken(ctx context.Context, deviceCode string) (ExchangeTokenResult, error) {
	deviceCode = strings.TrimSpace(deviceCode)
	if deviceCode == "" {
		return ExchangeTokenResult{}, domain.InvalidInput(
			apiv3.CodeInvalidGrant,
			"A device_code is required to exchange an enrollment token.",
			"Provide the device_code returned by POST /api/v3/enroll.",
		)
	}

	now := s.clock.Now().UTC()
	enr, err := s.machines.GetEnrollmentByDeviceCodeHash(ctx, SHA256Hex(deviceCode))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ExchangeTokenResult{}, domain.NotFound(
				apiv3.CodeInvalidGrant,
				"The provided device_code is unknown.",
				"Start a new enrollment via POST /api/v3/enroll.",
			)
		}
		return ExchangeTokenResult{}, err
	}

	_ = s.machines.TouchEnrollmentPoll(ctx, enr.ID, now)

	if !enr.ExpiresAt.After(now) {
		return ExchangeTokenResult{}, domain.NewRefusal(410, apiv3.CodeExpired,
			"This enrollment request has expired.",
			"Start a new enrollment via POST /api/v3/enroll.",
		)
	}
	switch enr.State {
	case "pending":
		return ExchangeTokenResult{}, domain.NewRefusal(400, apiv3.CodeAuthorizationPend,
			"Enrollment is still awaiting operator approval.",
			"Wait for an operator to approve the user_code, then poll again.",
		)
	case "rejected":
		return ExchangeTokenResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"This enrollment request was rejected.",
			"Contact an operator if this was unexpected.",
		)
	case "delivered":
		return ExchangeTokenResult{}, domain.Conflict(
			apiv3.CodeCodeUsed,
			"This enrollment token has already been delivered.",
			"Use the previously issued token or start a new enrollment.",
		)
	case "approved":
		// Proceed to issue token.
	default:
		return ExchangeTokenResult{}, domain.Conflict(
			apiv3.CodeInvalidGrant,
			fmt.Sprintf("Enrollment cannot be exchanged in state %q.", enr.State),
			"Start a new enrollment.",
		)
	}

	if enr.OwnerUserID == nil || *enr.OwnerUserID <= 0 {
		return ExchangeTokenResult{}, fmt.Errorf("approved enrollment %d missing owner_user_id", enr.ID)
	}

	secretPart, err := randomHex(32)
	if err != nil {
		return ExchangeTokenResult{}, fmt.Errorf("generate machine token: %w", err)
	}
	rawToken := "agora2-" + secretPart
	tokenHash := SHA256Hex(rawToken)

	var res ExchangeTokenResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		ownerID := *enr.OwnerUserID
		replaced := false

		machine, err := s.machines.GetMachineByOwnerAndName(txCtx, ownerID, enr.MachineName)
		if err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			machine, err = s.machines.CreateMachine(txCtx, domain.Machine{
				OwnerUserID: ownerID,
				Name:        enr.MachineName,
				Kind:        enr.Kind,
			})
			if err != nil {
				return err
			}
		} else {
			if machine.IsOperator {
				return domain.OperatorEntryNotEnrollable()
			}
			if machine.Kind != enr.Kind {
				return domain.Conflict(
					apiv3.CodeMachineMismatch,
					fmt.Sprintf("Machine %q already exists as %q, whereas this enrollment is for %q.", machine.Name, machine.Kind, enr.Kind),
					"Start a new enrollment with a distinct machine name.",
				)
			}
			approvalRepo, hasApprovalRepo := s.machines.(ports.EnrollmentApprovalRepository)
			hasActive := true
			if hasApprovalRepo {
				back, err := approvalRepo.LockMachineReturn(txCtx, machine.ID)
				if err != nil {
					return err
				}
				var granted time.Time
				if enr.DecidedAt != nil {
					granted = *enr.DecidedAt
				}
				if refusal := back.Check(granted); refusal != nil {
					return refusal
				}
				if back.RetiredAt != nil {
					if err := approvalRepo.BringMachineBack(txCtx, machine.ID, now); err != nil {
						return err
					}
				}
				hasActive, err = approvalRepo.HasActiveMachineToken(txCtx, machine.ID)
				if err != nil {
					return err
				}
			}
			if hasActive {
				if !enr.ReplaceActive {
					return domain.Conflict(
						apiv3.CodeMachineActive,
						fmt.Sprintf("Machine %q already has an active token and replacement was not approved.", machine.Name),
						"Start a new enrollment and approve it with replace=true.",
					)
				}
				replaced = true
				if err := s.machines.RevokeActiveMachineTokens(txCtx, machine.ID, enr.DecidedBy, "replaced", now); err != nil {
					return err
				}
				if hasApprovalRepo {
					if _, err := approvalRepo.EndMachineSessions(txCtx, machine.ID, "token_revoked", now); err != nil {
						return err
					}
				}
			}
		}

		enrID := enr.ID
		if _, err := s.machines.CreateMachineToken(txCtx, domain.MachineToken{
			MachineID:    machine.ID,
			TokenHash:    tokenHash,
			IssuedAt:     now,
			IssuedVia:    "enrollment",
			EnrollmentID: &enrID,
		}); err != nil {
			return err
		}
		if err := s.machines.MarkEnrollmentDelivered(txCtx, enr.ID, now); err != nil {
			return err
		}

		res = ExchangeTokenResult{
			Token:    rawToken,
			Machine:  machine.Name,
			Kind:     machine.Kind,
			Replaced: replaced,
		}
		return nil
	})
	if err != nil {
		return ExchangeTokenResult{}, err
	}
	return res, nil
}
