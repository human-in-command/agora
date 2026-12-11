package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/version"
)

func TestSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("binaire"))
	sha := hex.EncodeToString(h[:])
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, SignedMessage("0.2.0", "linux-amd64", sha)))
	keys := map[string]ed25519.PublicKey{KeyID(pub): pub}
	if err := VerifySignature(keys, KeyID(pub), "0.2.0", "linux-amd64", sha, sig); err != nil {
		t.Fatalf("signature valable refusée : %v", err)
	}
	for name, cases := range map[string][5]string{
		"autre version": {KeyID(pub), "0.2.1", "linux-amd64", sha, sig},
		"autre cible":   {KeyID(pub), "0.2.0", "darwin-arm64", sha, sig},
		"autre sha":     {KeyID(pub), "0.2.0", "linux-amd64", hex.EncodeToString(make([]byte, 32)), sig},
		"clé inconnue":  {"0000000000000000", "0.2.0", "linux-amd64", sha, sig},
		"signature":     {KeyID(pub), "0.2.0", "linux-amd64", sha, "AAAA"},
	} {
		if VerifySignature(keys, cases[0], cases[1], cases[2], cases[3], cases[4]) == nil {
			t.Fatalf("%s : acceptée", name)
		}
	}
	if VerifySignature(nil, KeyID(pub), "0.2.0", "linux-amd64", sha, sig) == nil {
		t.Fatal("sans clé embarquée : acceptée")
	}
	// The signed bytes, identical to those of tools/agora-publier.
	if string(SignedMessage("1.0.0", "linux-amd64", "ab")) != "agora-poste\n1.0.0\nlinux-amd64\nab\n" {
		t.Fatal("octets signés")
	}
}

func TestAfterShutdown(t *testing.T) {
	t0 := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	e := State{Trial: "0.2.0", Previous: "0.1.0", Since: t0}
	e, r := AfterShutdown(e, t0.Add(5*time.Second), false)
	if r || len(e.Crashes) != 1 {
		t.Fatal("première chute : pas encore de retour")
	}
	e, r = AfterShutdown(e, t0.Add(15*time.Second), false)
	if r {
		t.Fatal("deuxième chute : pas encore")
	}
	if _, r = AfterShutdown(e, t0.Add(25*time.Second), false); !r {
		t.Fatal("troisième chute en 5 min : retour")
	}
	if _, r = AfterShutdown(State{Trial: "0.2.0", Since: t0}, t0.Add(61*time.Second), false); !r {
		t.Fatal("pas prête en 60 s : retour")
	}
	if _, r = AfterShutdown(State{Trial: "0.2.0", Since: t0}, t0.Add(90*time.Second), true); r {
		t.Fatal("arrêt propre : pas une chute")
	}
	if _, r = AfterShutdown(State{Trial: "0.2.0", Since: t0, Ready: true}, t0.Add(90*time.Second), false); r {
		t.Fatal("version prête : plus de retour")
	}
	if _, r = AfterShutdown(State{}, t0, false); r {
		t.Fatal("aucun essai")
	}
}

func TestPick(t *testing.T) {
	m := &Manifest{Version: "9.9.9", Targets: map[string]Target{version.Target(): {URL: "u"}}}
	if c, _ := Pick(m, "sentinel", State{}); c == nil {
		t.Fatal("nouvelle version")
	}
	if c, _ := Pick(m, "sentinel", State{RefusedList: []string{"9.9.9"}}); c != nil {
		t.Fatal("version refusée")
	}
	m.Machines = []string{"sentinel"}
	if c, _ := Pick(m, "thinkpad", State{}); c != nil {
		t.Fatal("publiée pour sentinel seule")
	}
	// What Agora answers a machine the version is not published for yet.
	m.Machines = []string{"other machines"}
	if c, _ := Pick(m, "sentinel", State{}); c != nil {
		t.Fatal("published for other machines")
	}
	m.Version = version.Version
	if c, _ := Pick(m, "sentinel", State{}); c != nil {
		t.Fatal("à jour")
	}
}

