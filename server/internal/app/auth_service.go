package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	uiSessionTTL            = 30 * 24 * time.Hour
	minCodeLength           = 8
	defaultOrgName          = "Agora"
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

// LoginInput holds parameters for human UI login with a personal code.
type LoginInput struct {
	Login     string
	Code      string
	RemoteIP  string
	UserAgent string
}

// LoginResult holds the authenticated user and new UI cookie token.
type LoginResult struct {
	User        domain.User
	CookieToken string
	ExpiresAt   time.Time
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

	// 1. External guest gateway token takes precedence over ambient browser
	// interface cookies so an authenticated operator opening a guest gateway link
	// is not rejected for missing X-Agora-Interface.
	if creds.rawGatewayToken != "" {
		tokenHash := SHA256Hex(creds.rawGatewayToken)
		gw, err := s.gateways.GetGatewayByTokenHash(ctx, tokenHash)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Actor{}, domain.Unauthorized(
					apiv3.CodeUnknownToken,
					"The provided gateway token is not recognized.",
					"Verify X-Agora-Passerelle or request a new gateway access.",
				)
			}
			return domain.Actor{}, fmt.Errorf("resolve gateway token: %w", err)
		}
		if gw.RevokedAt != nil {
			return domain.Actor{}, domain.Unauthorized(
				apiv3.CodeTokenRevoked,
				"This gateway access has been revoked.",
				"Request a new gateway invitation.",
			)
		}
		if !gw.ExpiresAt.After(now) {
			return domain.Actor{}, domain.Unauthorized(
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
		}, nil
	}

	// 2. Human web interface cookie + X-Agora-Interface: 1
	if creds.rawInterfaceToken != "" {
		if !creds.HasInterfaceHdr {
			return domain.Actor{}, domain.Forbidden(
				apiv3.CodeInterfaceHeaderMiss,
				"The X-Agora-Interface header is required for interface cookie requests.",
				"Include X-Agora-Interface: 1 with the interface session cookie.",
			)
		}
		tokenHash := SHA256Hex(creds.rawInterfaceToken)
		uiSess, user, err := s.auth.GetUISessionByTokenHash(ctx, tokenHash)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Actor{}, domain.Unauthorized(
					apiv3.CodeUnknownToken,
					"The interface session cookie is invalid or unknown.",
					"Sign in again through the web interface.",
				)
			}
			return domain.Actor{}, fmt.Errorf("resolve ui session: %w", err)
		}
		if !uiSess.ExpiresAt.After(now) {
			return domain.Actor{}, domain.Unauthorized(
				apiv3.CodeExpiredToken,
				"The interface session has expired.",
				"Sign in again through the web interface.",
			)
		}
		if user.State != "active" {
			return domain.Actor{}, domain.Forbidden(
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
		}, nil
	}

	// 3. Machine token (+ optional X-Agora-Session)
	if creds.rawMachineToken != "" {
		tokenHash := SHA256Hex(creds.rawMachineToken)
		machine, tok, owner, err := s.machines.GetMachineByTokenHash(ctx, tokenHash)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Actor{}, domain.Unauthorized(
					apiv3.CodeUnknownToken,
					"The provided machine token is not recognized.",
					"Verify X-Agora-Token or enroll this machine again.",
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

		if creds.SessionRef != "" {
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
		}

		return actor, nil
	}

	return domain.Actor{Kind: domain.ActorAnonymous}, nil
}

