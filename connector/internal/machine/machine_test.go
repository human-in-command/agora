package machine

import (
	"runtime"
	"testing"
)

// The classic trap: a process name with spaces and parentheses.
func TestStatTrickyName(t *testing.T) {
	l := "4242 (a) b (c)) S 17 4242 17 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 1 0 987654 1 2 3\n"
	name, _, err := StatFields(l)
	if err != nil || name != "a) b (c)" {
		t.Fatalf("%q %v", name, err)
	}
	if p, err := StatParent(l); err != nil || p != 17 {
		t.Errorf("parent %d %v", p, err)
	}
	if d, err := StatStart(l); err != nil || d != "987654" {
		t.Errorf("début %q %v", d, err)
	}
	for _, bad := range []string{"", "12 sans parenthèses", "12 (x) S"} {
		if _, err := StatStart(bad); err == nil {
			t.Errorf("%q accepté", bad)
		}
	}
}

func TestSkeleton(t *testing.T) {
	m := LocalePath()
	if m.System().OS != runtime.GOOS {
		t.Error(m.System())
	}
}
