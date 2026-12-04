package claude

// (B1): redoing Claude's login from the card. The fake `claude auth login`
// reuses the measured text (claude 2.1.323): two links (the browser's returns to
// localhost), the prompt, the code read on standard input.

import (
	"strings"
	"testing"
)

const measureLink = "https://claude.com/cai/oauth/authorize?code=true&client_id=9d1c&response_type=code" +
	"&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&scope=user%3Ainference" +
	"&code_challenge=abc&code_challenge_method=S256&state=xyz"

func TestLoginLink(t *testing.T) {
	output := "Opening browser to sign in…\r\n\x1b[2mIf the browser didn't open, visit: \x1b[0m" + measureLink +
		"\r\nPaste code here if prompted > "
	if got := LoginLink(output); got != measureLink {
		t.Fatalf("lien : %q", got)
	}
	local := strings.Replace(measureLink, "https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback",
		"http%3A%2F%2Flocalhost%3A38623%2Fcallback", 1)
	if got := LoginLink("visit: " + local); got != "" {
		t.Fatalf("un retour localhost ne sert à rien à distance : %q", got)
	}
	if got := LoginLink("visit: https://exemple.com/oauth?redirect_uri=https%3A%2F%2Fx"); got != "" {
		t.Fatalf("un hôte qui n'est pas Claude : %q", got)
	}
	for _, c := range []string{"", "a b", "a\nb", "é", strings.Repeat("x", 513)} {
		if pasteableCode(c) {
			t.Fatalf("code %q accepté", c)
		}
	}
	if !pasteableCode("AbC-12_3#state.x") {
		t.Fatal("un vrai code refusé")
	}
}