func (s *AuthService) isValidRotationOverlap(ctx context.Context, machineID int64, tok domain.MachineToken, now time.Time) bool {
	if tok.RevokedAt == nil || !now.Before(tok.RevokedAt.Add(rotatedTokenGracePeriod)) {
		return false
	}
	checker, ok := s.machines.(ports.MachineTokenOverlapChecker)
	if !ok {
		return false
	}
	if tok.RevokedBy == "rotation" && strings.HasPrefix(tok.RevokedReason, "rotation:") {
		rawID := strings.TrimPrefix(tok.RevokedReason, "rotation:")
		successorID, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || successorID <= 0 {
			return false
		}
		active, err := checker.IsMachineTokenActive(ctx, machineID, successorID)
		return err == nil && active
	}
	if tok.RevokedReason == "rotated" {
		active, err := checker.HasActiveMachineToken(ctx, machineID)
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
					"Verify X-Agora-Session or declare a new session.",
				)
			}
			return domain.SessionDetail{}, fmt.Errorf("resolve session %d: %w", id, err)
		}
		return detail, nil
	}
	return domain.SessionDetail{}, domain.Unauthorized(
		apiv3.CodeUnknownSession,
		"The specified session code was not found.",
		"Verify X-Agora-Session or declare a new session.",
	)
}

