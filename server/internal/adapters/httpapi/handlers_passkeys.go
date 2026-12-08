package httpapi

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	passkeyCeremonyTTL       = 5 * time.Minute
	passkeyMaxCeremonies     = 1000
	passkeyRPName            = "Agora"
	passkeyCeremonyKeyPrefix = "webauthn:"
)

type passkeyCeremonyKind string

const (
	ceremonyRegistration   passkeyCeremonyKind = "registration"
	ceremonyAuthentication passkeyCeremonyKind = "authentication"
)

type passkeyCeremony struct {
	Kind      passkeyCeremonyKind `json:"kind"`
	Challenge []byte              `json:"challenge"`
	UserID    int64               `json:"user_id"`
	Label     string              `json:"label"`
	ExpiresAt time.Time           `json:"expires_at"`
}

// passkeyCeremonyStore persists short-lived WebAuthn ceremonies in the shared
// EphemeralStore when configured (cluster-ready via Valkey or PostgreSQL),
// falling back to a process-local map only when EphemeralStore is nil
// (lightweight unit tests).
type passkeyCeremonyStore struct {
	ephemeral ports.EphemeralStore
	mu        sync.Mutex
	items     map[string]passkeyCeremony
}

func newPasskeyCeremonyStore(ephemeral ports.EphemeralStore) *passkeyCeremonyStore {
	return &passkeyCeremonyStore{
		ephemeral: ephemeral,
		items:     make(map[string]passkeyCeremony),
	}
}

func (s *passkeyCeremonyStore) open(ctx context.Context, kind passkeyCeremonyKind, now time.Time, userID int64, label string) (string, []byte, error) {
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return "", nil, err
	}
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return "", nil, err
	}
	id := hex.EncodeToString(idBytes[:])
	ceremony := passkeyCeremony{
		Kind:      kind,
		Challenge: challenge,
		UserID:    userID,
		Label:     label,
		ExpiresAt: now.Add(passkeyCeremonyTTL),
	}

	if s.ephemeral != nil {
		payload, err := json.Marshal(ceremony)
		if err != nil {
			return "", nil, err
		}
		if err := s.ephemeral.SetKV(ctx, passkeyCeremonyKeyPrefix+id, payload, passkeyCeremonyTTL); err != nil {
			return "", nil, err
		}
		return id, challenge, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.items {
		if !v.ExpiresAt.After(now) {
			delete(s.items, k)
		}
	}
	if len(s.items) >= passkeyMaxCeremonies {
		for k := range s.items {
			delete(s.items, k)
			if len(s.items) < passkeyMaxCeremonies {
				break
			}
		}
	}
	s.items[id] = ceremony
	return id, challenge, nil
}

