package installation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/state"
)

// The key received at enrollment is pinned in a configuration that has none,
// and never replaces one already there.
func TestConfigurePinsPublicationKey(t *testing.T) {
	const first = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const second = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	paths := state.For(t.TempDir(), "linux")
	if err := os.MkdirAll(filepath.Dir(paths.Config), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{first, second} {
		in := &installation{c: paths, url: "https://agora.example.com", publicationKey: key}
		if err := in.configure(nil, nil, &Progress{}); err != nil {
			t.Fatal(err)
		}
		written, err := os.ReadFile(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(written), `"publication_key": "`+first+`"`) {
			t.Fatalf("key %s: %s", key, written)
		}
	}
}
