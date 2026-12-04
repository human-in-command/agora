// Package update carries the autonomous update of the binary: the manifest, the
// verification of the ed25519 signature (embedded public key), the download,
// the trial (`agora.nouveau version --verifier`), the atomic replacement
// (`agora` → `agora.precedent`, `agora.nouveau` → `agora`) and the rollback
// if the new version does not start.
//
// The signed bytes, identical to those of `tools/agora-publier`:
//
//	"agora-poste\n<version>\n<cible>\n<sha256>\n"
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/version"
)

// embeddedKeys: publication public keys embedded in the source (raw
// ed25519, 32 bytes, base64). Empty in the generic repository: each instance
// passes its public key at enrollment (TOFU in `~/.agora/config.json`, field
// `cle_publication`), and a dedicated build can always inject keys through
// `-ldflags -X …/update.ExtraKeys=<b64>`.
var embeddedKeys = []string{}

// ExtraKeys: extra keys, set at build time by `-ldflags -X
// …/update.ExtraKeys=<b64>[,<b64>]`.
var ExtraKeys = ""

// KeyID: the first 16 hexadecimal characters of the sha256 of the raw key
// (the server's `id_cle`).
func KeyID(pub []byte) string {
	h := sha256.Sum256(pub)
	return hex.EncodeToString(h[:])[:16]
}

// ParsePublicKey: decodes a raw Ed25519 public key (32 bytes, base64).
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil, errors.New("invalid ed25519 public key (expected 32 base64 bytes)")
	}
	return ed25519.PublicKey(k), nil
}

// Keys: identifier → public key, of the keys known by the binary alone.
func Keys() map[string]ed25519.PublicKey {
	return KeysWith()
}

// KeysWith: embedded keys + ExtraKeys + extra base64 keys.
func KeysWith(extraOnes ...string) map[string]ed25519.PublicKey {
	out := map[string]ed25519.PublicKey{}
	allOf := append([]string{}, embeddedKeys...)
	if ExtraKeys != "" {
		allOf = append(allOf, strings.Split(ExtraKeys, ",")...)
	}
	allOf = append(allOf, extraOnes...)
	for _, b := range allOf {
		if k, err := ParsePublicKey(b); err == nil {
			out[KeyID(k)] = k
		}
	}
	return out
}

// KeysFromConfig: keys known by the binary PLUS `cle_publication` and
// `cles_publication` pinned in `~/.agora/config.json`.
func KeysFromConfig(configPath string) map[string]ed25519.PublicKey {
	var extra []string
	if configPath != "" {
		if b, err := os.ReadFile(configPath); err == nil {
			if v, err := pyjson.Load(b); err == nil {
				if o := config.Internal(pyjson.Obj(v)); o != nil {
					if s, ok := o.Get("cle_publication").(string); ok && strings.TrimSpace(s) != "" {
						extra = append(extra, s)
					}
					for _, x := range pyjson.List(o.Get("cles_publication")) {
						if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
							extra = append(extra, s)
						}
					}
				}
			}
		}
	}
	return KeysWith(extra...)
}