// Setup bootstraps the first platform administrator, default organization,
// default team, personal code auth factor, and initial UI session cookie.
func (s *AuthService) Setup(ctx context.Context, in SetupInput) (SetupResult, error) {
	login, refusal := domain.ValidateLogin(in.Login)
	if refusal != nil {
		return SetupResult{}, refusal
	}
	email, refusal := domain.ValidateEmail(in.Email)
	if refusal != nil {
		return SetupResult{}, refusal
	}
	if len(in.PersonalCode) < minCodeLength || len(in.PersonalCode) > 160 {
		return SetupResult{}, domain.InvalidInput(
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
	if len(displayName) > 100 {
		displayName = displayName[:100]
	}
	orgName := strings.TrimSpace(in.OrganizationName)
	if orgName == "" {
		orgName = defaultOrgName
	}
	if len(orgName) > 100 {
		orgName = orgName[:100]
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

	var res SetupResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		count, err := s.auth.CountUsers(txCtx)
		if err != nil {
			return err
		}
		if count > 0 {
			return domain.Conflict(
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
			return err
		}

		org, err := s.auth.CreateOrganization(txCtx, orgName)
		if err != nil {
			return err
		}
		if err := s.auth.CreateMembership(txCtx, org.ID, user.ID, "owner"); err != nil {
			return err
		}
		team, err := s.auth.CreateTeam(txCtx, org.ID, "General", true)
		if err != nil {
			return err
		}
		if err := s.auth.AddTeamMember(txCtx, team.ID, user.ID); err != nil {
			return err
		}
		if err := s.auth.UpsertCodeAuthFactor(txCtx, user.ID, codeFactor); err != nil {
			return err
		}
		if err := s.auth.CreateUISession(txCtx, domain.UISession{
			TokenHash: SHA256Hex(rawCookie),
			UserID:    user.ID,
			ShortCode: false,
			CreatedAt: now,
			ExpiresAt: expiresAt,
		}); err != nil {
			return err
		}
		_ = s.auth.RecordUILogin(txCtx, &user.ID, true, in.RemoteIP, ClassifyOrigin(in.RemoteIP), in.UserAgent, "code")

		res = SetupResult{
			User:         user,
			Organization: org,
			Team:         team,
			CookieToken:  rawCookie,
			ExpiresAt:    expiresAt,
		}
		return nil
	})
	if err != nil {
		return SetupResult{}, err
	}
	return res, nil
}

// Login authenticates a human user with their login and personal code.
func (s *AuthService) Login(ctx context.Context, in LoginInput) (LoginResult, error) {
	login := strings.ToLower(strings.TrimSpace(in.Login))
	remoteIP := strings.TrimSpace(in.RemoteIP)
	origin := ClassifyOrigin(remoteIP)

	// Legacy short codes (< minCodeLength characters) are rejected from public
	// origins before any hash derivation or lockout counting.
	if origin != "lan" && isLegacyShortCode(in.Code) {
		return LoginResult{}, domain.Forbidden(
			apiv3.CodeCodeTooShort,
			"Code too short for an external sign-in: set a personal code of at least 8 characters.",
			"Sign in from the local network or reset your personal code on the server.",
		)
	}

	now := s.clock.Now().UTC()
	limitKeys := loginRateLimitKeys(remoteIP, login, origin)
	if remainingSec := s.checkLoginLocked(ctx, limitKeys, now); remainingSec > 0 {
		return LoginResult{}, domain.NewRefusal(
			http.StatusTooManyRequests,
			apiv3.CodeLocked,
			fmt.Sprintf("Too many failed login attempts: UI is locked for %d s.", remainingSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(remainingSec)
	}

	if in.Code == "" {
		if lockSec := s.recordLoginFailure(ctx, limitKeys, now); lockSec > 0 {
			return LoginResult{}, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Invalid login or personal code. UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec)
		}
		return LoginResult{}, domain.Unauthorized(
			apiv3.CodeWrongInterfaceCode,
			"Invalid login or personal code.",
			"Check your credentials and retry.",
		)
	}

	var (
		user domain.User
		err  error
	)
	if login == "" {
		// On single-user instances (login_required: false), the lock screen omits the login field.
		user, err = s.auth.GetSoleActiveUser(ctx)
	} else if strings.Contains(login, "@") {
		if emailRepo, ok := s.auth.(ports.EmailAuthRepository); ok {
			user, err = emailRepo.GetUserByEmail(ctx, login)
		} else {
			err = domain.ErrNotFound
		}
	} else {
		user, err = s.auth.GetUserByLogin(ctx, login)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			_ = s.auth.RecordUILogin(ctx, nil, false, remoteIP, origin, in.UserAgent, "code")
			if lockSec := s.recordLoginFailure(ctx, limitKeys, now); lockSec > 0 {
				return LoginResult{}, domain.NewRefusal(
					http.StatusTooManyRequests,
					apiv3.CodeLocked,
					fmt.Sprintf("Invalid login or personal code. UI locked for %d s.", lockSec),
					"Wait for the lockout period to expire before trying again.",
				).WithRetryAfter(lockSec)
			}
			return LoginResult{}, domain.Unauthorized(
				apiv3.CodeWrongInterfaceCode,
				"Invalid login or personal code.",
				"Check your credentials and retry.",
			)
		}
		return LoginResult{}, fmt.Errorf("lookup login %q: %w", login, err)
	}
	if user.State != "active" {
		return LoginResult{}, domain.Forbidden(
			apiv3.CodeAccountDisabled,
			"This account is suspended.",
			"Contact a platform administrator.",
		)
	}

	// Include the resolved account login in public rate-limit keys so
	// single-user blank-login attempts and explicit login attempts share one
	// public safety-net counter without ever locking out LAN logins.
	limitKeys = loginRateLimitKeys(remoteIP, user.Login, origin)
	if remainingSec := s.checkLoginLocked(ctx, limitKeys, now); remainingSec > 0 {
		return LoginResult{}, domain.NewRefusal(
			http.StatusTooManyRequests,
			apiv3.CodeLocked,
			fmt.Sprintf("Too many failed login attempts: UI is locked for %d s.", remainingSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(remainingSec)
	}

	factorData, err := s.auth.GetCodeAuthFactor(ctx, user.ID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, domain.Unauthorized(
				apiv3.CodeCodeNotSet,
				"No personal code is configured for this account.",
				"Use another authentication factor or contact an administrator.",
			)
		}
		return LoginResult{}, fmt.Errorf("load code factor: %w", err)
	}
	if !verifyPersonalCode(in.Code, factorData) {
		_ = s.auth.RecordUILogin(ctx, &user.ID, false, remoteIP, origin, in.UserAgent, "code")
		if lockSec := s.recordLoginFailure(ctx, limitKeys, now); lockSec > 0 {
			return LoginResult{}, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Invalid login or personal code. UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec)
		}
		return LoginResult{}, domain.Unauthorized(
			apiv3.CodeWrongInterfaceCode,
			"Invalid login or personal code.",
			"Check your credentials and retry.",
		)
	}

	s.clearLoginFailures(ctx, limitKeys)

	rawCookie, err := randomHex(32)
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate ui session token: %w", err)
	}
	expiresAt := now.Add(uiSessionTTL)
	shortCode := isLegacyShortCode(in.Code)

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.auth.CreateUISession(txCtx, domain.UISession{
			TokenHash: SHA256Hex(rawCookie),
			UserID:    user.ID,
			ShortCode: shortCode,
			CreatedAt: now,
			ExpiresAt: expiresAt,
		}); err != nil {
			return err
		}
		_ = s.auth.RecordUILogin(txCtx, &user.ID, true, remoteIP, origin, in.UserAgent, "code")
		return nil
	})
	if err != nil {
		return LoginResult{}, err
	}

	return LoginResult{
		User:        user,
		CookieToken: rawCookie,
		ExpiresAt:   expiresAt,
	}, nil
}

