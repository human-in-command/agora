package zcode

// The proof on the REAL engine — never in ordinary runs: guarded by
// AGORA_TEST_MOTEUR_REEL=1, started by hand. The user: "local estimates are not
// good enough for me" — here, everything is measured on the real zcode, throwaway
// session, a single model call.
//
// 	AGORA_TEST_MOTEUR_REEL=1 go test ./internal/tools/zcode/ -run TestRealEngine -v

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/zcodevault"
)

func TestRealEngineFullChain(t *testing.T) {
	if os.Getenv("AGORA_TEST_MOTEUR_REEL") == "" {
		t.Skip("validation manuelle uniquement : AGORA_TEST_MOTEUR_REEL=1")
	}
	home, _ := os.UserHomeDir()
	builtin := filepath.Join(home, ".zcode/v2/runtime/provider/linux-x86_64/3.14.4/endpoint-78d7c3bef4024722642626fe3669a799/zcode-builtin.json")
	if _, err := os.Stat(builtin); err != nil {
		t.Skipf("fichier built-in absent : %v", err)
	}
	folder := "/tmp/zcode-sonde"
	c, err := Start(SentinelConfig{
		Binary: "zcode", Folder: folder,
		Builtin: builtin, Personal: filepath.Join(home, ".zcode/v2/provider_config.json"),
		Headers: func() (string, error) {
			return zcodevault.DecryptVault(realVaultKey(t))
		},
		Journal: func(s string) { t.Log(s) }, CallTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("démarrer le moteur : %v", err)
	}
	defer c.Close()

	// 1. the account push, BUILT.
	p, err := BuildPush(builtin, defaultVault)
	if err != nil {
		t.Fatalf("construire la poussée : %v", err)
	}
	if _, err := c.Call(context.Background(), "provider/updateAccountConfig", map[string]any{
		"revision": p.Revision, "basedOnZCodeBuiltinRevision": p.BasedOnZCodeBuiltinRevision,
		"providers": p.Providers, "states": p.States}); err != nil {
		t.Fatalf("poussée : %v", err)
	}
	t.Logf("poussée acceptée (révision %s…)", p.Revision[:24])

	// 2. a throwaway, bare session (the turn chooses its model, measured that way).
	resp, err := c.Call(context.Background(), "session/create", map[string]any{
		"workspace": map[string]any{"workspaceKey": folder, "workspacePath": folder}})
	if err != nil {
		t.Fatalf("créer la session : %v", err)
	}
	sess := str(resp["session"].(map[string]any)["sessionId"])
	t.Logf("session jetable : %s", sess)
	if _, err := c.Call(context.Background(), "session/subscribe", map[string]any{
		"sessionId": sess, "deliveryKind": "desktop-continuous"}); err != nil {
		t.Fatalf("s'abonner : %v", err)
	}

	// 3. a turn, and the end event captured by the protocol client.
	events := c.Events()
	if _, err := c.Call(context.Background(), "session/send", map[string]any{
		"sessionId": sess, "content": "Réponds juste : REEL"}); err != nil {
		t.Fatalf("envoyer : %v", err)
	}
	end := time.Now().Add(90 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("le flux d'événements s'est fermé")
			}
			if ev.Type == "turn.completed" && ev.SessionID == sess {
				if response := str(ev.Payload["response"]); response != "REEL" {
					t.Fatalf("réponse inattendue : %q", response)
				}
				t.Logf("MESURE : tour terminé sur le vrai moteur, réponse « %s », %v jetons",
					str(ev.Payload["response"]), ev.Payload["tokenCount"])
				return
			}
			if ev.Type == "turn.failed" && ev.SessionID == sess {
				t.Fatalf("tour échoué : %+v / erreur moteur : %s", ev.Payload, c.LastError())
			}
		case <-time.After(time.Until(end)):
			t.Fatalf("pas de fin de tour ; erreur moteur : %s", c.LastError())
		}
	}
}

func homeZCode() string { h, _ := os.UserHomeDir(); return h }

func realVaultKey(t *testing.T) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	raw, err := os.ReadFile(filepath.Join(home, ".zcode/v2/credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	// the first coding plan key — the measurement NEVER logs its value
	var vault map[string]string
	if err := json.Unmarshal(raw, &vault); err != nil {
		t.Fatal(err)
	}
	for k, v := range vault {
		if len(k) > 40 && k[:40] == "account-provider:coding-plan:account:zai" && k[len(k)-8:] == ":api-key" {
			return v
		}
	}
	t.Fatal("aucune clé de plan au coffre")
	return ""
}

// TestRealEngineResumeOnOpenSession: the premise of the automatic resume —
// session/resume on a session STILL OPEN in the SAME engine (the engine survived
// the stream cut). WITHOUT a turn: no model call.
//
//	AGORA_TEST_MOTEUR_REEL=1 go test ./internal/tools/zcode/ -run TestRealEngineResumeOnOpenSession -v
func TestRealEngineResumeOnOpenSession(t *testing.T) {
	if os.Getenv("AGORA_TEST_MOTEUR_REEL") == "" {
		t.Skip("validation manuelle uniquement : AGORA_TEST_MOTEUR_REEL=1")
	}
	builtin := defaultBuiltin()
	if builtin == "" {
		t.Skip("fichier built-in introuvable")
	}
	folder := "/tmp/zcode-sonde"
	c, err := Start(SentinelConfig{
		Binary: "zcode", Folder: folder,
		Builtin: builtin, Personal: filepath.Join(homeZCode(), ".zcode/v2/provider_config.json"),
		Headers: func() (string, error) {
			return zcodevault.DecryptVault(realVaultKey(t))
		},
		Journal: func(s string) { t.Log(s) }, CallTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("démarrer le moteur : %v", err)
	}
	defer c.Close()
	p, err := BuildPush(builtin, defaultVault)
	if err != nil {
		t.Fatalf("construire la poussée : %v", err)
	}
	if _, err := c.Call(context.Background(), "provider/updateAccountConfig", map[string]any{
		"revision": p.Revision, "basedOnZCodeBuiltinRevision": p.BasedOnZCodeBuiltinRevision,
		"providers": p.Providers, "states": p.States}); err != nil {
		t.Fatalf("poussée : %v", err)
	}
	resp, err := c.Call(context.Background(), "session/create", map[string]any{
		"workspace": map[string]any{"workspaceKey": folder, "workspacePath": folder}})
	if err != nil {
		t.Fatalf("créer la session : %v", err)
	}
	sess := str(resp["session"].(map[string]any)["sessionId"])
	t.Logf("session jetable : %s", sess)
	if _, err := c.Call(context.Background(), "session/subscribe", map[string]any{
		"sessionId": sess, "deliveryKind": "desktop-continuous"}); err != nil {
		t.Fatalf("s'abonner : %v", err)
	}
	// THE MEASUREMENT: resume the open session, in the same engine.
	if _, err := c.Call(context.Background(), "session/resume", map[string]any{"sessionId": sess}); err != nil {
		t.Logf("MESURE : resume sur ouverte REFUSÉ (%v) — la reprise doit éviter le resume sur le même moteur", err)
		return
	}
	t.Log("MESURE : resume sur ouverte ACCEPTÉ — la reprise peut réemployer le moteur vivant tel quel")
	if _, err := c.Call(context.Background(), "session/close", map[string]any{"sessionId": sess}); err != nil {
		t.Logf("fermer : %v", err)
	}
}
