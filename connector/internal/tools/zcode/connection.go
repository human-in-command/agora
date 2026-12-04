// The login state of ZCode on the machine (contract.Connection) and its login from
// the "Pour toi" card (contract.Reconnection).
//
// The proof of an outage is passive, no probe: the call that would give it
// (`POST /api/auth/z/login`) touches Z.ai authentication with the human's account,
// and nothing in zcode.cjs 0.16.9 says it has no server-side effect (the engine
// calls it on every resolution, without cache: probably idempotent, not
// established). So two proofs:
//   - Z.ai REFUSED the vault's OAuth token (HTTP 401/403 or refusal code) during a
//     real exchange made for a session (project_token.go). The outage holds as long
//     as the vault carries this same token (fingerprint): a `zcode login` replaces
//     it, a successful exchange erases it;
//   - the vault exists but no longer carries any login (neither plan key nor OAuth
//     token): after a `zcode logout`.
//
// A plan key in the vault: the engine takes it before OAuth
// (vaultAccountAuthentication) — nothing to lose, "connected". A network
// failure, an unreadable vault: nothing is concluded.
//
// The login: `zcode login --no-browser --json` (zcode.cjs 0.16.9, read) — the link
// on stderr ("Open this URL to sign in:"), then the CLI polls zcode.z.ai for 5 min
// at most and exits 0 with `{"status":"ready",…}`. Nothing to copy back. Of the
// output, only the link leaves the machine.
package zcode

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/loginpilot"
	"agora/connector/internal/zcodevault"
)

// zaiRefusal: the last refusal of the OAuth token by Z.ai (fingerprint of the
// refused token, start of the outage). Common to the account, hence to the
// package, like accountCache.
var zaiRefusal struct {
	mu          sync.Mutex
	fingerprint string
	since       time.Time
	pattern     string
}

// errTokenRefused: Z.ai refuses the OAuth token (the proof of an outage).
var errTokenRefused = errors.New("OAuth token refused by Z.ai")

type refusalError struct{ msg string }

func (e refusalError) Error() string        { return e.msg }
func (e refusalError) Is(target error) bool { return target == errTokenRefused }

// tokenRefusal: the error of a refusal, with the same text as before.
func tokenRefusal(msg string) error { return refusalError{msg} }

func noteZaiRefusal(access string) {
	e := tokenFingerprint(access)
	zaiRefusal.mu.Lock()
	defer zaiRefusal.mu.Unlock()
	if zaiRefusal.fingerprint != e {
		zaiRefusal.fingerprint, zaiRefusal.since = e, time.Now()
	}
	zaiRefusal.pattern = "Z.ai refuses the ZCode login token (seen during session token exchange)"
}

func clearZaiRefusal() {
	zaiRefusal.mu.Lock()
	zaiRefusal.fingerprint, zaiRefusal.since, zaiRefusal.pattern = "", time.Time{}, ""
	zaiRefusal.mu.Unlock()
}

// vaultSource: how we learned it.
const vaultSource = "ZCode vault (~/.zcode/v2/credentials.json) and Z.ai token exchange"

// vaultState: the login state according to the vault `chemin` and the last noted
// refusal. Pure apart from reading the vault.
func vaultState(path string) contract.ConnectionState {
	e := contract.ConnectionState{State: contract.Unknown, Source: vaultSource, Pending: -1}
	names, err := zcodevault.Names(path)
	if err != nil {
		return e // no vault (ZCode never logged in here) or unreadable: we do not know
	}
	key, oauth := false, ""
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "account-provider:coding-plan:account:zai-") && strings.HasSuffix(n, ":api-key"):
			key = true
		case n == zcodevault.ZaiAccessTokenEntry || n == bigmodelFamily.entreeAccessToken():
			if oauth == "" || n == zcodevault.ZaiAccessTokenEntry {
				oauth = n
			}
		}
	}
	switch {
	case key:
		e.State = contract.Connected
		return e
	case oauth == "":
		e.State, e.Reason = contract.Disconnected, "ZCode vault no longer holds any Z.ai login"
		return e
	}
	zaiRefusal.mu.Lock()
	fp, since, pattern := zaiRefusal.fingerprint, zaiRefusal.since, zaiRefusal.pattern
	zaiRefusal.mu.Unlock()
	e.State = contract.Connected
	if fp == "" {
		return e
	}
	access, err := zcodevault.Entry(path, oauth)
	if err != nil {
		e.State = contract.Unknown
		return e
	}
	if tokenFingerprint(textOf(access)) == fp {
		e.State, e.Since, e.Reason = contract.Disconnected, since, pattern
	}
	return e
}

// Connection: contract.Connection. One read of the vault (local file): the heartbeat
// may call it often.
func (z *ZCode) Connection() contract.ConnectionState {
	return vaultState(z.vaultPath())
}

func (z *ZCode) vaultPath() string {
	if z.vault != "" {
		return z.vault
	}
	return defaultVault()
}

// The login timeouts (variables: tests shorten them).
var (
	loginLinkTimeout = 60 * time.Second // the Electron app starts in a few seconds
	loginTimeout     = 6 * time.Minute  // the CLI gives up by itself at 5 min
)

