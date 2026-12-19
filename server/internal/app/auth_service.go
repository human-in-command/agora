package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

const (
	uiSessionTTL            = 30 * 24 * time.Hour
	minCodeLength           = 8
	defaultOrgName          = "Odea"
	rotatedTokenGracePeriod = 5 * time.Minute
	sessionTouchDebounce    = 60 * time.Second
	sessionTouchCacheCap    = 4096

	loginMaxFailures           = 5
	loginPublicIDMaxFailures   = 1000
	loginFailureWindow         = 15 * time.Minute
	loginPublicIDFailureWindow = 1 * time.Hour
	loginBaseLockDur           = 5 * time.Minute
	loginMaxLockDur            = 1 * time.Hour
	loginStateTTL              = 24 * time.Hour
	statusTooManyRequests      = 429
)

var lanPrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fc00::/7"),
}

// ClassifyOrigin classifies a client IP address as "lan" (loopback, RFC 1918,
// link-local, IPv6 ULA, or Tailscale CGNAT 100.64.0.0/10) or "public".
// Unparseable or empty addresses fail safe to "public".
func ClassifyOrigin(rawIP string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return "public"
	}
	addr = addr.Unmap()
	for _, p := range lanPrefixes {
		if p.Contains(addr) {
			return "lan"
		}
	}
	return "public"
}

func isLegacyShortCode(code string) bool {
	trimmed := strings.TrimSpace(code)
	return trimmed != "" && utf8.RuneCountInString(trimmed) < minCodeLength
}

// AuthCredentials carries raw transport-level authentication inputs extracted
// from an incoming HTTP request.
type AuthCredentials struct {
	MachineToken      domain.RedactedString
	SessionRef        string
	InterfaceCookie   domain.RedactedString
	HasInterfaceHdr   bool
	GatewayToken      domain.RedactedString
	RemoteIP          string
	UserAgent         string
	rawMachineToken   string
	rawInterfaceToken string
	rawGatewayToken   string
}

// NewAuthCredentials constructs AuthCredentials while keeping raw secrets
// unexported for logging safety.
func NewAuthCredentials(machineToken, sessionRef, interfaceCookie string, hasInterfaceHdr bool, gatewayToken, remoteIP, userAgent string) AuthCredentials {
	return AuthCredentials{
		MachineToken:      domain.RedactedString(machineToken),
		SessionRef:        strings.TrimSpace(sessionRef),
		InterfaceCookie:   domain.RedactedString(interfaceCookie),
		HasInterfaceHdr:   hasInterfaceHdr,
		GatewayToken:      domain.RedactedString(gatewayToken),
		RemoteIP:          strings.TrimSpace(remoteIP),
		UserAgent:         strings.TrimSpace(userAgent),
		rawMachineToken:   strings.TrimSpace(machineToken),
		rawInterfaceToken: strings.TrimSpace(interfaceCookie),
		rawGatewayToken:   strings.TrimSpace(gatewayToken),
	}
}

// SetupInput holds parameters for bootstrapping the first platform admin.
type SetupInput struct {
	Login            string
	Email            string
	DisplayName      string
	OrganizationName string
	PersonalCode     string
	RemoteIP         string
	UserAgent        string
}

// SetupResult holds the newly created platform admin, organization, and UI cookie token.
type SetupResult struct {
	User         domain.User
	Organization domain.Organization
	Team         domain.Team
	CookieToken  string
	ExpiresAt    time.Time
}

// AuthService resolves request actors and handles initial setup and UI login.
type AuthService struct {
	tx        ports.TxManager
	auth      ports.AuthRepository
	machines  ports.MachineRepository
	sessions  ports.SessionRepository
	gateways  ports.GatewayRepository
	ephemeral ports.EphemeralStore
	clock     ports.Clock

	touchMu     sync.Mutex
	lastTouched map[int64]time.Time

	loginMu   sync.Mutex
	memLimits map[string]ports.RateLimitState
}

