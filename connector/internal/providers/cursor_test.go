package providers

import (
	"errors"
	"testing"
	"time"

	"agora/connector/internal/tools/cursor"
)

func cursorFrom(c *cursor.Account, err error, journal *[]string) *Cursor {
	f := &Cursor{probe: func() (*cursor.Account, error) { return c, err }, cacheTTL: time.Minute,
		Journal: func(s string) { *journal = append(*journal, s) }}
	return f
}

// expire forgets the last reading.
func (f *Cursor) expire() {
	f.mu.Lock()
	f.cached = time.Time{}
	f.mu.Unlock()
}

func TestCursorConnected(t *testing.T) {
	var j []string
	f := cursorFrom(&cursor.Account{Team: "Acme Group", Subscription: "Enterprise", Email: "a@b.fr"}, nil, &j)
	l, err := f.MachineAccounts()
	if err != nil || len(l) != 1 {
		t.Fatal(l, err)
	}
	c := l[0]
	if c.Provider != "cursor" || c.Label != "Acme Group (Enterprise)" || c.Type != "subscription" {
		t.Errorf("compte %+v", c)
	}
	if f.Identifier(c) != "cursor:Acme-Group:Enterprise" || f.Name() != "cursor" || f.Label() != "Cursor" {
		t.Errorf("identité %q %q %q", f.Identifier(c), f.Name(), f.Label())
	}
	if len(c.Tools) != 1 || c.Tools[0] != "cursor-agent" {
		t.Errorf("outils %v", c.Tools)
	}
	if c.Conf["abonnement"] != "Enterprise" {
		t.Errorf("abonnement %v", c.Conf["abonnement"])
	}
}

func TestCursorNotConnectedOneLogLine(t *testing.T) {
	var j []string
	f := cursorFrom(nil, cursor.ErrNotLoggedIn, &j)
	for i := 0; i < 3; i++ {
		if l, err := f.MachineAccounts(); l != nil || err != nil {
			t.Fatal(l, err)
		}
		f.expire()
	}
	if len(j) != 1 {
		t.Errorf("journal %v", j)
	}
}

func TestCursorUnreadableOrAbsent(t *testing.T) {
	var j []string
	f := cursorFrom(nil, errors.New("sortie illisible"), &j)
	if l, err := f.MachineAccounts(); l != nil || err != nil {
		t.Fatal(l, err)
	}
	if len(j) != 1 {
		t.Errorf("journal %v", j)
	}
	// CLI missing: no account, no noise.
	f = &Cursor{probe: func() (*cursor.Account, error) { return nil, cursor.ErrMissing }, cacheTTL: time.Minute}
	if l, err := f.MachineAccounts(); l != nil || err != nil {
		t.Fatal(l, err)
	}
}

func TestCursorMemory(t *testing.T) {
	n := 0
	f := &Cursor{probe: func() (*cursor.Account, error) {
		n++
		return &cursor.Account{Subscription: "Pro"}, nil
	}, cacheTTL: time.Minute}
	f.MachineAccounts()
	f.MachineAccounts()
	if n != 1 {
		t.Errorf("%d sondes", n)
	}
}
