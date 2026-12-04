package zcode

// the database URI no longer depends on the OS running it — played from Linux on a
// table of Windows paths (drive, spaces, accents, UNC), Linux and macOS. This is the
// test that would have caught "file://C:%5CUsers%5C…" ("invalid uri authority"): every
// zcode session of a Windows machine was without measurement.

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBaseURI(t *testing.T) {
	cases := []struct {
		name  string
		osNom string
		path  string
		want  string
	}{
		{"lecteur Windows", "windows", `C:\Users\clara\.zcode\cli\db\db.sqlite`,
			"file:///C:/Users/clara/.zcode/cli/db/db.sqlite"},
		{"espaces et accents", "windows", `C:\Programmes éssai\ma base.db`,
			"file:///C:/Programmes%20%C3%A9ssai/ma%20base.db"},
		{"UNC", "windows", `\\hote\partage\base.db`,
			"file://hote/partage/base.db"},
		{"déjà à barres obliques", "windows", `C:/Users/clara/base.db`,
			"file:///C:/Users/clara/base.db"},
		{"linux", "linux", "/home/clara/.zcode/cli/db/db.sqlite",
			"file:///home/clara/.zcode/cli/db/db.sqlite"},
		{"macOS", "darwin", "/Users/clara/.zcode/cli/db/db.sqlite",
			"file:///Users/clara/.zcode/cli/db/db.sqlite"},
	}
	for _, c := range cases {
		if seen := baseURI(c.osNom, c.path); seen != c.want {
			t.Errorf("%s : %q, veut %q", c.name, seen, c.want)
		}
	}
	// The former defect, shown by the drive case: "C:" as authority.
	if u := baseURI("windows", `C:\a.db`); strings.Contains(u, "C:%5C") {
		t.Errorf("l'URI d'un chemin Windows redevient une autorité : %q", u)
	}
}

// Both DSNs take up the URI and add their query — checked on the OS running the test
// (the OS part is covered above).
func TestDsnCarryBaseURI(t *testing.T) {
	base := "/chemin/vers/db.sqlite"
	if !strings.HasPrefix(dsn(base, 250*time.Millisecond), baseURI(runtime.GOOS, base)+"?mode=ro&_pragma=busy_timeout(250)") {
		t.Errorf("dsn : %q", dsn(base, 250*time.Millisecond))
	}
	if dsnImmutable(base) != baseURI(runtime.GOOS, base)+"?mode=ro&immutable=1" {
		t.Errorf("dsnImmutable : %q", dsnImmutable(base))
	}
}