// NewAuthService wires an AuthService with its required ports.
func NewAuthService(
	tx ports.TxManager,
	auth ports.AuthRepository,
	machines ports.MachineRepository,
	sessions ports.SessionRepository,
	gateways ports.GatewayRepository,
	clk ports.Clock,
) *AuthService {
	return &AuthService{
		tx:          tx,
		auth:        auth,
		machines:    machines,
		sessions:    sessions,
		gateways:    gateways,
		clock:       clk,
		lastTouched: make(map[int64]time.Time),
		memLimits:   make(map[string]ports.RateLimitState),
	}
}

// SetEphemeralStore attaches an optional EphemeralStore for distributed login
// brute-force lockout tracking. When unset, an in-memory fallback is used.
func (s *AuthService) SetEphemeralStore(ephemeral ports.EphemeralStore) {
	s.ephemeral = ephemeral
}

// ResolveActor resolves transport credentials into a domain.Actor.
// When no credential is present, ActorAnonymous is returned with a nil error.
func (s *AuthService) ResolveActor(ctx context.Context, creds AuthCredentials) (domain.Actor, error) {
	now := s.clock.Now().UTC()
	if actor, handled, err := s.resolveGatewayActor(ctx, creds, now); handled || err != nil {
		return actor, err
	}
	if actor, handled, err := s.resolveInterfaceActor(ctx, creds, now); handled || err != nil {
		return actor, err
	}
	if creds.rawMachineToken != "" {
		return s.resolveMachineActor(ctx, creds, now)
	}
	return domain.Actor{Kind: domain.ActorAnonymous}, nil
}

// resolveGatewayActor resolves the external guest gateway token, which takes
// precedence over ambient browser interface cookies so an authenticated
// operator opening a guest gateway link is not rejected for missing
// X-Odea-Interface.
func (s *AuthService) resolveGatewayActor(ctx context.Context, creds AuthCredentials, now time.Time) (domain.Actor, bool, error) {
	if creds.rawGatewayToken == "" {
		return domain.Actor{}, false, nil
	}
	tokenHash := SHA256Hex(creds.rawGatewayToken)
	gw, err := s.gateways.GetGatewayByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Actor{}, true, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"The provided gateway token is not recognized.",
				"Verify X-Odea-Passerelle or request a new gateway access.",
			)
		}
		return domain.Actor{}, true, fmt.Errorf("resolve gateway token: %w", err)
	}
	if gw.RevokedAt != nil {
		return domain.Actor{}, true, domain.Unauthorized(
			apiv3.CodeTokenRevoked,
			"This gateway access has been revoked.",
			"Request a new gateway invitation.",
		)
	}
	if !gw.ExpiresAt.After(now) {
		return domain.Actor{}, true, domain.Unauthorized(
			apiv3.CodeExpiredToken,
			"This gateway access has expired.",
			"Request a new gateway invitation.",
		)
	}
	return domain.Actor{
		Kind:            domain.ActorGateway,
		GatewayID:       gw.ID,
		GatewayThreadID: gw.ThreadID,
		AgentID:         gw.AgentID,
	}, true, nil
}

