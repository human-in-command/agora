package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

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

func (rt *Router) ensureAuthService(w http.ResponseWriter, r *http.Request) bool {
	if rt.deps.Auth == nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			codeServiceUnavailable,
			"Auth service is unavailable.",
			"Retry when the database is available.",
		))
		return false
	}
	return true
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

func (rt *Router) writePasskeyLoginFailure(w http.ResponseWriter, r *http.Request, ip, ua, lockPrefix string, fallback error) {
	if rt.deps.Auth != nil {
		if lockSec := rt.deps.Auth.RecordPasskeyLoginFailure(r.Context(), nil, "", ip, ua); lockSec > 0 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusTooManyRequests,
				apiv3.CodeLocked,
				fmt.Sprintf("%s Too many failed attempts: UI locked for %d s.", lockPrefix, lockSec),
				"Wait for the lockout period to expire before trying again.",
			).WithRetryAfter(lockSec))
			return
		}
	}
	WriteError(w, r, rt.deps.Logger, fallback)
}

func (rt *Router) verifyStoredPasskeyAssertion(r *http.Request, cred webauthnCredential, challenge, rawData []byte) ([]byte, bool, error) {
	var stored passkeyStoredData
	if err := json.Unmarshal(rawData, &stored); err != nil {
		return nil, true, err
	}
	newSignCount, backedUp, err := verifyWebAuthnAssertion(
		cred,
		challenge,
		rt.effectivePasskeyRPID(r),
		rt.effectivePasskeyOrigin(r),
		stored.PublicKeyCOSE,
		stored.SignCount,
	)
	if err != nil {
		return nil, false, err
	}
	stored.SignCount = newSignCount
	stored.BackedUp = backedUp
	updatedData, _ := json.Marshal(stored)
	return updatedData, false, nil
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
		rt.writePasskeyLoginFailure(w, r, ip, ua, "Passkey ceremony rejected.", domain.Unauthorized("unknown_ceremony", "Passkey ceremony is unknown or expired.", "Restart sign-in."))
		return
	}
	credID := strings.TrimSpace(body.Credential.RawID)
	if credID == "" {
		credID = strings.TrimSpace(body.Credential.ID)
	}
	if credID == "" || rt.deps.Auth == nil {
		rt.writePasskeyLoginFailure(w, r, ip, ua, "Passkey rejected.", domain.Unauthorized("passkey_rejected", "Passkey verification failed.", "Try again or sign in with your access code."))
		return
	}

	res, err := rt.deps.Auth.CompletePasskeyLogin(r.Context(), credID, ip, ua, func(rawData []byte) ([]byte, bool, error) {
		return rt.verifyStoredPasskeyAssertion(r, body.Credential, c.Challenge, rawData)
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	setInterfaceCookie(w, r, res.Session.CookieToken, res.Session.ExpiresAt)
	WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"expires_in_s":  int(res.Session.ExpiresAt.Sub(now).Seconds()),
		"user": map[string]any{
			"id":             res.User.ID,
			"login":          res.User.Login,
			"display_name":   res.User.DisplayName,
			"email":          res.User.Email,
			"platform_admin": res.User.PlatformAdmin,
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

	userName := actor.UserLogin
	displayName := actor.UserLogin
	exclude := make([]map[string]any, 0)
	if rt.deps.Auth != nil {
		if err := rt.deps.Auth.VerifyUserCode(r.Context(), actor.UserID, actor.UserLogin, body.Code, clientIP(r), r.UserAgent()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		prof := rt.deps.Auth.LoadPasskeyRegistrationProfile(r.Context(), actor.UserID, actor.UserLogin)
		userName = prof.UserName
		displayName = prof.DisplayName
		for _, cid := range prof.ExcludeCredentialIDs {
			exclude = append(exclude, map[string]any{"type": "public-key", "id": cid})
		}
	}

	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "Passkey"
	}
	label = domain.TruncateRunes(label, 60)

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
	if !rt.ensureAuthService(w, r) {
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

	factorID, err := rt.deps.Auth.RegisterPasskey(r.Context(), app.RegisterPasskeyParams{
		UserID:       actor.UserID,
		StoredData:   storedJSON,
		Label:        c.Label,
		CredentialID: credIDB64,
		IP:           clientIP(r),
		UserAgent:    r.UserAgent(),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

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
	if !rt.ensureAuthService(w, r) {
		return
	}
	label, err := rt.deps.Auth.RenamePasskey(r.Context(), actor.UserID, factorID, body.Label)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
	if !rt.ensureAuthService(w, r) {
		return
	}
	if err := rt.deps.Auth.WithdrawPasskey(r.Context(), app.WithdrawPasskeyParams{
		UserID:    actor.UserID,
		UserLogin: actor.UserLogin,
		FactorID:  factorID,
		Code:      body.Code,
		IP:        clientIP(r),
		UserAgent: r.UserAgent(),
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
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
	if !rt.ensureAuthService(w, r) {
		return
	}
	if err := rt.deps.Auth.MarkAuthFactorAlertSeen(r.Context(), actor.UserID, alertID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": alertID})
}