func (s *passkeyCeremonyStore) take(ctx context.Context, id string, kind passkeyCeremonyKind, now time.Time) (passkeyCeremony, bool) {
	if id == "" {
		return passkeyCeremony{}, false
	}
	if s.ephemeral != nil {
		raw, ok, err := s.ephemeral.GetAndDeleteKV(ctx, passkeyCeremonyKeyPrefix+id)
		if err != nil || !ok {
			return passkeyCeremony{}, false
		}
		var c passkeyCeremony
		if err := json.Unmarshal(raw, &c); err != nil {
			return passkeyCeremony{}, false
		}
		if c.Kind != kind || !c.ExpiresAt.After(now) {
			return passkeyCeremony{}, false
		}
		return c, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.items[id]
	if !ok {
		return passkeyCeremony{}, false
	}
	delete(s.items, id)
	if c.Kind != kind || !c.ExpiresAt.After(now) {
		return passkeyCeremony{}, false
	}
	return c, true
}

func (rt *Router) registerPasskeyRoutes() {
	// Public passkey sign-in routes
	rt.mux.HandleFunc("POST /api/v3/ui/login/passkey/options", rt.handlePasskeyLoginOptions)
	rt.mux.HandleFunc("POST /api/v3/ui/login/passkey/verify", rt.handlePasskeyLoginVerify)

	// Authenticated passkey management routes
	rt.mux.HandleFunc("POST /api/v3/ui/passkeys/options", rt.handlePasskeyRegisterOptions)
	rt.mux.HandleFunc("POST /api/v3/ui/passkeys/register", rt.handlePasskeyRegister)
	rt.mux.HandleFunc("PATCH /api/v3/ui/passkeys/{factor_id}", rt.handlePasskeyRename)
	rt.mux.HandleFunc("POST /api/v3/ui/passkeys/{factor_id}/withdraw", rt.handlePasskeyWithdraw)
	rt.mux.HandleFunc("POST /api/v3/ui/auth-factors/alerts/{alert_id}/seen", rt.handleAuthFactorAlertSeen)
}

func (rt *Router) effectivePasskeyRPID(r *http.Request) string {
	if rp := strings.TrimSpace(rt.deps.PasskeyRPID); rp != "" {
		return rp
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" {
		return "localhost"
	}
	return host
}

func (rt *Router) effectivePasskeyOrigin(r *http.Request) string {
	if orig := strings.TrimSpace(rt.deps.PasskeyOrigin); orig != "" {
		return orig
	}
	return "https://" + rt.effectivePasskeyRPID(r)
}

func (rt *Router) passkeysAvailable(r *http.Request) bool {
	https := isHTTPSRequest(r)
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimRight(strings.TrimSpace(strings.ToLower(host)), ".")
	isLoopback := host == "localhost" || host == "127.0.0.1"

	if rp := strings.TrimRight(strings.TrimSpace(strings.ToLower(rt.deps.PasskeyRPID)), "."); rp != "" {
		if rp == "localhost" && isLoopback {
			return true
		}
		if !https {
			return false
		}
		return host == rp || strings.HasSuffix(host, "."+rp)
	}
	if https {
		return true
	}
	return isLoopback
}

func (rt *Router) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if !rt.passkeysAvailable(r) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Agora over HTTPS."))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	ceremonyID, challenge, err := rt.passkeys.open(r.Context(), ceremonyAuthentication, now, 0, "")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("open passkey login ceremony: %w", err))
		return
	}
	rpID := rt.effectivePasskeyRPID(r)
	opts := map[string]any{
		"challenge":        base64.RawURLEncoding.EncodeToString(challenge),
		"timeout":          int(passkeyCeremonyTTL.Milliseconds()),
		"rpId":             rpID,
		"userVerification": "required",
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"ceremony": ceremonyID,
		"options":  opts,
	})
}

