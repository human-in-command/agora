package connector

// The rotation cycle on the connector side, against a trial server: renewal,
// token not yet due, network/server failure (the old token remains, file and
// memory), 0600 write, catching up after a stop.

import (
	"os"
	"strings"
	"testing"
)

func contents(t *testing.T, f string) string {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