type loginRateLimitKey struct {
	key           string
	maxFailures   int
	failureWindow time.Duration
}

// loginRateLimitKeys builds the active rate-limit buckets for a login attempt.
// The per-IP bucket always uses the strict threshold; the per-login safety net
// is only consulted and incremented for public origins with a high threshold so
// external brute-force attempts can never lock out LAN users.
func loginRateLimitKeys(remoteIP, login, origin string) []loginRateLimitKey {
	keys := make([]loginRateLimitKey, 0, 2)
	if remoteIP != "" {
		keys = append(keys, loginRateLimitKey{
			key:           "login:ip:" + remoteIP,
			maxFailures:   loginMaxFailures,
			failureWindow: loginFailureWindow,
		})
	}
	if origin == "public" && login != "" {
		keys = append(keys, loginRateLimitKey{
			key:           "login:id:" + strings.ToLower(strings.TrimSpace(login)),
			maxFailures:   loginPublicIDMaxFailures,
			failureWindow: loginPublicIDFailureWindow,
		})
	}
	return keys
}

func (s *AuthService) getRateLimit(ctx context.Context, key string, now time.Time) *ports.RateLimitState {
	if s.ephemeral != nil {
		st, err := s.ephemeral.GetRateLimit(ctx, key)
		if err == nil {
			return st
		}
	}
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	st, ok := s.memLimits[key]
	if !ok {
		return nil
	}
	if !st.Until.After(now) && now.Sub(st.UpdatedAt) > loginStateTTL {
		delete(s.memLimits, key)
		return nil
	}
	cp := st
	return &cp
}

func (s *AuthService) deleteRateLimit(ctx context.Context, key string) {
	if s.ephemeral != nil {
		_ = s.ephemeral.DeleteRateLimit(ctx, key)
	}
	s.loginMu.Lock()
	delete(s.memLimits, key)
	s.loginMu.Unlock()
}

func (s *AuthService) checkLoginLocked(ctx context.Context, keys []loginRateLimitKey, now time.Time) int {
	var maxRem time.Duration
	for _, entry := range keys {
		st := s.getRateLimit(ctx, entry.key, now)
		if st != nil && st.Until.After(now) {
			if rem := st.Until.Sub(now); rem > maxRem {
				maxRem = rem
			}
		}
	}
	if maxRem <= 0 {
		return 0
	}
	sec := int((maxRem + time.Second - 1) / time.Second)
	if sec < 1 {
		sec = 1
	}
	return sec
}

func advanceLoginFailureState(st ports.RateLimitState, maxFailures int, window time.Duration, now time.Time) (ports.RateLimitState, time.Duration) {
	if !st.UpdatedAt.IsZero() && now.Sub(st.UpdatedAt) > window {
		st.Failures = 0
	}
	st.Failures++
	st.UpdatedAt = now
	var lockDur time.Duration
	if st.Failures >= maxFailures {
		st.Locks++
		st.Failures = 0
		lockDur = loginBaseLockDur
		for i := 1; i < st.Locks && lockDur < loginMaxLockDur; i++ {
			lockDur *= 2
		}
		if lockDur > loginMaxLockDur {
			lockDur = loginMaxLockDur
		}
		st.Until = now.Add(lockDur)
	}
	return st, lockDur
}