func (rt *Router) handlePasskeyLoginVerify(w http.ResponseWriter, r *http.Request) {
	if !rt.passkeysAvailable(r) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Agora over HTTPS."))
		return
	}
	var body struct {
		Ceremony   string             `json:"ceremony"`
		Credential webauthnCredential `json:"credential"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ip := clientIP(r)
	ua := r.UserAgent()
	if rt.deps.Auth != nil {
		if lockSec := rt.deps.Auth.CheckLoginLock(r.Context(), ip, ""); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Too many failed attempts: UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
	}
	now := rt.deps.Clock.Now().UTC()
	c, ok := rt.passkeys.take(r.Context(), strings.TrimSpace(body.Ceremony), ceremonyAuthentication, now)
	if !ok {
		if rt.deps.Auth != nil {
			if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), nil, "", ip, ua); lockSec > 0 {
				WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
					http.StatusTooManyRequests,
					apiv3.CodeLocked,
					fmt.Sprintf("Passkey ceremony rejected. Too many failed attempts: UI locked for %d s.", lockSec),
					"Wait for the lockout period to expire before trying again.",
				).WithRetryAfter(lockSec))
				return
			}
		}
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized("unknown_ceremony", "Passkey ceremony is unknown or expired.", "Restart sign-in."))
		return
	}
	credID := strings.TrimSpace(body.Credential.RawID)
	if credID == "" {
		credID = strings.TrimSpace(body.Credential.ID)
	}
	if credID == "" || rt.deps.DB == nil || rt.deps.Auth == nil {
		if rt.deps.Auth != nil {
			if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), nil, "", ip, ua); lockSec > 0 {
				WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
					http.StatusTooManyRequests,
					apiv3.CodeLocked,
					fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
					"Wait for the lockout period to expire before trying again.",
				).WithRetryAfter(lockSec))
				return
			}
		}
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized("passkey_rejected", "Passkey verification failed.", "Try again or sign in with your access code."))
		return
	}

	var (
		factorID int64
		user     domain.User
		rawData  []byte
	)
	err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT af.id, af.data,
		       u.id, u.login, u.display_name, u.email, u.platform_admin, u.state, u.created_at
		FROM auth_factors af
		JOIN users u ON u.id = af.user_id
		WHERE af.kind = 'passkey' AND af.credential_id = $1
	`, credID).Scan(
		&factorID, &rawData,
		&user.ID, &user.Login, &user.DisplayName, &user.Email,
		&user.PlatformAdmin, &user.State, &user.CreatedAt,
	)
	if err != nil {
		if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), nil, "", ip, ua); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized("passkey_rejected", "Passkey was not recognized.", "Try another passkey or sign in with your access code."))
		return
	}
	if lockSec := rt.deps.Auth.CheckLoginLock(r.Context(), ip, user.Login); lockSec > 0 {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusTooManyRequests,
			apiv3.CodeLocked,
			fmt.Sprintf("Too many failed attempts: UI locked for %d s.", lockSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(lockSec))
		return
	}
	if user.State != "active" {
		if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), &user.ID, user.Login, ip, ua); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeAccountDisabled, "This account is suspended.", "Contact a platform administrator."))
		return
	}

	var stored passkeyStoredData
	if err := json.Unmarshal(rawData, &stored); err != nil {
		if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), &user.ID, user.Login, ip, ua); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized("passkey_rejected", "Stored passkey data is invalid.", "Sign in with your access code."))
		return
	}

	newSignCount, backedUp, err := verifyWebAuthnAssertion(
		body.Credential,
		c.Challenge,
		rt.effectivePasskeyRPID(r),
		rt.effectivePasskeyOrigin(r),
		stored.PublicKeyCOSE,
		stored.SignCount,
	)
	if err != nil {
		if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), &user.ID, user.Login, ip, ua); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized("passkey_rejected", "Passkey verification failed.", "Try again or sign in with your access code."))
		return
	}

	rt.deps.Auth.ClearLoginLock(r.Context(), ip, user.Login)

	stored.SignCount = newSignCount
	stored.BackedUp = backedUp
	updatedData, _ := json.Marshal(stored)
	_, _ = rt.deps.DB.Exec(r.Context(), `
		UPDATE auth_factors SET data = $1, last_used_at = $2 WHERE id = $3
	`, updatedData, now, factorID)

	loginRes, err := rt.deps.Auth.IssueUISession(r.Context(), user, ip, ua, "passkey")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	setInterfaceCookie(w, r, loginRes.CookieToken, loginRes.ExpiresAt)
	WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"expires_in_s":  int(loginRes.ExpiresAt.Sub(now).Seconds()),
		"user": map[string]any{
			"id":             user.ID,
			"login":          user.Login,
			"display_name":   user.DisplayName,
			"email":          user.Email,
			"platform_admin": user.PlatformAdmin,
			"code_court":     false,
		},
	})
}

