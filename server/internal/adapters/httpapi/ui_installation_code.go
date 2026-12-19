package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUICreateInstallationCode(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var machineID *int64
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		var id int64
		var isOperator bool
		back := domain.MachineReturn{Name: mName}
		// A retired machine too: its code brings it back.
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT m.id, m.is_operator, m.retired_at, COALESCE(target.name, '')
			FROM machines m
			LEFT JOIN machines target ON target.id = m.merged_into_machine_id
			WHERE m.owner_user_id = $1 AND m.name = $2 AND (m.retired_at IS NULL OR NOT m.is_operator)
		`, actor.UserID, mName).Scan(&id, &isOperator, &back.RetiredAt, &back.MergedInto)
		if err != nil {
			if isNoRows(err) {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
				return
			}
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", mName, err))
			return
		}
		if isOperator {
			WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
			return
		}
		if refusal := back.Check(now); refusal != nil {
			WriteError(w, r, rt.deps.Logger, refusal)
			return
		}
		machineID = &id
	}

	displayCode, normalizedCode, err := generateInstallationCode()
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("generate installation code: %w", err))
		return
	}
	sum := sha256.Sum256([]byte(normalizedCode))
	codeHash := hex.EncodeToString(sum[:])

	expiresAt := now.Add(10 * time.Minute)
	createdBy := actor.UserLogin
	if createdBy == "" {
		createdBy = "operator"
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		INSERT INTO installation_codes (owner_user_id, code_hash, machine_id, created_at, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, actor.UserID, codeHash, machineID, now, createdBy, expiresAt); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create installation code: %w", err))
		return
	}

	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	base := fmt.Sprintf("%s://%s", scheme, r.Host)
	unixCmd := fmt.Sprintf("curl -fsS %s/api/v3/installer | sh -s -- %s", base, displayCode)
	winCmd := fmt.Sprintf("& ([scriptblock]::Create((irm %s/api/v3/installer?os=windows))) %s", base, displayCode)
	resp := uiInstallationCodeResponse{
		Code:      displayCode,
		ExpiresAt: expiresAt.Format(time.RFC3339Nano),
		ExpiresIn: 600,
		Commands: map[string]string{
			"unix":    unixCmd,
			"windows": winCmd,
		},
	}
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		resp.Machine = mName
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, resp)
}
