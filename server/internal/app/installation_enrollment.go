package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// VerifyInstallationCodeResult describes the current eligibility of an installation code.
type VerifyInstallationCodeResult struct {
	State      string
	Linked     string
	MergedInto string
}

// EnrollInstallationResult is returned when an installation code is exchanged for a machine token.
type EnrollInstallationResult struct {
	Token    string
	Machine  string
	Kind     string
	Replaced bool
}

// ConnectorSelfRevokeResult summarizes the outcome of a connector self-revocation request.
type ConnectorSelfRevokeResult struct {
	Revoked       bool
	Machine       string
	Reason        string
	RevokedAt     time.Time
	SessionsEnded int64
}

func unknownInstallationCodeRefusal() *domain.Refusal {
	return domain.NewRefusal(
		400,
		apiv3.RefusalCode("code_unknown"),
		"This installation code does not exist.",
		"Copy the code shown in the web UI, or generate a new one.",
	)
}

func validateInstallationCodeState(usedAt *time.Time, expiresAt, now time.Time) error {
	if usedAt != nil {
		return domain.Conflict(
			apiv3.RefusalCode("code_used"),
			"This installation code has already been used.",
			"Generate a new installation code from the web UI.",
		)
	}
	if !expiresAt.After(now) {
		return domain.NewRefusal(
			410,
			apiv3.RefusalCode("code_expired"),
			"This installation code has expired.",
			"Generate a new installation code from the web UI.",
		)
	}
	return nil
}

func validateEnrollMachineName(rawMachine string) (string, error) {
	machineName, refusal := domain.ValidateMachineName(rawMachine)
	if refusal != nil {
		return "", refusal
	}
	if strings.EqualFold(machineName, "agora") {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidMachine,
			"Machine name 'agora' is reserved for the internal web interface.",
			"Choose a different machine name.",
			apiv3.FieldProblem{Name: "machine", Problem: "is reserved"},
		)
	}
	return machineName, nil
}

func generateEnrollmentMachineToken() (rawToken, tokenHash string, err error) {
	var rnd [32]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", fmt.Errorf("generate machine token: %w", err)
	}
	rawToken = "agora2-" + hex.EncodeToString(rnd[:])
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash = hex.EncodeToString(sum[:])
	return rawToken, tokenHash, nil
}

// VerifyInstallationCode checks whether a hashed installation code is valid and
// reports the state of its linked or requested machine name.
func (s *EnrollmentService) VerifyInstallationCode(ctx context.Context, codeHash, rawMachine string) (VerifyInstallationCodeResult, error) {
	now := s.clock.Now().UTC()
	rec, err := s.machines.GetInstallationCodeByHash(ctx, codeHash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return VerifyInstallationCodeResult{}, unknownInstallationCodeRefusal()
		}
		return VerifyInstallationCodeResult{}, err
	}
	if err := validateInstallationCodeState(rec.UsedAt, rec.ExpiresAt, now); err != nil {
		return VerifyInstallationCodeResult{}, err
	}
	if rec.MachineID != nil {
		if bound, err := s.machines.GetBoundMachineReturnInfo(ctx, *rec.MachineID); err == nil {
			if bound.IsOperator {
				return VerifyInstallationCodeResult{}, domain.OperatorEntryNotEnrollable()
			}
			if refusal := bound.Return.Check(rec.CreatedAt); refusal != nil {
				return VerifyInstallationCodeResult{}, refusal
			}
			return VerifyInstallationCodeResult{
				State:  "linked",
				Linked: bound.Return.Name,
			}, nil
		}
	}

	machineName := strings.TrimSpace(rawMachine)
	if machineName == "" {
		return VerifyInstallationCodeResult{State: "free"}, nil
	}
	machineName, err = validateEnrollMachineName(machineName)
	if err != nil {
		return VerifyInstallationCodeResult{}, err
	}
	if rec.OwnerUserID != nil {
		return s.verifyOwnerMachineState(ctx, *rec.OwnerUserID, machineName)
	}
	return VerifyInstallationCodeResult{State: "free"}, nil
}