// inMemory answers the calls of a connector without a server.
type inMemory func(*http.Request) (*http.Response, error)

func (f inMemory) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadManifestToken(t *testing.T) {
	var seen []string
	before := api.Transport
	api.Transport = &http.Transport{}
	defer func() { api.Transport = before }()
	api.Transport.RegisterProtocol("memory", inMemory(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, strings.Join(r.Header.Values("X-Agora-Token"), ","))
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{"format": 1, "version": "9.9.9", "targets": {}}`))}, nil
	}))
	for _, token := range []string{"", "token"} {
		if m, err := ReadManifest("memory://agora", token); err != nil || m.Version != "9.9.9" {
			t.Fatalf("token %q: %+v, %v", token, m, err)
		}
	}
	if len(seen) != 2 || seen[0] != "" || seen[1] != "token" {
		t.Fatalf("tokens seen: %q", seen)
	}
}

func TestPinPublicationKeyTOFU(t *testing.T) {
	pub1, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub2, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b1 := base64.StdEncoding.EncodeToString(pub1)
	b2 := base64.StdEncoding.EncodeToString(pub2)
	cfg := filepath.Join(t.TempDir(), "config.json")

	if len(KeysFromConfig(cfg)) != 0 {
		t.Fatal("aucune clé attendue avant épinglage")
	}
	ok, err := PinPublicationKey(cfg, b1)
	if err != nil || !ok {
		t.Fatalf("premier épinglage refusé : ok=%v err=%v", ok, err)
	}
	keys := KeysFromConfig(cfg)
	if _, found := keys[KeyID(pub1)]; !found {
		t.Fatal("clé épinglée introuvable dans ClesDepuisConfig")
	}
	// Idempotent on the same key.
	ok, err = PinPublicationKey(cfg, b1)
	if err != nil || ok {
		t.Fatalf("ré-épinglage même clé : ok=%v err=%v", ok, err)
	}
	// Strict refusal if another key is proposed (TOFU).
	if ok, err := PinPublicationKey(cfg, b2); err == nil || ok {
		t.Fatalf("remplacement silencieux accepté : ok=%v err=%v", ok, err)
	}
}

func TestInjectedKeyWithoutTOFU(t *testing.T) {
	// Machine already enrolled before TOFU: ~/.agora/config.json exists but
	// carries no `cle_publication` field. A binary compiled with `-ldflags
	// -X agora/connector/internal/update.ExtraKeys=<b64>` must accept an
	// update signed by this injected key, and refuse any other key.
	injectedPub, injectedPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, otherPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := ExtraKeys
	defer func() { ExtraKeys = old }()
	ExtraKeys = base64.StdEncoding.EncodeToString(injectedPub)

	cfgSansCle := filepath.Join(t.TempDir(), "config.json")
	// Simulates a historical machine enrolled before TOFU (config.json
	// without cle_publication).
	if err := os.WriteFile(cfgSansCle, []byte("{\"url\":\"https://agora.example.com\",\"token\":\"tok\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keys := KeysFromConfig(cfgSansCle)
	if _, ok := keys[KeyID(injectedPub)]; !ok {
		t.Fatalf("clé injectée par -ldflags absente de ClesDepuisConfig")
	}

	h := sha256.Sum256([]byte("binaire-maj"))
	sha := hex.EncodeToString(h[:])
	sigOK := base64.StdEncoding.EncodeToString(ed25519.Sign(injectedPriv, SignedMessage("0.1.178", "linux-amd64", sha)))
	if err := VerifySignature(keys, KeyID(injectedPub), "0.1.178", "linux-amd64", sha, sigOK); err != nil {
		t.Fatalf("poste sans cle_publication a refusé une MAJ signée par la clé injectée : %v", err)
	}
	otherSig := base64.StdEncoding.EncodeToString(ed25519.Sign(otherPriv, SignedMessage("0.1.178", "linux-amd64", sha)))
	if err := VerifySignature(keys, KeyID(otherPub), "0.1.178", "linux-amd64", sha, otherSig); err == nil {
		t.Fatal("MAJ signée par une clé non injectée acceptée à tort")
	}
}
