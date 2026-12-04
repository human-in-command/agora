package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPaths(t *testing.T) {
	c := For("/home/x", "linux")
	if c.Binary != filepath.Join("/home/x", ".agora", "bin", "agora") || c.Socket != filepath.Join("/home/x", ".agora", "run", "agora.sock") {
		t.Errorf("%+v", c)
	}
	if w := For("/home/x", "windows"); !strings.HasSuffix(w.Binary, "agora.exe") || !strings.HasSuffix(w.Previous, "agora.exe.precedent") {
		t.Errorf("%+v", w)
	}
	if err := c.CheckSocket("darwin"); err != nil {
		t.Error(err)
	}
	long := For("/"+strings.Repeat("d", 90), "darwin")
	if err := long.CheckSocket("darwin"); err != ErrSocketTooLong {
		t.Errorf("%d octets acceptés sous macOS", len(long.Socket))
	}
}