func (rt *Router) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.passkeysAvailable(r) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Agora over HTTPS."))
		return
	}
	var body struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Auth != nil {
		if err := rt.deps.Auth.VerifyUserCode(r.Context(), actor.UserID, actor.UserLogin, body.Code, clientIP(r), r.UserAgent()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}

	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "Passkey"
	}
	if len(label) > 60 {
		label = label[:60]
	}

	userName := actor.UserLogin
	displayName := actor.UserLogin
	exclude := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		var email, dname string
		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT email, display_name FROM users WHERE id = $1`, actor.UserID).Scan(&email, &dname); err == nil {
			if email != "" {
				userName = email
			}
			if dname != "" {
				displayName = dname
			}
		}
		if rows, err := rt.deps.DB.Query(r.Context(), `SELECT credential_id FROM auth_factors WHERE user_id = $1 AND kind = 'passkey' AND credential_id IS NOT NULL`, actor.UserID); err == nil {
			for rows.Next() {
				var cid string
				if rows.Scan(&cid) == nil && cid != "" {
					exclude = append(exclude, map[string]any{"type": "public-key", "id": cid})
				}
			}
			rows.Close()
		}
	}

	now := rt.deps.Clock.Now().UTC()
	ceremonyID, challenge, err := rt.passkeys.open(r.Context(), ceremonyRegistration, now, actor.UserID, label)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("open passkey registration ceremony: %w", err))
		return
	}

	userHandle := []byte(fmt.Sprintf("agora-user-%d", actor.UserID))
	rpID := rt.effectivePasskeyRPID(r)

	opts := map[string]any{
		"rp": map[string]any{
			"id":   rpID,
			"name": passkeyRPName,
		},
		"user": map[string]any{
			"id":          base64.RawURLEncoding.EncodeToString(userHandle),
			"name":        userName,
			"displayName": displayName,
		},
		"challenge": base64.RawURLEncoding.EncodeToString(challenge),
		"pubKeyCredParams": []map[string]any{
			{"type": "public-key", "alg": -7},   // ES256
			{"type": "public-key", "alg": -8},   // EdDSA
			{"type": "public-key", "alg": -257}, // RS256
		},
		"timeout": int(passkeyCeremonyTTL.Milliseconds()),
		"authenticatorSelection": map[string]any{
			"residentKey":      "required",
			"userVerification": "required",
		},
		"attestation":        "none",
		"excludeCredentials": exclude,
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"ceremony": ceremonyID,
		"options":  opts,
	})
}

func (rt *Router) handlePasskeyRegister(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.passkeysAvailable(r) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Agora over HTTPS."))
		return
	}
	var body struct {
		Ceremony   string             `json:"ceremony"`
		Credential webauthnCredential `json:"credential"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	c, ok := rt.passkeys.take(r.Context(), strings.TrimSpace(body.Ceremony), ceremonyRegistration, now)
	if !ok || c.UserID != actor.UserID {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput("unknown_ceremony", "Passkey registration ceremony is unknown or expired.", "Restart passkey registration."))
		return
	}

	reg, err := verifyWebAuthnRegistration(
		body.Credential,
		c.Challenge,
		rt.effectivePasskeyRPID(r),
		rt.effectivePasskeyOrigin(r),
	)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput("passkey_rejected", "Passkey registration response is invalid.", "Try registering the passkey again.").WithCause(err))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	storedJSON, _ := json.Marshal(passkeyStoredData{
		PublicKeyCOSE: base64.RawURLEncoding.EncodeToString(reg.PublicKeyCOSE),
		SignCount:     reg.SignCount,
		AAGUID:        reg.AAGUID,
		BackedUp:      reg.BackedUp,
		Transports:    body.Credential.Response.Transports,
	})
	credIDB64 := base64.RawURLEncoding.EncodeToString(reg.CredentialID)

	var factorID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO auth_factors (user_id, kind, data, label, credential_id, created_at)
		VALUES ($1, 'passkey', $2, $3, $4, $5)
		RETURNING id
	`, actor.UserID, storedJSON, c.Label, credIDB64, now).Scan(&factorID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkey_already_registered", "This passkey is already registered.", "No action needed."))
		return
	}

	ip := clientIP(r)
	origin := app.ClassifyOrigin(ip)
	if len(ip) > 64 {
		ip = ip[:64]
	}
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO ui_factor_alerts (user_id, at, action, kind, label, ip, origin, browser)
		VALUES ($1, $2, 'added', 'passkey', $3, $4, $5, $6)
	`, actor.UserID, now, c.Label, ip, origin, ua)

	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":    factorID,
		"label": c.Label,
	})
}

func (rt *Router) handlePasskeyRename(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	factorID, err := parsePositiveID(r.PathValue("factor_id"), "factor_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" || len(label) > 60 || strings.ContainsAny(label, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Passkey label must be 1..60 single-line characters.", "Provide a valid label."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE auth_factors SET label = $1
		WHERE id = $2 AND user_id = $3 AND kind = 'passkey'
	`, label, factorID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("rename passkey %d: %w", factorID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Passkey not found.", "Reload your sign-in methods."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":    factorID,
		"label": label,
	})
}

func (rt *Router) handlePasskeyWithdraw(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	factorID, err := parsePositiveID(r.PathValue("factor_id"), "factor_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Auth != nil {
		if err := rt.deps.Auth.VerifyUserCode(r.Context(), actor.UserID, actor.UserLogin, body.Code, clientIP(r), r.UserAgent()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var totalFactors int64
	_ = rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM auth_factors WHERE user_id = $1`, actor.UserID).Scan(&totalFactors)
	if totalFactors <= 1 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("last_auth_factor", "Cannot withdraw the last remaining authentication factor.", "Keep at least one sign-in method."))
		return
	}

	var label *string
	err = rt.deps.DB.QueryRow(r.Context(), `
		DELETE FROM auth_factors
		WHERE id = $1 AND user_id = $2 AND kind = 'passkey'
		RETURNING label
	`, factorID, actor.UserID).Scan(&label)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Passkey not found.", "Reload your sign-in methods."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("withdraw passkey %d: %w", factorID, err))
		return
	}

	ip := clientIP(r)
	origin := app.ClassifyOrigin(ip)
	if len(ip) > 64 {
		ip = ip[:64]
	}
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO ui_factor_alerts (user_id, at, action, kind, label, ip, origin, browser)
		VALUES ($1, $2, 'removed', 'passkey', $3, $4, $5, $6)
	`, actor.UserID, rt.deps.Clock.Now().UTC(), label, ip, origin, ua)

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":        factorID,
		"withdrawn": true,
	})
}

func (rt *Router) handleAuthFactorAlertSeen(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	alertID, err := parsePositiveID(r.PathValue("alert_id"), "alert_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE ui_factor_alerts SET seen_at = $1
		WHERE id = $2 AND user_id = $3
	`, rt.deps.Clock.Now().UTC(), alertID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark alert seen %d: %w", alertID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Reload For You."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": alertID})
}

