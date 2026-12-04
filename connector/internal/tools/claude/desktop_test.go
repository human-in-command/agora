package claude

import (
	"testing"

	"agora/connector/internal/contract"
)

func TestDesktopCandidates(t *testing.T) {
	if l := desktopCandidates("linux", "", "/home/x"); len(l) != 0 {
		t.Fatalf("linux : rien attendu, %v", l)
	}
	if l := desktopCandidates("windows", "", ""); len(l) != 0 {
		t.Fatalf("windows sans LOCALAPPDATA : %v", l)
	}
	if l := desktopCandidates("windows", `C:\L`, ""); len(l) != 2 {
		t.Fatalf("windows : %v", l)
	}
	if l := desktopCandidates("darwin", "", "/Users/x"); len(l) != 2 || l[0] != "/Applications/Claude.app/Contents/MacOS/Claude" {
		t.Fatalf("darwin : %v", l)
	}
}

func TestDesktopNothingToDeclare(t *testing.T) {
	b := &Desktop{candidates: func() []string { return nil }}
	if s, no := b.LocalSession(contract.SessionRef{}); s != nil || no == nil {
		t.Fatalf("aucune session attendue : %v %v", s, no)
	}
	if i, err := b.DetectInstallation(); i != nil || err != nil {
		t.Fatalf("absente : %v %v", i, err)
	}
}