func (s *EnrollmentService) verifyOwnerMachineState(ctx context.Context, ownerUserID int64, machineName string) (VerifyInstallationCodeResult, error) {
	isOperator, err := s.machines.IsOwnerOperatorMachineName(ctx, ownerUserID, machineName)
	if err != nil {
		return VerifyInstallationCodeResult{}, err
	}
	if isOperator {
		return VerifyInstallationCodeResult{}, domain.OperatorEntryNotEnrollable()
	}
	mergedInto, found, err := s.machines.FindRetiredMachineMergedTarget(ctx, ownerUserID, machineName)
	if err != nil {
		return VerifyInstallationCodeResult{}, err
	}
	if found {
		return VerifyInstallationCodeResult{
			State:      "retired",
			MergedInto: mergedInto,
		}, nil
	}
	activeCount, _ := s.machines.CountActiveTokensForOwnerMachineName(ctx, ownerUserID, machineName)
	if activeCount > 0 {
		return VerifyInstallationCodeResult{State: "exists"}, nil
	}
	return VerifyInstallationCodeResult{State: "free"}, nil
}

// EnrollInstallation exchanges a valid installation code for a fresh machine token.
func (s *EnrollmentService) EnrollInstallation(ctx context.Context, codeHash, rawMachine, clientIP string) (EnrollInstallationResult, error) {
	now := s.clock.Now().UTC()
	var result EnrollInstallationResult

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, err := s.machines.LockInstallationCodeByHash(txCtx, codeHash)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return unknownInstallationCodeRefusal()
			}
			return err
		}
		if err := validateInstallationCodeState(rec.UsedAt, rec.ExpiresAt, now); err != nil {
			return err
		}

		var (
			machineID   int64
			machineName string
			replaced    bool
		)
		if rec.MachineID != nil {
			machineID, machineName, replaced, err = s.resolveBoundEnrollMachine(txCtx, *rec.MachineID, rec.CreatedAt, now)
		} else {
			machineID, machineName, err = s.resolveUnboundEnrollMachine(txCtx, rec.OwnerUserID, rawMachine, now)
		}
		if err != nil {
			return err
		}

		rawToken, tokHash, err := generateEnrollmentMachineToken()
		if err != nil {
			return err
		}
		tokenID, err := s.machines.InsertEnrollmentMachineToken(txCtx, machineID, tokHash, now)
		if err != nil {
			return err
		}
		if err := s.machines.MarkInstallationCodeUsed(txCtx, rec.ID, now, machineName, clientIP, tokenID); err != nil {
			return err
		}

		result = EnrollInstallationResult{
			Token:    rawToken,
			Machine:  machineName,
			Kind:     "machine",
			Replaced: replaced,
		}
		return nil
	})
	if err != nil {
		return EnrollInstallationResult{}, err
	}
	return result, nil
}

func (s *EnrollmentService) resolveBoundEnrollMachine(ctx context.Context, boundMachineID int64, codeCreatedAt, now time.Time) (int64, string, bool, error) {
	bound, err := s.machines.GetBoundMachineForEnroll(ctx, boundMachineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, "", false, domain.NotFound(
				apiv3.CodeNotFound,
				"Target machine for this installation code no longer exists.",
				"Generate a new installation code.",
			)
		}
		return 0, "", false, err
	}
	if bound.IsOperator {
		return 0, "", false, domain.OperatorEntryNotEnrollable()
	}
	if bound.IsInterface {
		return 0, "", false, domain.Conflict(
			apiv3.CodeInvalidMachine,
			fmt.Sprintf("Machine %q is an internal interface machine and cannot be enrolled with an installation code.", bound.Name),
			"Enroll a regular machine instead.",
		)
	}
	back, err := s.machines.LockMachineReturn(ctx, bound.ID)
	if err != nil {
		return 0, "", false, err
	}
	if refusal := back.Check(codeCreatedAt); refusal != nil {
		return 0, "", false, refusal
	}
	if back.RetiredAt != nil {
		if err := s.machines.BringMachineBack(ctx, bound.ID, now); err != nil {
			return 0, "", false, err
		}
	}
	revokedCount, err := s.machines.RevokeActiveMachineTokensCount(ctx, bound.ID, bound.Name, "replaced by installation code", now)
	if err != nil {
		return 0, "", false, err
	}
	return bound.ID, bound.Name, revokedCount > 0, nil
}