// --- Pure Go WebAuthn CBOR / COSE Verifier ---

type webauthnCredential struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string   `json:"clientDataJSON"`
		AttestationObject string   `json:"attestationObject"`
		AuthenticatorData string   `json:"authenticatorData"`
		Signature         string   `json:"signature"`
		UserHandle        string   `json:"userHandle"`
		Transports        []string `json:"transports"`
	} `json:"response"`
}

type passkeyStoredData struct {
	PublicKeyCOSE string   `json:"public_key"`
	SignCount     uint32   `json:"sign_count"`
	AAGUID        string   `json:"aaguid"`
	BackedUp      bool     `json:"backed_up"`
	Transports    []string `json:"transports,omitempty"`
}

type webauthnClientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

type verifiedRegistration struct {
	CredentialID  []byte
	PublicKeyCOSE []byte
	SignCount     uint32
	AAGUID        string
	BackedUp      bool
}

func verifyClientData(b64 string, expectedType string, expectedChallenge []byte, expectedOrigin string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("decode clientDataJSON: %w", err)
	}
	var cd webauthnClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return nil, fmt.Errorf("unmarshal clientDataJSON: %w", err)
	}
	if cd.Type != expectedType {
		return nil, fmt.Errorf("unexpected clientData type %q", cd.Type)
	}
	gotChallenge, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil || subtle.ConstantTimeCompare(gotChallenge, expectedChallenge) != 1 {
		return nil, errors.New("challenge mismatch")
	}
	if expectedOrigin != "" && !strings.EqualFold(strings.TrimRight(cd.Origin, "/"), strings.TrimRight(expectedOrigin, "/")) {
		return nil, fmt.Errorf("origin mismatch: got %q want %q", cd.Origin, expectedOrigin)
	}
	return raw, nil
}

func verifyWebAuthnRegistration(cred webauthnCredential, challenge []byte, rpID, origin string) (verifiedRegistration, error) {
	if _, err := verifyClientData(cred.Response.ClientDataJSON, "webauthn.create", challenge, origin); err != nil {
		return verifiedRegistration{}, err
	}
	attBytes, err := base64.RawURLEncoding.DecodeString(cred.Response.AttestationObject)
	if err != nil {
		return verifiedRegistration{}, fmt.Errorf("decode attestationObject: %w", err)
	}
	dec := &cborDecoder{data: attBytes}
	topVal, err := dec.decode()
	if err != nil {
		return verifiedRegistration{}, fmt.Errorf("decode attestation CBOR: %w", err)
	}
	topMap, ok := topVal.(map[any]any)
	if !ok {
		return verifiedRegistration{}, errors.New("attestationObject is not a CBOR map")
	}
	authData, ok := topMap["authData"].([]byte)
	if !ok || len(authData) < 37 {
		return verifiedRegistration{}, errors.New("missing or short authData")
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return verifiedRegistration{}, errors.New("rpIdHash mismatch")
	}
	flags := authData[32]
	if flags&0x01 == 0 {
		return verifiedRegistration{}, errors.New("user present flag not set")
	}
	if flags&0x04 == 0 {
		return verifiedRegistration{}, errors.New("user verified flag not set")
	}
	if flags&0x40 == 0 {
		return verifiedRegistration{}, errors.New("attested credential data flag not set")
	}
	backedUp := (flags & 0x10) != 0
	signCount := binary.BigEndian.Uint32(authData[33:37])

	if len(authData) < 55 {
		return verifiedRegistration{}, errors.New("truncated attested credential data")
	}
	aaguid := hex.EncodeToString(authData[37:53])
	credIDLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if len(authData) < 55+credIDLen+1 {
		return verifiedRegistration{}, errors.New("truncated credential ID or public key")
	}
	credID := append([]byte(nil), authData[55:55+credIDLen]...)
	pubKeyCOSE := append([]byte(nil), authData[55+credIDLen:]...)

	// Ensure the COSE public key parses cleanly into a supported crypto.PublicKey.
	if _, _, err := parseCOSEPublicKey(pubKeyCOSE); err != nil {
		return verifiedRegistration{}, fmt.Errorf("invalid COSE public key: %w", err)
	}

	return verifiedRegistration{
		CredentialID:  credID,
		PublicKeyCOSE: pubKeyCOSE,
		SignCount:     signCount,
		AAGUID:        aaguid,
		BackedUp:      backedUp,
	}, nil
}