func (s *AuthService) recordLoginFailure(ctx context.Context, keys []loginRateLimitKey, now time.Time) int {
	var maxLock time.Duration
	for _, entry := range keys {
		var lockDur time.Duration
		if s.ephemeral != nil {
			var st ports.RateLimitState
			if existing, err := s.ephemeral.GetRateLimit(ctx, entry.key); err == nil && existing != nil {
				st = *existing
			}
			st, lockDur = advanceLoginFailureState(st, entry.maxFailures, entry.failureWindow, now)
			if err := s.ephemeral.SetRateLimit(ctx, entry.key, st, loginStateTTL); err != nil {
				s.loginMu.Lock()
				s.memLimits[entry.key] = st
				s.loginMu.Unlock()
			}
		} else {
			s.loginMu.Lock()
			st := s.memLimits[entry.key]
			if !st.Until.After(now) && !st.UpdatedAt.IsZero() && now.Sub(st.UpdatedAt) > loginStateTTL {
				st = ports.RateLimitState{}
			}
			st, lockDur = advanceLoginFailureState(st, entry.maxFailures, entry.failureWindow, now)
			s.memLimits[entry.key] = st
			s.loginMu.Unlock()
		}
		if lockDur > maxLock {
			maxLock = lockDur
		}
	}
	if maxLock <= 0 {
		return 0
	}
	return int((maxLock + time.Second - 1) / time.Second)
}

func (s *AuthService) clearLoginFailures(ctx context.Context, keys []loginRateLimitKey) {
	for _, entry := range keys {
		s.deleteRateLimit(ctx, entry.key)
	}
}

// CheckLoginLock returns the remaining lockout duration in seconds for remoteIP
// (and optionally login on public origins), or 0 when not locked.
func (s *AuthService) CheckLoginLock(ctx context.Context, remoteIP, login string) int {
	ip := strings.TrimSpace(remoteIP)
	origin := ClassifyOrigin(ip)
	keys := loginRateLimitKeys(ip, strings.ToLower(strings.TrimSpace(login)), origin)
	if len(keys) == 0 {
		return 0
	}
	return s.checkLoginLocked(ctx, keys, s.clock.Now().UTC())
}

// RecordPasskeyLoginFailure logs a failed passkey sign-in attempt to ui_logins
// and increments the IP/account login lockout counters. Returns the lockout
// duration in seconds when a lockout is triggered, or 0 otherwise.
func (s *AuthService) RecordPasskeyLoginFailure(ctx context.Context, userID *int64, login, remoteIP, userAgent string) int {
	ip := strings.TrimSpace(remoteIP)
	origin := ClassifyOrigin(ip)
	_ = s.auth.RecordUILogin(ctx, userID, false, ip, origin, userAgent, "passkey")
	keys := loginRateLimitKeys(ip, strings.ToLower(strings.TrimSpace(login)), origin)
	if len(keys) == 0 {
		return 0
	}
	return s.recordLoginFailure(ctx, keys, s.clock.Now().UTC())
}

// ClearLoginLock clears active login failure counters for remoteIP (and login on
// public origins) after a successful sign-in.
func (s *AuthService) ClearLoginLock(ctx context.Context, remoteIP, login string) {
	ip := strings.TrimSpace(remoteIP)
	origin := ClassifyOrigin(ip)
	keys := loginRateLimitKeys(ip, strings.ToLower(strings.TrimSpace(login)), origin)
	s.clearLoginFailures(ctx, keys)
}

// UISessionState describes the current browser interface session lock state.
type UISessionState struct {
	Authenticated bool
	SetupRequired bool
	CodeDefined   bool
	LoginRequired bool
	ShortCode     bool
	User          *domain.User
}

// SessionState inspects an optional interface cookie and returns whether the
// browser is authenticated and whether initial instance setup is still needed.
func (s *AuthService) SessionState(ctx context.Context, cookieToken string) (UISessionState, error) {
	userCount, err := s.auth.CountUsers(ctx)
	if err != nil {
		return UISessionState{}, fmt.Errorf("count users: %w", err)
	}
	state := UISessionState{
		SetupRequired: userCount == 0,
		CodeDefined:   userCount > 0,
		LoginRequired: userCount > 1,
	}
	if strings.TrimSpace(cookieToken) == "" {
		return state, nil
	}
	sess, user, err := s.auth.GetUISessionByTokenHash(ctx, SHA256Hex(cookieToken))
	if err != nil {
		return state, nil
	}
	if s.clock.Now().UTC().After(sess.ExpiresAt) || user.State != "active" {
		return state, nil
	}
	state.Authenticated = true
	state.ShortCode = sess.ShortCode
	state.User = &user
	return state, nil
}