func (s *AuthService) resolveInterfaceActor(ctx context.Context, creds AuthCredentials, now time.Time) (domain.Actor, bool, error) {
	if creds.rawInterfaceToken == "" {
		return domain.Actor{}, false, nil
	}
	if !creds.HasInterfaceHdr {
		// A browser page loaded before a server update can send an older header
		// name. The human reads why and what_to_do; the header stays in details.
		return domain.Actor{}, true, domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"This page is older than the server and can no longer talk to it.",
			"Reload the page.",
		).WithDetails(map[string]any{"required_header": "X-Odea-Interface: 1"})
	}
	tokenHash := SHA256Hex(creds.rawInterfaceToken)
	uiSess, user, err := s.auth.GetUISessionByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Actor{}, true, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"The interface session cookie is invalid or unknown.",
				"Sign in again through the web interface.",
			)
		}
		return domain.Actor{}, true, fmt.Errorf("resolve ui session: %w", err)
	}
	if !uiSess.ExpiresAt.After(now) {
		return domain.Actor{}, true, domain.Unauthorized(
			apiv3.CodeExpiredToken,
			"The interface session has expired.",
			"Sign in again through the web interface.",
		)
	}
	if user.State != "active" {
		return domain.Actor{}, true, domain.Forbidden(
			apiv3.CodeAccountDisabled,
			"This account is suspended.",
			"Contact a platform administrator.",
		)
	}
	return domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        user.ID,
		UserLogin:     user.Login,
		PlatformAdmin: user.PlatformAdmin,
	}, true, nil
}

func (s *AuthService) resolveMachineActor(ctx context.Context, creds AuthCredentials, now time.Time) (domain.Actor, error) {
	tokenHash := SHA256Hex(creds.rawMachineToken)
	machine, tok, owner, err := s.machines.GetMachineByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Actor{}, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"The provided machine token is not recognized.",
				"Verify X-Odea-Token or enroll this machine again.",
			)
		}
		return domain.Actor{}, fmt.Errorf("resolve machine token: %w", err)
	}
	if tok.RevokedAt != nil {
		if !s.isValidRotationOverlap(ctx, machine.ID, tok, now) {
			return domain.Actor{}, domain.Unauthorized(
				apiv3.CodeTokenRevoked,
				"This machine token has been revoked.",
				"Re-enroll the machine to obtain a new token.",
			)
		}
	}
	if machine.RetiredAt != nil {
		return domain.Actor{}, domain.Forbidden(
			apiv3.CodeMachineRetired,
			"This machine has been retired.",
			"Enroll a new machine or reactivate it via an operator.",
		)
	}
	if owner.State != "active" {
		return domain.Actor{}, domain.Forbidden(
			apiv3.CodeAccountDisabled,
			"The owner account for this machine is suspended.",
			"Contact a platform administrator.",
		)
	}

	// Best-effort usage touch; failure should not block the request.
	_ = s.machines.TouchMachineToken(ctx, tok.ID, creds.RemoteIP, now)

	actor := domain.Actor{
		Kind:               domain.ActorMachine,
		UserID:             owner.ID,
		UserLogin:          owner.Login,
		PlatformAdmin:      false,
		MachineID:          machine.ID,
		MachineName:        machine.Name,
		MachineIsInterface: machine.IsInterface,
		LaunchesElsewhere:  machine.LaunchesElsewhere,
	}
	if creds.SessionRef == "" {
		return actor, nil
	}
	return s.attachResolvedSession(ctx, creds, machine, actor, now)
}

func (s *AuthService) attachResolvedSession(ctx context.Context, creds AuthCredentials, machine domain.Machine, actor domain.Actor, now time.Time) (domain.Actor, error) {
	sessDetail, err := s.resolveSessionRef(ctx, creds.SessionRef)
	if err != nil {
		return domain.Actor{}, err
	}
	if sessDetail.MachineID != machine.ID {
		return domain.Actor{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"The requested session does not belong to this machine.",
			"Use a session declared on the authenticated machine.",
		)
	}
	if sessDetail.EndedAt != nil {
		return domain.Actor{}, domain.Unauthorized(
			apiv3.CodeSessionEnded,
			"This session has already ended.",
			"Declare a new session before making requests.",
		)
	}
	// Best-effort debounced last_seen_at refresh so active sessions do not silently expire.
	if s.shouldTouchSession(sessDetail.ID, sessDetail.LastSeenAt, now) {
		_ = s.sessions.TouchSession(ctx, sessDetail.ID, now)
	}
	actor.Kind = domain.ActorSession
	actor.SessionID = sessDetail.ID
	actor.SessionCode = sessDetail.Code
	actor.AgentID = sessDetail.AgentID
	actor.AgentName = sessDetail.AgentName
	actor.AgentType = sessDetail.AgentType
	actor.Repo = sessDetail.Repo
	return actor, nil
}