func (s *EnrollmentService) resolveUnboundEnrollMachine(ctx context.Context, ownerUserID *int64, rawMachine string, now time.Time) (int64, string, error) {
	machineName, err := validateEnrollMachineName(rawMachine)
	if err != nil {
		return 0, "", err
	}
	collision, err := s.machines.HasInterfaceMachineNameCollision(ctx, machineName)
	if err != nil {
		return 0, "", err
	}
	if collision {
		return 0, "", domain.Conflict(
			apiv3.CodeInvalidMachine,
			fmt.Sprintf("Machine name %q is reserved for an internal interface machine.", machineName),
			"Choose a different machine name.",
		)
	}
	existing, err := s.machines.FindUnboundMachineForEnroll(ctx, ownerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			machineID, createErr := s.machines.CreateEnrolledMachine(ctx, ownerUserID, machineName, now)
			return machineID, machineName, createErr
		}
		return 0, "", err
	}
	if existing.IsOperator {
		return 0, "", domain.OperatorEntryNotEnrollable()
	}
	if existing.RetiredAt != nil {
		return 0, "", domain.MachineRetiredRefusal(machineName)
	}
	hasActive, err := s.machines.HasActiveMachineToken(ctx, existing.ID)
	if err != nil {
		return 0, "", err
	}
	if hasActive {
		return 0, "", domain.Conflict(
			apiv3.CodeMachineExists,
			fmt.Sprintf("Machine %q already exists with an active token.", machineName),
			"Use a reinstall code explicitly linked to this machine, or choose a different machine name.",
		)
	}
	return existing.ID, machineName, nil
}

// RevokeConnectorSelf revokes all active tokens and ends open sessions for the
// calling connector machine.
func (s *EnrollmentService) RevokeConnectorSelf(ctx context.Context, actor domain.Actor, rawReason string) (ConnectorSelfRevokeResult, error) {
	info, err := s.machines.GetMachineKindAndInterface(ctx, actor.MachineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ConnectorSelfRevokeResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				"Machine not found.",
				"Verify the machine token.",
			)
		}
		return ConnectorSelfRevokeResult{}, err
	}
	if err := ValidateSelfRevoke(actor, info.Kind, info.IsInterface); err != nil {
		return ConnectorSelfRevokeResult{}, err
	}

	reason := strings.TrimSpace(rawReason)
	if reason == "" {
		reason = "revoked by connector"
	}
	reason = domain.TruncateRunes(reason, 300)
	now := s.clock.Now().UTC()

	var (
		revokedCount int64
		endedCount   int64
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		revokedCount, txErr = s.machines.RevokeActiveMachineTokensCount(txCtx, actor.MachineID, actor.MachineName, reason, now)
		if txErr != nil {
			return txErr
		}
		endedCount, txErr = s.machines.EndMachineSessions(txCtx, actor.MachineID, apiv3.SessionEndTokenRevoked, now)
		return txErr
	})
	if err != nil {
		return ConnectorSelfRevokeResult{}, err
	}

	return ConnectorSelfRevokeResult{
		Revoked:       revokedCount > 0,
		Machine:       actor.MachineName,
		Reason:        reason,
		RevokedAt:     now,
		SessionsEnded: endedCount,
	}, nil
}
