package dsh

import (
	"path/filepath"
	"testing"
)

func TestParseProjection(t *testing.T) {
	t.Parallel()
	p := ParseProjection([]byte(loadFixture(t, "projection.json")))
	if p.Tokens.Input != 2031 || p.Tokens.Output != 303 || p.Tokens.CacheRead != 3840 || p.Tokens.CacheWrite != 918 {
		t.Fatalf("tokens: %+v", p.Tokens)
	}
	if p.Context != 6157 || p.Window != 1000000 {
		t.Fatalf("context: %d / %d", p.Context, p.Window)
	}
	if p.Model != "deepseek-official/qwen4-35b-a3b" || p.Provider != "deepseek-official" {
		t.Fatalf("model: %q / %q", p.Model, p.Provider)
	}
}

func TestParseProjectionUnreadable(t *testing.T) {
	t.Parallel()
	p := ParseProjection([]byte("not json"))
	if p.Model != "" || p.Tokens.Input != 0 || p.Context != 0 {
		t.Fatalf("unreadable projection must stay zero (missing declared missing): %+v", p)
	}
}

func TestProjectKey(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"/repo", "--repo--"},
		{"/tmp/dsh-study.WOUXfB/work", "--tmp-dsh-study.WOUXfB-work--"},
		{"/", "--root--"},
		{"C:\\Users\\me\\proj", "--C-Users-me-proj--"},
		{"/a b/c", "--a~0020b-c--"},
		{"/a /c", "--a~0020-c--"},
	}
	for _, c := range cases {
		if got := ProjectKey(c.in); got != c.want {
			t.Errorf("ProjectKey(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEncodeSegment(t *testing.T) {
	t.Parallel()
	if got := encodeSegment("session-11111111-2222-4333-8444-555555555555"); got != "session-11111111-2222-4333-8444-555555555555" {
		t.Fatalf("safe id unchanged: %q", got)
	}
	if got := encodeSegment("a/b"); got != "a~002Fb" {
		t.Fatalf("escaped: %q", got)
	}
}

func TestSessionPaths(t *testing.T) {
	t.Parallel()
	home := "/state/dsh-home"
	id := "session-11111111-2222-4333-8444-555555555555"
	wantProj := filepath.Join(home, "storages", "session_projcache", "sessions", id+".json")
	if got := projectionFor(home, id); got != wantProj {
		t.Fatalf("projectionFor: %q want %q", got, wantProj)
	}
	wantDir := filepath.Join(home, "sessions", "--repo--", id)
	if got := SessionDirFor(home, "/repo", id); got != wantDir {
		t.Fatalf("SessionDirFor: %q want %q", got, wantDir)
	}
	if SessionDurable(home, "/repo", id) {
		t.Fatal("no dir on disk here: not durable")
	}
}
