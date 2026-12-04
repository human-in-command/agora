package installation

// Enrollment: by the installation code (button "Installer cette machine",
// `POST /api/v3/enroll/installation`), or by the old short code (`/api/v3/enroll`
// then `/api/v3/enroll/token`, approved by the user), like `agora-enroll`. The
// token is never displayed: it goes straight into ~/.agora/jeton (0600).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// DefaultURL: empty by default (the address comes from --url,
// ~/.agora/config.json or AGORA_URL).
const DefaultURL = ""

// post: a JSON POST without a token (installation code, short code),
// through api.Request (a single point of HTTP execution, no more
// `http.Client` copied here).
func post(url, path string, body any) (int, map[string]any, error) {
	b, _ := json.Marshal(body)
	status, raw, err := api.Request("POST", strings.TrimRight(url, "/")+path, bytes.NewReader(b),
		map[string]string{"Content-Type": "application/json"}, 30*time.Second, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("Agora injoignable sur %s (%v)", url, err)
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		out = map[string]any{"error": "reponse_illisible"}
	}
	return status, out, nil
}

func field(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// enrollmentRefusal: the old type `ErreurAgora` (which duplicated *api.Refusal)
// is merged into *api.Refusal; only the text displayed to the agent (`agora
// enroler : <err>`) is kept identical ("refus <code> (<status>) : <why> →
// <what to do>"), different from api.Refusal.Error() ("HTTP <status> <code> :
// <why>"). errors.As(&r) returns the *api.Refusal.
type enrollmentRefusal struct{ *api.Refusal }

func (r enrollmentRefusal) Error() string {
	s := fmt.Sprintf("refus %s (%d)", r.ErrorName, r.Code)
	if w := r.Why(); w != "" {
		s += " : " + w
	}
	if q := r.WhatToDo(); q != "" {
		s += " → " + q
	}
	return s
}

func (r enrollmentRefusal) Unwrap() error { return r.Refusal }

func refusalOf(status int, body map[string]any) error {
	return enrollmentRefusal{api.NewRefusal(status, body)}
}

// ExchangeCode: the installation code against the token (only once). Returns
// the token (to be written right away, never displayed), the name of the
// enrolled machine and the announced Ed25519 public key ("" if missing).
func ExchangeCode(url, code, name string) (string, string, string, error) {
	body := map[string]any{"code": code}
	if name != "" {
		body["machine"] = name
	}
	st, rep, err := post(url, "/api/v3/enroll/installation", body)
	if err != nil {
		return "", "", "", err
	}
	if st != http.StatusOK {
		return "", "", "", refusalOf(st, rep)
	}
	tok := field(rep, "token")
	if !strings.HasPrefix(tok, "agora2-") {
		return "", "", "", errors.New("unexpected response: missing agora2- token in response")
	}
	return tok, field(rep, "machine"), field(rep, "publication_key"), nil
}

// ErrNoAccount: the short code only enrolls for a named account (the one
// that will approve it), and nothing gives it.
var ErrNoAccount = errors.New("short code enrollment requires a named account: " +
	"--account <your Agora handle> (who will approve the code), or an install " +
	"code created in the web UI (--code)")

// TokenAccount: the owner account of a machine token (`GET
// /api/v3/connector/config`, field `account`); "" if the token is empty,
// refused or if Agora is unreachable.
func TokenAccount(url, token string) string {
	if token == "" {
		return ""
	}
	cfg, err := Configuration(url, token)
	if err != nil {
		return ""
	}
	s, _ := cfg.Get("account").(string)
	return s
}

// EnrollShortCode: enrollment by short code; `dire` receives the lines to
// show (the code to tell the user, the wait). `compte`, the account the
// machine will belong to — Agora refuses the approval of someone else (409
// `account_mismatch`).
func EnrollShortCode(url, name, account string, say func(string)) (string, string, string, error) {
	if account == "" {
		return "", "", "", ErrNoAccount
	}
	st, rep, err := post(url, "/api/v3/enroll", map[string]any{"machine": name, "kind": "machine",
		"account": account})
	if err != nil {
		return "", "", "", err
	}
	if st != http.StatusCreated {
		return "", "", "", refusalOf(st, rep)
	}
	device := field(rep, "device_code")
	interval := 5 * time.Second
	if f, ok := rep["interval"].(float64); ok && f >= 1 {
		interval = time.Duration(f) * time.Second
	}
	expired := 600.0
	if f, ok := rep["expires_in"].(float64); ok {
		expired = f
	}
	say(fmt.Sprintf("Agora code: %s. Approve it as %s in the Enrollments view (machine %s, valid %d min; waiting for approval…)",
		field(rep, "user_code"), account, name, int(expired)/60))
	limit := time.Now().Add(time.Duration(expired+60) * time.Second)
	for time.Now().Before(limit) {
		time.Sleep(interval)
		st, rep, err := post(url, "/api/v3/enroll/token", map[string]any{"device_code": device})
		if err != nil {
			say(fmt.Sprintf("(%v ; nouvel essai dans %s)", err, interval))
			continue
		}
		if st == http.StatusOK {
			tok := field(rep, "token")
			if !strings.HasPrefix(tok, "agora2-") {
				return "", "", "", errors.New("unexpected response: missing agora2- token in response")
			}
			return tok, field(rep, "machine"), field(rep, "publication_key"), nil
		}
		switch field(rep, "error") {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			continue
		}
		return "", "", "", refusalOf(st, rep)
	}
	return "", "", "", errors.New("expired_token: timed out waiting for approval")
}

// WriteToken: the token as 0600 (folder as 0700); a present file is only
// replaced if `remplacer`.
func WriteToken(path, token string, replace bool) error {
	if machine.Exists(path) && !replace {
		return fmt.Errorf("%s already exists: not overwritten", path)
	}
	return machine.WriteAtomic(path, []byte(token+"\n"), 0o600)
}

// ReadToken: the token of a file ("" if missing).
func ReadToken(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Configuration: `GET /api/v3/connector/config` with this token. Returns the
// configuration (choices, machine name), or an *api.Refusal (401: token
// refused), or an *api.Unreachable.
func Configuration(url, token string) (*pyjson.Object, error) {
	cl := api.New(url, token)
	cl.Ordered = true
	v, err := cl.Do("GET", "/api/v3/connector/config", nil, "")
	if err != nil {
		return nil, err
	}
	o := pyjson.Obj(v)
	if o == nil {
		o = pyjson.New()
	}
	return o, nil
}

// TokenRefused: does the error say that the token is not (or no longer)
// valid?
func TokenRefused(err error) bool {
	var r *api.Refusal
	return errors.As(err, &r) && (r.Code == 401 || r.Code == 403)
}