// Logout revokes the durable browser interface session associated with cookieToken.
func (s *AuthService) Logout(ctx context.Context, cookieToken string) error {
	trimmed := strings.TrimSpace(cookieToken)
	if trimmed == "" {
		return nil
	}
	return s.auth.DeleteUISessionByTokenHash(ctx, SHA256Hex(trimmed))
}

// VerifyUserCode re-verifies the personal access code of userID for sensitive
// account gestures such as registering or withdrawing a passkey. It applies the
// same off-LAN short-code refusal and IP/account lockout rules as UI sign-in.
func (s *AuthService) VerifyUserCode(ctx context.Context, userID int64, login, code, remoteIP, userAgent string) error {
	ip := strings.TrimSpace(remoteIP)
	origin := ClassifyOrigin(ip)
	if origin != "lan" && isLegacyShortCode(code) {
		return domain.Forbidden(
			apiv3.CodeCodeTooShort,
			"Code too short for an external verification: set a personal code of at least 8 characters.",
			"Perform this action from the local network or reset your personal code on the server.",
		)
	}

	now := s.clock.Now().UTC()
	limitKeys := loginRateLimitKeys(ip, strings.ToLower(strings.TrimSpace(login)), origin)
	if remainingSec := s.checkLoginLocked(ctx, limitKeys, now); remainingSec > 0 {
		return domain.NewRefusal(
			http.StatusTooManyRequests,
			apiv3.CodeLocked,
			fmt.Sprintf("Too many failed attempts: code verification locked for %d s.", remainingSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(remainingSec)
	}

	factorData, err := s.auth.GetCodeAuthFactor(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Conflict(
				apiv3.CodeCodeNotSet,
				"No personal code is configured for this account.",
				"Set a personal access code first.",
			)
		}
		return fmt.Errorf("load code factor: %w", err)
	}
	if !verifyPersonalCode(code, factorData) {
		_ = s.auth.RecordUILogin(ctx, &userID, false, ip, origin, userAgent, "code")
		if lockSec := s.recordLoginFailure(ctx, limitKeys, now); lockSec > 0 {
			return domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Wrong personal code. Too many failed attempts: locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec)
		}
		return domain.Forbidden(
			apiv3.CodeWrongInterfaceCode,
			"Wrong personal code.",
			"Re-enter your personal access code and try again.",
		)
	}
	s.clearLoginFailures(ctx, limitKeys)
	return nil
}

// IssueUISession creates a new durable browser session cookie for an already
// authenticated user (e.g. after WebAuthn passkey verification).
func (s *AuthService) IssueUISession(ctx context.Context, user domain.User, remoteIP, userAgent, method string) (LoginResult, error) {
	if user.State != "active" {
		return LoginResult{}, domain.Forbidden(
			apiv3.CodeAccountDisabled,
			"This account is suspended.",
			"Contact a platform administrator.",
		)
	}
	rawCookie, err := randomHex(32)
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate ui session token: %w", err)
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(uiSessionTTL)
	if method != "passkey" {
		method = "code"
	}
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.auth.CreateUISession(txCtx, domain.UISession{
			TokenHash: SHA256Hex(rawCookie),
			UserID:    user.ID,
			ShortCode: false,
			CreatedAt: now,
			ExpiresAt: expiresAt,
		}); err != nil {
			return err
		}
		_ = s.auth.RecordUILogin(txCtx, &user.ID, true, remoteIP, ClassifyOrigin(remoteIP), userAgent, method)
		return nil
	})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{
		User:        user,
		CookieToken: rawCookie,
		ExpiresAt:   expiresAt,
	}, nil
}