func verifyWebAuthnAssertion(cred webauthnCredential, challenge []byte, rpID, origin, pubKeyCOSEB64 string, prevSignCount uint32) (uint32, bool, error) {
	clientDataRaw, err := verifyClientData(cred.Response.ClientDataJSON, "webauthn.get", challenge, origin)
	if err != nil {
		return 0, false, err
	}
	authData, err := base64.RawURLEncoding.DecodeString(cred.Response.AuthenticatorData)
	if err != nil || len(authData) < 37 {
		return 0, false, errors.New("invalid authenticatorData")
	}
	sig, err := base64.RawURLEncoding.DecodeString(cred.Response.Signature)
	if err != nil || len(sig) == 0 {
		return 0, false, errors.New("invalid signature")
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return 0, false, errors.New("rpIdHash mismatch")
	}
	flags := authData[32]
	if flags&0x01 == 0 || flags&0x04 == 0 {
		return 0, false, errors.New("UP/UV flags required")
	}
	backedUp := (flags & 0x10) != 0
	signCount := binary.BigEndian.Uint32(authData[33:37])
	if (prevSignCount > 0 || signCount > 0) && signCount <= prevSignCount {
		return 0, false, errors.New("sign count did not advance")
	}

	pubKeyCOSE, err := base64.RawURLEncoding.DecodeString(pubKeyCOSEB64)
	if err != nil {
		return 0, false, errors.New("decode stored COSE key")
	}
	pubKey, alg, err := parseCOSEPublicKey(pubKeyCOSE)
	if err != nil {
		return 0, false, err
	}

	clientHash := sha256.Sum256(clientDataRaw)
	signed := make([]byte, 0, len(authData)+len(clientHash))
	signed = append(signed, authData...)
	signed = append(signed, clientHash[:]...)

	switch alg {
	case -7: // ES256
		ecPub, ok := pubKey.(*ecdsa.PublicKey)
		if !ok {
			return 0, false, errors.New("expected ECDSA public key")
		}
		digest := sha256.Sum256(signed)
		if !ecdsa.VerifyASN1(ecPub, digest[:], sig) {
			return 0, false, errors.New("ES256 signature verification failed")
		}
	case -8: // EdDSA
		edPub, ok := pubKey.(ed25519.PublicKey)
		if !ok {
			return 0, false, errors.New("expected Ed25519 public key")
		}
		if !ed25519.Verify(edPub, signed, sig) {
			return 0, false, errors.New("EdDSA signature verification failed")
		}
	case -257: // RS256
		rsaPub, ok := pubKey.(*rsa.PublicKey)
		if !ok {
			return 0, false, errors.New("expected RSA public key")
		}
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], sig); err != nil {
			return 0, false, errors.New("RS256 signature verification failed")
		}
	default:
		return 0, false, fmt.Errorf("unsupported COSE algorithm %d", alg)
	}

	return signCount, backedUp, nil
}