// PinPublicationKey: TOFU — pins `cle` in `cle_publication` of
// `configPath` if there is none yet. Never a silent replacement of an
// already pinned key: returns (false, err) if the key differs.
func PinPublicationKey(configPath, key string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || configPath == "" {
		return false, nil
	}
	fresh, err := ParsePublicKey(key)
	if err != nil {
		return false, err
	}
	var conf *pyjson.Object
	b, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		conf = pyjson.New()
	} else if err != nil {
		return false, err
	} else {
		v, err := pyjson.Load(b)
		if err != nil || pyjson.Obj(v) == nil {
			return false, errors.New("unreadable config.json")
		}
		conf = config.Internal(pyjson.Obj(v))
	}
	if existing, ok := conf.Get("cle_publication").(string); ok && strings.TrimSpace(existing) != "" {
		if cur, err := ParsePublicKey(existing); err == nil && KeyID(cur) == KeyID(fresh) {
			return false, nil
		}
		return false, fmt.Errorf("signing key already pinned (%s), refusing new key (%s)",
			strings.TrimSpace(existing)[:min(12, len(strings.TrimSpace(existing)))], KeyID(fresh))
	}
	conf.Set("cle_publication", key)
	if err := machine.WriteAtomic(configPath, config.Encode(conf), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// SignedMessage: the signed bytes for a target.
func SignedMessage(v, target, sha string) []byte {
	return []byte("agora-poste\n" + v + "\n" + target + "\n" + sha + "\n")
}

var (
	reVersion = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z][0-9A-Za-z.]{0,30})?$`)
	reSha     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// VerifySignature: the signature of a target, by the key the manifest
// names, among the known keys.
func VerifySignature(keys map[string]ed25519.PublicKey, idCle, v, target, sha, signature string) error {
	if len(keys) == 0 {
		return errors.New("no signing key embedded in this binary: update refused")
	}
	k, ok := keys[idCle]
	if !ok {
		return fmt.Errorf("key %q unknown to this binary: update refused", idCle)
	}
	if !reVersion.MatchString(v) || !reSha.MatchString(sha) {
		return errors.New("unreadable version or digest in manifest")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("unreadable signature")
	}
	if !ed25519.Verify(k, SignedMessage(v, target, sha), sig) {
		return errors.New("invalid signature: binary refused")
	}
	return nil
}

// Target: an entry of the served manifest.
type Target struct {
	URL       string `json:"url"`
	Sha256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

// Manifest: `GET /api/v3/onboarding/agora/versions`.
type Manifest struct {
	Format      int               `json:"format"`
	Version     string            `json:"version"`
	PublishedAt string            `json:"published_at"`
	Machines    []string          `json:"machines"`
	Key         string            `json:"key_id"`
	Targets     map[string]Target `json:"targets"`
}

// ErrNoVersion: nothing is published (404).
var ErrNoVersion = errors.New("no machine client version published")

// ReadManifest: Agora's manifest.
func ReadManifest(agoraURL string) (*Manifest, error) {
	status, raw, err := api.Request("GET", strings.TrimRight(agoraURL, "/")+"/api/v3/onboarding/agora/versions",
		nil, nil, 30*time.Second, nil)
	if err != nil {
		return nil, fmt.Errorf("Agora injoignable (%v)", err)
	}
	if status == http.StatusNotFound {
		return nil, ErrNoVersion
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("manifeste : HTTP %d", status)
	}
	var m Manifest
	if json.Unmarshal(raw, &m) != nil {
		return nil, fmt.Errorf("unreadable manifest")
	}
	return &m, nil
}

// -- the state of the update (etat/maj.json) ------------------------------

// State: the current trial and the refused versions.
type State struct {
	Trial       string      `json:"trial,omitempty"`    // version on trial
	Previous    string      `json:"previous,omitempty"` // previous version
	Since       time.Time   `json:"since,omitzero"`
	Ready       bool        `json:"ready,omitempty"`
	Crashes     []time.Time `json:"crashes,omitempty"`
	RefusedList []string    `json:"refused,omitempty"`
	// Startups: the starts of the version on trial that is not ready yet
	// (Windows, for lack of ExecStopPost: AtStartup).
	Startups []time.Time `json:"startups,omitempty"`
}

// formerStateKeys: key of etat/maj.json as previous versions write it → now.
// On a rollback it is a previous binary that reads this file (the unit's
// ExecStopPost, then the restored service): it must still find the trial and
// the refused versions, so both sets of keys are written.
var formerStateKeys = map[string]string{
	"essai": "trial", "precedente": "previous", "depuis": "since", "prete": "ready",
	"chutes": "crashes", "refusees": "refused", "demarrages": "startups",
}

// Read: the state (empty if missing or badly read).
func Read(path string) State {
	var e State
	b, err := os.ReadFile(path)
	if err != nil {
		return e
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return e
	}
	if b, err = json.Marshal(contract.Renamed(raw, formerStateKeys)); err == nil {
		_ = json.Unmarshal(b, &e)
	}
	return e
}

// encodeState: the state under its keys and the former ones.
func encodeState(e State) ([]byte, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	for former, name := range formerStateKeys {
		if v, ok := out[name]; ok {
			out[former] = v
		}
	}
	return json.MarshalIndent(out, "", "  ")
}

// Write: the state (0600, atomic).
func Write(path string, e State) error {
	b, err := encodeState(e)
	if err != nil {
		return err
	}
	return machine.WriteAtomic(path, append(b, '\n'), 0o600)
}

// Bounds of the rollback.
const (
	ReadyTimeout = 60 * time.Second
	CrashWindow  = 5 * time.Minute
	MaxCrashes   = 3
)

// Refused: has the version already been refused (rollback)?
func (e State) Refused(v string) bool {
	for _, r := range e.RefusedList {
		if r == v {
			return true
		}
	}
	return false
}

// AfterShutdown: a crash of the service (ExecStopPost). `propre`: requested
// stop (SERVICE_RESULT=success), which is not a crash. Returns the updated
// state and whether to go back to the previous version: trial not ready, and
// 3 crashes in 5 min or 60 s elapsed.
func AfterShutdown(e State, now time.Time, clean bool) (State, bool) {
	if e.Trial == "" || e.Ready || clean {
		return e, false
	}
	var keptList []time.Time
	for _, t := range e.Crashes {
		if now.Sub(t) <= CrashWindow {
			keptList = append(keptList, t)
		}
	}
	e.Crashes = append(keptList, now)
	return e, len(e.Crashes) >= MaxCrashes || now.Sub(e.Since) >= ReadyTimeout
}

// AtStartup: a start of the service, counted BEFORE it serves (Windows:
// the scheduled task has no ExecStopPost to count crashes; the restarts are
// what betray them). `v`: the version that starts. Returns the updated state
// and whether to go back to the previous version: the trial is not ready,
// and MaxCrashes+1 starts within CrashWindow (MaxCrashes crashes, each
// followed by a restart), or ReadyTimeout elapsed since the installation (a
// previous life was not ready in time).
func AtStartup(e State, v string, now time.Time) (State, bool) {
	if e.Trial == "" || e.Ready || e.Trial != v {
		return e, false
	}
	var guards []time.Time
	for _, t := range e.Startups {
		if now.Sub(t) <= CrashWindow {
			guards = append(guards, t)
		}
	}
	e.Startups = append(guards, now)
	return e, len(e.Startups) > MaxCrashes || now.Sub(e.Since) >= ReadyTimeout
}

// -- the operations -------------------------------------------------------

// Pick: the target of this binary, if an update applies; otherwise a
// reason ("" and nil: up to date).
func Pick(m *Manifest, machineName string, e State) (*Target, string) {
	if m.Version == version.Version {
		return nil, "up to date (" + m.Version + ")"
	}
	if e.Refused(m.Version) {
		return nil, "version " + m.Version + " refused after rollback; waiting for next release"
	}
	if len(m.Machines) > 0 {
		ok := false
		for _, n := range m.Machines {
			ok = ok || n == machineName
		}
		if !ok {
			return nil, "version " + m.Version + " staged first for " + strings.Join(m.Machines, ", ")
		}
	}
	c, ok := m.Targets[version.Target()]
	if !ok {
		return nil, "no " + version.Target() + " binary published for " + m.Version
	}
	return &c, ""
}

// Install: downloads, verifies (size, sha256, signature), tries, then
// replaces atomically. The trial is noted in etat/maj.json. No replacement
// if a check fails. `attendre` (nil: nothing) is called between the
// successful trial and the replacement: the wait for the turns in flight
// (wait.go) — after it, only the two renames remain before the restart.
func Install(m *Manifest, c *Target, ch state.Paths, try func(binary string) (string, error), wait func()) error {
	if err := VerifySignature(KeysFromConfig(ch.Config), m.Key, m.Version, version.Target(), c.Sha256, c.Signature); err != nil {
		return err
	}
	if c.Size <= 0 || c.Size > 512<<20 {
		return errors.New("unreadable declared size")
	}
	if err := download(c.URL, ch.New, c.Size, c.Sha256); err != nil {
		os.Remove(ch.New)
		return err
	}
	seen, err := try(ch.New)
	if err != nil || strings.TrimSpace(seen) != m.Version {
		os.Remove(ch.New)
		if err == nil {
			err = fmt.Errorf("annonce %q", strings.TrimSpace(seen))
		}
		return fmt.Errorf("le nouveau binaire ne passe pas l'essai (version --verifier : %v)", err)
	}
	if wait != nil {
		wait()
	}
	e := Read(ch.Update)
	if _, err := os.Stat(ch.Binary); err == nil {
		if err := Release(ch.Previous); err != nil {
			os.Remove(ch.New)
			return err
		}
		if err := os.Rename(ch.Binary, ch.Previous); err != nil {
			os.Remove(ch.New)
			return err
		}
	}
	if err := os.Rename(ch.New, ch.Binary); err != nil {
		_ = os.Rename(ch.Previous, ch.Binary) // never without a binary
		return err
	}
	e.Trial, e.Previous, e.Since, e.Ready, e.Crashes, e.Startups = m.Version, version.Version, time.Now().UTC(), false, nil, nil
	return Write(ch.Update, e)
}

func download(url, dest string, size int64, sha string) error {
	cl := &http.Client{Transport: api.Transport, Timeout: 10 * time.Minute}
	rep, err := cl.Get(url)
	if err != nil {
		return fmt.Errorf("download failed (%v)", err)
	}
	defer rep.Body.Close()
	if rep.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %d", rep.StatusCode)
	}
	if err := os.MkdirAll(dirOf(dest), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(rep.Body, size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("unexpected size (%d bytes, %d declared)", n, size)
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return errors.New("unexpected digest: binary refused")
	}
	return os.Chmod(dest, 0o755)
}

// RollBack: puts `agora.precedent` back in place of `agora`, and refuses the
// tried version until a later one.
func RollBack(ch state.Paths) (string, error) {
	e := Read(ch.Update)
	if _, err := os.Stat(ch.Previous); err != nil {
		return "", errors.New("no previous version to restore")
	}
	if err := Release(ch.Binary); err != nil { // Windows: the refused version may be running
		return "", err
	}
	if err := os.Rename(ch.Previous, ch.Binary); err != nil {
		return "", err
	}
	trial := e.Trial
	if trial != "" && !e.Refused(trial) {
		e.RefusedList = append(e.RefusedList, trial)
	}
	e.Trial, e.Ready, e.Crashes, e.Since, e.Startups = "", false, nil, time.Time{}, nil
	return trial, Write(ch.Update, e)
}

// MarkReady: the version on trial has started (socket open, Agora
// reached); the trial is over.
func MarkReady(ch state.Paths) error {
	e := Read(ch.Update)
	if e.Trial == "" || e.Trial != version.Version || e.Ready {
		return nil
	}
	e.Ready, e.Crashes, e.Startups = true, nil, nil
	return Write(ch.Update, e)
}

func dirOf(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i > 0 {
		return p[:i]
	}
	return "."
}