func (s *AuthService) isValidRotationOverlap(ctx context.Context, machineID int64, tok domain.MachineToken, now time.Time) bool {
	if tok.RevokedAt == nil || !now.Before(tok.RevokedAt.Add(rotatedTokenGracePeriod)) {
		return false
	}
	if tok.RevokedBy == "rotation" && strings.HasPrefix(tok.RevokedReason, "rotation:") {
		rawID := strings.TrimPrefix(tok.RevokedReason, "rotation:")
		successorID, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || successorID <= 0 {
			return false
		}
		active, err := s.machines.IsMachineTokenActive(ctx, machineID, successorID)
		return err == nil && active
	}
	if tok.RevokedReason == "rotated" {
		active, err := s.machines.HasActiveMachineToken(ctx, machineID)
		return err == nil && active
	}
	return false
}

func (s *AuthService) shouldTouchSession(sessionID int64, dbLastSeen, now time.Time) bool {
	if !dbLastSeen.IsZero() && now.Sub(dbLastSeen) < sessionTouchDebounce {
		return false
	}
	s.touchMu.Lock()
	defer s.touchMu.Unlock()
	if s.lastTouched == nil {
		s.lastTouched = make(map[int64]time.Time)
	}
	if prev, ok := s.lastTouched[sessionID]; ok && now.Sub(prev) < sessionTouchDebounce {
		return false
	}
	if len(s.lastTouched) >= sessionTouchCacheCap {
		cutoff := now.Add(-sessionTouchDebounce)
		for id, ts := range s.lastTouched {
			if ts.Before(cutoff) {
				delete(s.lastTouched, id)
			}
		}
		if len(s.lastTouched) >= sessionTouchCacheCap {
			clear(s.lastTouched)
		}
	}
	s.lastTouched[sessionID] = now
	return true
}

func (s *AuthService) resolveSessionRef(ctx context.Context, ref string) (domain.SessionDetail, error) {
	// Resolve by session code first: random 5-character codes can consist solely
	// of digits (2-9), which would otherwise be misread as a numeric session ID.
	detail, err := s.sessions.GetSessionByCode(ctx, ref)
	if err == nil {
		return detail, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.SessionDetail{}, fmt.Errorf("resolve session code %q: %w", ref, err)
	}
	if id, parseErr := strconv.ParseInt(ref, 10, 64); parseErr == nil && id > 0 {
		detail, err := s.sessions.GetSessionByID(ctx, id)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.SessionDetail{}, domain.Unauthorized(
					apiv3.CodeUnknownSession,
					"The specified session was not found.",
					"Verify X-Odea-Session or declare a new session.",
				)
			}
			return domain.SessionDetail{}, fmt.Errorf("resolve session %d: %w", id, err)
		}
		return detail, nil
	}
	return domain.SessionDetail{}, domain.Unauthorized(
		apiv3.CodeUnknownSession,
		"The specified session code was not found.",
		"Verify X-Odea-Session or declare a new session.",
	)
}