func parseCOSEPublicKey(raw []byte) (crypto.PublicKey, int64, error) {
	dec := &cborDecoder{data: raw}
	val, err := dec.decode()
	if err != nil {
		return nil, 0, err
	}
	m, ok := val.(map[any]any)
	if !ok {
		return nil, 0, errors.New("COSE key is not a map")
	}
	kty, ok := cborInt(m[int64(1)])
	if !ok {
		return nil, 0, errors.New("missing COSE kty")
	}
	alg, ok := cborInt(m[int64(3)])
	if !ok {
		return nil, 0, errors.New("missing COSE alg")
	}

	switch kty {
	case 2: // EC2
		crv, _ := cborInt(m[int64(-1)])
		x, xok := m[int64(-2)].([]byte)
		y, yok := m[int64(-3)].([]byte)
		if crv != 1 || !xok || !yok {
			return nil, 0, errors.New("unsupported EC2 key parameters")
		}
		return &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(x),
			Y:     new(big.Int).SetBytes(y),
		}, alg, nil
	case 1: // OKP (Ed25519)
		crv, _ := cborInt(m[int64(-1)])
		x, xok := m[int64(-2)].([]byte)
		if crv != 6 || !xok || len(x) != ed25519.PublicKeySize {
			return nil, 0, errors.New("unsupported OKP key parameters")
		}
		return ed25519.PublicKey(x), alg, nil
	case 3: // RSA
		n, nok := m[int64(-1)].([]byte)
		e, eok := m[int64(-2)].([]byte)
		if !nok || !eok {
			return nil, 0, errors.New("unsupported RSA key parameters")
		}
		return &rsa.PublicKey{
			N: new(big.Int).SetBytes(n),
			E: int(new(big.Int).SetBytes(e).Int64()),
		}, alg, nil
	default:
		return nil, 0, fmt.Errorf("unsupported COSE kty %d", kty)
	}
}

func cborInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case uint64:
		return int64(n), true
	default:
		return 0, false
	}
}

// Minimal RFC 8949 CBOR decoder covering all WebAuthn attestationObject and COSE structures.
type cborDecoder struct {
	data []byte
	pos  int
}

func (d *cborDecoder) readByte() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, errors.New("unexpected end of CBOR input")
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDecoder) readUint(ai byte) (uint64, error) {
	if ai < 24 {
		return uint64(ai), nil
	}
	var n int
	switch ai {
	case 24:
		n = 1
	case 25:
		n = 2
	case 26:
		n = 4
	case 27:
		n = 8
	default:
		return 0, fmt.Errorf("unsupported CBOR additional info %d", ai)
	}
	if d.pos+n > len(d.data) {
		return 0, errors.New("truncated CBOR integer")
	}
	var out uint64
	for i := 0; i < n; i++ {
		out = (out << 8) | uint64(d.data[d.pos+i])
	}
	d.pos += n
	return out, nil
}

func (d *cborDecoder) decode() (any, error) {
	ib, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := ib >> 5
	ai := ib & 0x1f

	switch major {
	case 0: // unsigned integer
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return int64(u), nil
	case 1: // negative integer
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return -1 - int64(u), nil
	case 2: // byte string
		l, err := d.readUint(ai)
		if err != nil || d.pos+int(l) > len(d.data) {
			return nil, errors.New("truncated CBOR byte string")
		}
		out := append([]byte(nil), d.data[d.pos:d.pos+int(l)]...)
		d.pos += int(l)
		return out, nil
	case 3: // text string
		l, err := d.readUint(ai)
		if err != nil || d.pos+int(l) > len(d.data) {
			return nil, errors.New("truncated CBOR text string")
		}
		out := string(d.data[d.pos : d.pos+int(l)])
		d.pos += int(l)
		return out, nil
	case 4: // array
		l, err := d.readUint(ai)
		if err != nil || l > 10000 {
			return nil, errors.New("invalid CBOR array length")
		}
		arr := make([]any, 0, int(l))
		for i := uint64(0); i < l; i++ {
			v, err := d.decode()
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil
	case 5: // map
		l, err := d.readUint(ai)
		if err != nil || l > 10000 {
			return nil, errors.New("invalid CBOR map length")
		}
		m := make(map[any]any, int(l))
		for i := uint64(0); i < l; i++ {
			k, err := d.decode()
			if err != nil {
				return nil, err
			}
			v, err := d.decode()
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		return m, nil
	case 6: // tag
		if _, err := d.readUint(ai); err != nil {
			return nil, err
		}
		return d.decode()
	case 7: // simple / float
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		default:
			return nil, fmt.Errorf("unsupported CBOR simple value %d", ai)
		}
	default:
		return nil, fmt.Errorf("unsupported CBOR major type %d", major)
	}
}
