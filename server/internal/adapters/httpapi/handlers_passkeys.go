package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	passkeyCeremonyTTL       = 5 * time.Minute
	passkeyMaxCeremonies     = 1000
	passkeyRPName            = "Odea"
	passkeyCeremonyKeyPrefix = "webauthn:"
)

type passkeyCeremonyKind string

const (
	ceremonyRegistration   passkeyCeremonyKind = "registration"
	ceremonyAuthentication passkeyCeremonyKind = "authentication"
)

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
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Odea over HTTPS."))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	ceremonyID, challenge, err := rt.passkeys.open(r.Context(), ceremonyAuthentication, now, 0, "")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("open passkey login ceremony: %w", err))
		return
	}
	rpID := rt.effectivePasskeyRPID(r)
	opts := passkeyLoginOptionsJSON{
		Challenge:        base64.RawURLEncoding.EncodeToString(challenge),
		Timeout:          int(passkeyCeremonyTTL.Milliseconds()),
		RPID:             rpID,
		UserVerification: "required",
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, passkeyLoginOptionsResponseJSON{
		Ceremony: ceremonyID,
		Options:  opts,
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
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Odea over HTTPS."))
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
	WriteJSON(w, http.StatusOK, passkeyLoginResultJSON{
		Authenticated: true,
		ExpiresInS:    int(res.Session.ExpiresAt.Sub(now).Seconds()),
		User: passkeyLoginUserJSON{
			ID:            res.User.ID,
			Login:         res.User.Login,
			DisplayName:   res.User.DisplayName,
			Email:         res.User.Email,
			PlatformAdmin: res.User.PlatformAdmin,
			CodeCourt:     false,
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
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Odea over HTTPS."))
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
	exclude := make([]passkeyExcludeCredentialJSON, 0)
	if rt.deps.Auth != nil {
		if err := rt.deps.Auth.VerifyUserCode(r.Context(), actor.UserID, actor.UserLogin, body.Code, clientIP(r), r.UserAgent()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		prof := rt.deps.Auth.LoadPasskeyRegistrationProfile(r.Context(), actor.UserID, actor.UserLogin)
		userName = prof.UserName
		displayName = prof.DisplayName
		for _, cid := range prof.ExcludeCredentialIDs {
			exclude = append(exclude, passkeyExcludeCredentialJSON{Type: "public-key", ID: cid})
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

	opts := passkeyRegisterOptionsJSON{
		RP: passkeyRPJSON{
			ID:   rpID,
			Name: passkeyRPName,
		},
		User: passkeyUserJSON{
			ID:          base64.RawURLEncoding.EncodeToString(userHandle),
			Name:        userName,
			DisplayName: displayName,
		},
		Challenge: base64.RawURLEncoding.EncodeToString(challenge),
		PubKeyCredParams: []passkeyCredParamJSON{
			{Type: "public-key", Alg: -7},   // ES256
			{Type: "public-key", Alg: -8},   // EdDSA
			{Type: "public-key", Alg: -257}, // RS256
		},
		Timeout: int(passkeyCeremonyTTL.Milliseconds()),
		AuthenticatorSelection: passkeyAuthenticatorSelectionJSON{
			ResidentKey:      "required",
			UserVerification: "required",
		},
		Attestation:        "none",
		ExcludeCredentials: exclude,
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, passkeyRegisterOptionsResponseJSON{
		Ceremony: ceremonyID,
		Options:  opts,
	})
}

func (rt *Router) handlePasskeyRegister(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.passkeysAvailable(r) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("passkeys_unavailable", "Passkeys are not available on this origin.", "Access Odea over HTTPS."))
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

	WriteJSON(w, http.StatusCreated, passkeyIDLabelJSON{
		ID:    factorID,
		Label: c.Label,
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
	WriteJSON(w, http.StatusOK, passkeyIDLabelJSON{
		ID:    factorID,
		Label: label,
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
	WriteJSON(w, http.StatusOK, passkeyWithdrawJSON{
		ID:        factorID,
		Withdrawn: true,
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
	WriteJSON(w, http.StatusOK, passkeyAlertSeenJSON{OK: true, ID: alertID})
}