// Setup bootstraps the first platform administrator, default organization,
// default team, personal code auth factor, and initial UI session cookie.
func (s *AuthService) Setup(ctx context.Context, in SetupInput) (SetupResult, error) {
	login, email, displayName, orgName, err := validateSetupInput(in)
	if err != nil {
		return SetupResult{}, err
	}
	codeFactor, err := hashPersonalCode(in.PersonalCode)
	if err != nil {
		return SetupResult{}, fmt.Errorf("hash personal code: %w", err)
	}
	rawCookie, err := randomHex(32)
	if err != nil {
		return SetupResult{}, fmt.Errorf("generate ui session token: %w", err)
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(uiSessionTTL)
	return s.runSetupTx(ctx, in, login, email, displayName, orgName, codeFactor, rawCookie, now, expiresAt)
}

func validateSetupInput(in SetupInput) (string, string, string, string, error) {
	login, refusal := domain.ValidateLogin(in.Login)
	if refusal != nil {
		return "", "", "", "", refusal
	}
	email, refusal := domain.ValidateEmail(in.Email)
	if refusal != nil {
		return "", "", "", "", refusal
	}
	if len(in.PersonalCode) < minCodeLength || len(in.PersonalCode) > 160 {
		return "", "", "", "", domain.InvalidInput(
			apiv3.CodeCodeTooShort,
			"Personal code must be between 8 and 160 characters.",
			"Choose a personal code of at least 8 characters.",
			apiv3.FieldProblem{Name: "personal_code", Problem: "must be between 8 and 160 characters"},
		)
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = login
	}
	displayName = domain.TruncateRunes(displayName, 100)
	orgName := strings.TrimSpace(in.OrganizationName)
	if orgName == "" {
		orgName = defaultOrgName
	}
	orgName = domain.TruncateRunes(orgName, 100)
	return login, email, displayName, orgName, nil
}

func (s *AuthService) runSetupTx(ctx context.Context, in SetupInput, login, email, displayName, orgName string, codeFactor []byte, rawCookie string, now, expiresAt time.Time) (SetupResult, error) {
	var res SetupResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		r, txErr := s.setupInitialAdminInTx(txCtx, in, login, email, displayName, orgName, codeFactor, rawCookie, now, expiresAt)
		res = r
		return txErr
	})
	if err != nil {
		return SetupResult{}, err
	}
	return res, nil
}

func (s *AuthService) setupInitialAdminInTx(txCtx context.Context, in SetupInput, login, email, displayName, orgName string, codeFactor []byte, rawCookie string, now, expiresAt time.Time) (SetupResult, error) {
	count, err := s.auth.CountUsers(txCtx)
	if err != nil {
		return SetupResult{}, err
	}
	if count > 0 {
		return SetupResult{}, domain.Conflict(
			apiv3.CodeSetupAlreadyDone,
			"Initial platform setup has already been completed.",
			"Sign in with an existing administrator account instead.",
		)
	}
	user, err := s.auth.CreateUser(txCtx, domain.User{
		Login:         login,
		DisplayName:   displayName,
		Email:         email,
		PlatformAdmin: true,
		State:         "active",
	})
	if err != nil {
		return SetupResult{}, err
	}
	org, err := s.auth.CreateOrganization(txCtx, orgName)
	if err != nil {
		return SetupResult{}, err
	}
	if err := s.auth.CreateMembership(txCtx, org.ID, user.ID, "owner"); err != nil {
		return SetupResult{}, err
	}
	team, err := s.auth.CreateTeam(txCtx, org.ID, "General", true)
	if err != nil {
		return SetupResult{}, err
	}
	if err := s.auth.AddTeamMember(txCtx, team.ID, user.ID); err != nil {
		return SetupResult{}, err
	}
	if err := s.auth.UpsertCodeAuthFactor(txCtx, user.ID, codeFactor); err != nil {
		return SetupResult{}, err
	}
	if err := s.auth.CreateUISession(txCtx, domain.UISession{
		TokenHash: SHA256Hex(rawCookie),
		UserID:    user.ID,
		ShortCode: false,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}); err != nil {
		return SetupResult{}, err
	}
	_ = s.auth.RecordUILogin(txCtx, &user.ID, true, in.RemoteIP, ClassifyOrigin(in.RemoteIP), in.UserAgent, "code")
	return SetupResult{
		User:         user,
		Organization: org,
		Team:         team,
		CookieToken:  rawCookie,
		ExpiresAt:    expiresAt,
	}, nil
}