// loginHosts: the accepted hosts of the link (Agora checks them too, HOTES).
var loginHosts = []string{"z.ai"}

// loginCommand: the command run (replaceable by tests).
var loginCommand = func(z *ZCode) []string {
	b := z.Binary()
	if b == "" {
		b = "zcode"
	}
	return append(cliLine(b, scriptCLI(b), z.machine.Name()), "login", "--no-browser", "--json")
}

// Reconnect: contract.Reconnection.
func (z *ZCode) Reconnect() (contract.Login, error) {
	env := os.Environ()
	if scriptCLI(z.Binary()) != "" {
		env = append(env, "ELECTRON_RUN_AS_NODE=1") // the embedded app, in Node mode
	}
	// The same provider configuration files as the engine: without them the CLI
	// looks for its built-in config next to its script, does not find it in some
	// installs (Windows desktop app) and exits before printing the link.
	env = append(env, loginConfigEnv(computerBuiltin(), computerPersonal())...)
	return loginpilot.Start(&z.guard, loginpilot.Spec{
		Name: "zcode login", Argv: loginCommand(z), Env: env, Hosts: loginHosts,
		LinkTimeout: loginLinkTimeout, Timeout: loginTimeout,
		Conclude: func(output string, succeeded bool) contract.LoginOutcome {
			return z.concludeLogin(output, succeeded)
		},
	})
}

// loginConfigEnv (pure): the provider configuration variables of the login, the
// empty ones left out (the CLI then keeps its own lookup).
func loginConfigEnv(builtin, personal string) []string {
	var out []string
	if builtin != "" {
		out = append(out, "ZCODE_BUILTIN_PROVIDER_CONFIG_FILE="+builtin)
	}
	if personal != "" {
		out = append(out, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE="+personal)
	}
	return out
}

// concludeLogin: the CLI prints `"status":"ready"` when exiting 0; the vault must
// then carry an OAuth token (or a plan key). The noted refusal carries the
// fingerprint of the old token: it no longer counts. On failure, classify known
// CLI error lines so the card and connector log report the real cause without
// leaking tokens, emails, URLs, or local paths.
func (z *ZCode) concludeLogin(output string, succeeded bool) contract.LoginOutcome {
	ready := succeeded && strings.Contains(strings.ReplaceAll(output, " ", ""), `"status":"ready"`)
	if !ready {
		return contract.LoginOutcome{Message: loginFailureMessage(output, succeeded)}
	}
	if vaultState(z.vaultPath()).State == contract.Disconnected {
		return contract.LoginOutcome{Message: "ZCode login finished, but the vault has no new connection"}
	}
	return contract.LoginOutcome{Connected: true, Message: "ZCode is reconnected"}
}

// loginFailureMessage (pure): classify a failed `zcode login` from its combined
// output and exit status. Known CLI errors get a specific French message; other
// `Error:` lines are surfaced only after stripping unsafe content.
func loginFailureMessage(output string, succeeded bool) string {
	lower := strings.ToLower(output)
	switch {
	case strings.Contains(lower, "authorization timed out"):
		return "ZCode approval timed out (5 min): restart reconnection"
	case strings.Contains(lower, "authorization failed"):
		return "ZCode login was refused on the page: restart reconnection"
	case strings.Contains(lower, "writing credentials failed"),
		strings.Contains(lower, "oauth session changed before login commit"):
		return "Z.ai login accepted, but writing the ZCode vault failed (file locked or modified concurrently): restart reconnection"
	case strings.Contains(lower, "updating zcode config failed"):
		return "Z.ai login accepted, but updating ZCode configuration failed: restart reconnection"
	}
	if detail := cleanLoginError(output); detail != "" {
		return "ZCode login failed (" + detail + "): restart reconnection"
	}
	if succeeded {
		return "ZCode login exited without confirming connection: restart reconnection"
	}
	return "ZCode login did not complete (page not approved in time, or refused): restart reconnection"
}

// cleanLoginError (pure): extract the last `Error:` line from `zcode login`
// output when it carries no URL, email address, JSON payload, or filesystem path.
func cleanLoginError(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if len(line) < len("error:") || !strings.EqualFold(line[:len("error:")], "error:") {
			continue
		}
		detail := strings.TrimSpace(line[len("error:"):])
		if detail == "" || unsafeLoginDetail(detail) {
			continue
		}
		if r := []rune(detail); len(r) > 160 {
			detail = string(r[:160]) + "…"
		}
		return detail
	}
	return ""
}

func unsafeLoginDetail(detail string) bool {
	if strings.Contains(detail, "://") || strings.Contains(detail, "@") || strings.ContainsAny(detail, "{}") {
		return true
	}
	if strings.Contains(detail, `:\`) || strings.Contains(detail, `:/`) || strings.Contains(detail, `\\`) {
		return true
	}
	return strings.HasPrefix(detail, "/") || strings.Contains(detail, " /") || strings.Contains(detail, "(/")
}
