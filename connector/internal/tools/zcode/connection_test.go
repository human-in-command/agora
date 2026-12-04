package zcode

import (
	"strings"
	"testing"
)

func TestLoginFailureMessage(t *testing.T) {
	cases := []struct {
		name      string
		output    string
		succeeded bool
		wantPart  string
	}{
		{
			name:     "timeout",
			output:   "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\nError: Authorization timed out. Please retry login.\n",
			wantPart: "ZCode approval timed out (5 min)",
		},
		{
			name:     "refused",
			output:   "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\nError: Authorization failed. Please retry login.\n",
			wantPart: "refused on the page",
		},
		{
			name:     "credentials write failed",
			output:   "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\nError: Login succeeded but writing credentials failed.\n",
			wantPart: "writing the ZCode vault failed",
		},
		{
			name:     "config update failed",
			output:   "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\nError: Login succeeded but updating ZCode config failed.\n",
			wantPart: "updating ZCode configuration failed",
		},
		{
			name:     "other clean error",
			output:   "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\nError: project_token_login_failed (HTTP 502)\n",
			wantPart: "ZCode login failed (project_token_login_failed (HTTP 502))",
		},
		{
			name:     "unsafe error with email is filtered",
			output:   "Error: account user@example.com rejected\n",
			wantPart: "page not approved in time, or refused",
		},
		{
			name:     "unsafe error with windows path is filtered",
			output:   `Error: EBUSY: resource busy C:\Users\alice\.zcode\v2\credentials.json`,
			wantPart: "page not approved in time, or refused",
		},
		{
			name:     "unsafe error with unix path is filtered",
			output:   "Error: EACCES: open /home/alice/.zcode/v2/credentials.json\n",
			wantPart: "page not approved in time, or refused",
		},
		{
			name:     "unsafe error with url is filtered",
			output:   "Error: GET https://zcode.z.ai/secret?token=abc failed\n",
			wantPart: "page not approved in time, or refused",
		},
		{
			name:     "unsafe error with json is filtered",
			output:   `Error: {"token":"secret"}`,
			wantPart: "page not approved in time, or refused",
		},
		{
			name:      "exit zero without ready status",
			output:    "Open this URL to sign in:\nhttps://zcode.z.ai/oauth\n",
			succeeded: true,
			wantPart:  "without confirming connection",
		},
		{
			name:     "empty failure output",
			output:   "",
			wantPart: "page not approved in time, or refused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := loginFailureMessage(tc.output, tc.succeeded)
			if !strings.Contains(got, tc.wantPart) {
				t.Fatalf("loginFailureMessage() = %q, want substring %q", got, tc.wantPart)
			}
			if len([]rune(got)) > 300 {
				t.Fatalf("message exceeds 300-rune server limit: %d runes (%q)", len([]rune(got)), got)
			}
		})
	}
}

func TestConcludeLoginClassifiesFailure(t *testing.T) {
	z := &ZCode{vault: t.TempDir() + "/missing.json"}
	out := z.concludeLogin("Open this URL to sign in:\nhttps://zcode.z.ai/x\nError: Login succeeded but writing credentials failed.\n", false)
	if out.Connected {
		t.Fatalf("expected Connected=false, got true")
	}
	if !strings.Contains(out.Message, "writing the ZCode vault failed") {
		t.Fatalf("unexpected message: %q", out.Message)
	}
}
