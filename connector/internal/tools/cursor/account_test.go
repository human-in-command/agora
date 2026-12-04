package cursor

import (
	"errors"
	"testing"
)

// Outputs measured on a Windows machine (cursor-agent 2026.10.01).
const (
	teamStatus = `{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,` +
		`"userInfo":{"email":"clara@exemple.fr","firstName":"Clara","lastName":"M","userId":42,"teamId":7,` +
		`"teamName":"Acme Group","createdAt":"2025-01-02T03:04:05Z"}}`
	personalStatus = `{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,` +
		`"userInfo":{"email":"clara@exemple.fr","firstName":"Clara","lastName":"M","userId":42,"createdAt":"2025-01-02T03:04:05Z"}}`
	aboutEnterprise = `{"cliVersion":"2026.10.01-abc","latestVersion":"2026.10.01-abc","subscriptionTier":"Enterprise",` +
		`"model":"auto","osPlatform":"win32","userEmail":"clara@exemple.fr"}`
	aboutPro              = `{"cliVersion":"2026.10.01-abc","subscriptionTier":"Pro","userEmail":"clara@exemple.fr"}`
	notLoggedInStatus     = "Error: Authentication required. Please run 'agent login' first, or set CURSOR_API_KEY"
	notLoggedInStatusJSON = `{"status":"unauthenticated","isAuthenticated":false}`
)

func TestReadAccountTeam(t *testing.T) {
	c, err := ReadAccount([]byte(teamStatus), []byte(aboutEnterprise))
	if err != nil {
		t.Fatal(err)
	}
	if c.Team != "Acme Group" || c.Subscription != "Enterprise" {
		t.Fatalf("compte %+v", c)
	}
	if got := c.Key(); got != "cursor:Acme-Group:Enterprise" {
		t.Errorf("clé %q", got)
	}
	if got := c.Label(); got != "Acme Group (Enterprise)" {
		t.Errorf("libellé %q", got)
	}
}

func TestReadAccountWithoutTeam(t *testing.T) {
	c, err := ReadAccount([]byte(personalStatus), []byte(aboutPro))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Key(); got != "cursor:perso-42:Pro" {
		t.Errorf("clé %q", got)
	}
	if got := c.Label(); got != "Personnel (Pro)" {
		t.Errorf("libellé %q", got)
	}
}

// an identity that was not read makes no account (empty key) — the team name is
// missing although the account belongs to a team (observed), or a personal account
// without userId.
func TestIdentityKeyNotRead(t *testing.T) {
	unnamed := `{"isAuthenticated":true,"userInfo":{"userId":42,"teamId":7}}`
	for _, c := range [][2]string{
		{unnamed, aboutPro},
		{personalStatus, aboutEnterprise},
		{`{"isAuthenticated":true,"userInfo":{}}`, aboutPro},
	} {
		cpt, err := ReadAccount([]byte(c[0]), []byte(c[1]))
		if err != nil {
			t.Fatal(err)
		}
		if got := cpt.Key(); got != "" {
			t.Errorf("%s / %s : clé %q, attendu aucune", c[0], c[1], got)
		}
	}
}

func TestReadAccountNotLoggedIn(t *testing.T) {
	for _, st := range []string{notLoggedInStatus, notLoggedInStatusJSON} {
		if _, err := ReadAccount([]byte(st), nil); !errors.Is(err, ErrNotLoggedIn) {
			t.Errorf("%q : %v, attendu ErrNonConnecte", st, err)
		}
	}
}

func TestReadAccountUnreadable(t *testing.T) {
	for _, c := range [][2]string{
		{"", aboutPro}, {"pas du json", aboutPro}, {`[1]`, aboutPro},
		{teamStatus, ""}, {teamStatus, "{"}, {teamStatus, `{"cliVersion":"x"}`},
	} {
		_, err := ReadAccount([]byte(c[0]), []byte(c[1]))
		if err == nil || errors.Is(err, ErrNotLoggedIn) {
			t.Errorf("%q / %q : %v, attendu une erreur de lecture", c[0], c[1], err)
		}
	}
}

// The key must pass Agora's validation (segments [A-Za-z0-9._-]{1,80}).
func TestKeySegment(t *testing.T) {
	for _, c := range []struct{ in, out string }{
		{"Acme Group", "Acme-Group"}, {"  a/b:c  ", "a-b-c"}, {"Équipe é", "quipe"},
		{"éé", "equipe"}, {"", "perso"},
	} {
		if got := keySegment(c.in); got != c.out {
			t.Errorf("%q : %q, attendu %q", c.in, got, c.out)
		}
	}
	long := make([]byte, 200)
	for i := range long {
		long[i] = 'a'
	}
	if n := len(keySegment(string(long))); n != 80 {
		t.Errorf("longueur %d", n)
	}
}

// Never the address in the key nor the label: Claude accounts do not show one.
func TestAccountWithoutAddress(t *testing.T) {
	c, _ := ReadAccount([]byte(teamStatus), []byte(aboutEnterprise))
	for _, s := range []string{c.Key(), c.Label()} {
		if len(s) == 0 || contains(s, "@") {
			t.Errorf("adresse dans %q", s)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
