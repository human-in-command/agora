package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

const (
	installRateLimitMax    = 10
	installRateLimitWindow = 1 * time.Minute
	installCodeWhatToDo    = "Copy the code shown in the web UI (8 characters, e.g. K7QM-2XPA: digits 2-9 and uppercase letters without O, I, L, or U)."
)

func normalizeInstallationCode(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	return cleaned
}

func (rt *Router) loadInstallRateLimit(ctx context.Context, key string) (ports.RateLimitState, bool) {
	if rt.deps.Ephemeral != nil {
		if existing, err := rt.deps.Ephemeral.GetRateLimit(ctx, key); err == nil && existing != nil {
			return *existing, true
		}
		return ports.RateLimitState{}, false
	}
	existing, ok := rt.installMemLimits[key]
	return existing, ok
}

func (rt *Router) saveInstallRateLimit(ctx context.Context, key string, st ports.RateLimitState, now time.Time) {
	if rt.deps.Ephemeral != nil {
		_ = rt.deps.Ephemeral.SetRateLimit(ctx, key, st, installRateLimitWindow)
		return
	}
	if len(rt.installMemLimits) > 512 {
		for k, v := range rt.installMemLimits {
			if now.Sub(v.UpdatedAt) >= installRateLimitWindow {
				delete(rt.installMemLimits, k)
			}
		}
	}
	rt.installMemLimits[key] = st
}

func (rt *Router) checkInstallRateLimit(ctx context.Context, r *http.Request) error {
	ip := strings.TrimSpace(clientIP(r))
	if ip == "" {
		return nil
	}
	key := "enroll:install:ip:" + ip
	now := rt.deps.Clock.Now().UTC()

	rt.installLimitMu.Lock()
	defer rt.installLimitMu.Unlock()

	st, found := rt.loadInstallRateLimit(ctx, key)
	if !found || now.Sub(st.UpdatedAt) >= installRateLimitWindow {
		st = ports.RateLimitState{
			Failures:  1,
			UpdatedAt: now,
			Until:     now.Add(installRateLimitWindow),
		}
	} else {
		if st.Failures >= installRateLimitMax {
			return domain.RateLimited(
				"Too many installation enrollment requests from this IP address.",
				"Wait a minute before trying again.",
			)
		}
		st.Failures++
	}
	rt.saveInstallRateLimit(ctx, key, st, now)
	return nil
}

// installationCodeDefect says, in words, why raw is not an installation code
// ("empty", "character '~'", "7 characters instead of 8"), or "" if it is one.
// A malformed code is refused with a 400 naming the defect, so that the
// connector shows it instead of treating the answer as an unknown route.
func installationCodeDefect(raw string) string {
	code := normalizeInstallationCode(raw)
	if code == "" {
		return "empty"
	}
	for _, ch := range code {
		if !strings.ContainsRune(installCodeAlphabet, ch) {
			return fmt.Sprintf("character '%c'", ch)
		}
	}
	if len(code) != installCodeLength {
		return fmt.Sprintf("%d characters instead of %d", len(code), installCodeLength)
	}
	return ""
}

type installationVerifyResponseJSON struct {
	State      string  `json:"state"`
	Linked     *string `json:"linked,omitempty"`
	MergedInto any     `json:"merged_into,omitempty"`
}

type installationEnrollResponseJSON struct {
	Token          string `json:"token"`
	Machine        string `json:"machine"`
	Kind           string `json:"kind"`
	Replaced       bool   `json:"replaced"`
	PublicationKey string `json:"publication_key"`
}

type connectorRevokeResponseJSON struct {
	Revoked       bool   `json:"revoked"`
	Machine       string `json:"machine"`
	Reason        string `json:"reason"`
	RevokedAt     string `json:"revoked_at"`
	SessionsEnded int64  `json:"sessions_ended"`
}

type installationCodeDefectDetailsJSON struct {
	Defaut string `json:"defaut"`
	Defect string `json:"defect"`
}

func malformedInstallationCodeRefusal(defect string) *domain.Refusal {
	ref := domain.NewRefusal(http.StatusBadRequest, apiv3.RefusalCode("code_malformed"),
		"Malformed installation code: "+defect+".", installCodeWhatToDo)
	// The refusal carries its details as the decoded object the error envelope
	// writes; the typed struct is the single place their names are fixed.
	if b, err := json.Marshal(installationCodeDefectDetailsJSON{Defaut: defect, Defect: defect}); err == nil {
		_ = json.Unmarshal(b, &ref.Details)
	}
	return ref
}

// setNoStore marks a response as uncacheable: enrollment responses can carry a
// plaintext machine token.
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func decodeAndHashInstallationCode(w http.ResponseWriter, r *http.Request) (codeHash, machine string, err error) {
	var body struct {
		Code    string `json:"code"`
		Machine string `json:"machine"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		return "", "", err
	}
	if defect := installationCodeDefect(body.Code); defect != "" {
		return "", "", malformedInstallationCodeRefusal(defect)
	}
	code := normalizeInstallationCode(body.Code)
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:]), body.Machine, nil
}

func (rt *Router) handleVerifyEnrollInstallation(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if err := rt.checkInstallRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	codeHash, machine, err := decodeAndHashInstallationCode(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Enrollment == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("enrollment service not configured"))
		return
	}
	res, err := rt.deps.Enrollment.VerifyInstallationCode(r.Context(), codeHash, machine)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := installationVerifyResponseJSON{State: res.State}
	switch res.State {
	case "linked":
		linked := res.Linked
		resp.Linked = &linked
	case "retired":
		resp.MergedInto = nullableString(res.MergedInto)
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleEnrollInstallation(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if err := rt.checkInstallRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	codeHash, machine, err := decodeAndHashInstallationCode(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Enrollment == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("enrollment service not configured"))
		return
	}
	res, err := rt.deps.Enrollment.EnrollInstallation(r.Context(), codeHash, machine, clientIP(r))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, installationEnrollResponseJSON{
		Token:          res.Token,
		Machine:        res.Machine,
		Kind:           res.Kind,
		Replaced:       res.Replaced,
		PublicationKey: rt.publishedPublicKey(),
	})
}

func (rt *Router) handleConnectorRevoke(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if rt.deps.Enrollment == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("enrollment service not configured"))
		return
	}
	res, err := rt.deps.Enrollment.RevokeConnectorSelf(r.Context(), actor, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, connectorRevokeResponseJSON{
		Revoked:       res.Revoked,
		Machine:       res.Machine,
		Reason:        res.Reason,
		RevokedAt:     res.RevokedAt.Format(time.RFC3339Nano),
		SessionsEnded: res.SessionsEnded,
	})
}
