package hooks

import "testing"

// cmd.exe only understands double quotes; tools with a POSIX shell keep
// single quotes, on Windows too.
func TestQuoteForWindows(t *testing.T) {
	const w = `C:\Users\clara\.agora\bin\agora.exe`
	const cmd = `"C:\Users\clara\.agora\bin\agora.exe"`
	for _, c := range []struct {
		goos   string
		viaCmd bool
		want   string
	}{
		{"windows", true, cmd},
		{"windows", false, "'" + w + "'"}, // Claude Code: its shell is not cmd
		{"linux", true, bin},
		{"darwin", true, bin},
	} {
		p := bin
		if c.goos == "windows" {
			p = w
		}
		if got := QuoteFor(p, c.goos, c.viaCmd); got != c.want {
			t.Fatalf("%s viaCmd=%v : %s, attendu %s", c.goos, c.viaCmd, got, c.want)
		}
	}
	if QuoteCmd(`C:\Users\l ouis\agora.exe`) != `"C:\Users\l ouis\agora.exe"` {
		t.Fatal("espace")
	}
	// A command quoted this way is still recognized as ours.
	if !IsOurs(cmd + " cale zcode demarrer") {
		t.Fatal("non reconnue")
	}
}
