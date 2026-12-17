package domain

import (
	"strings"
	"testing"
)

func TestOversizedLaunchInstructionIsFetchedThroughTheWelcomeSheet(t *testing.T) {
	small := "Do the thing."
	if LaunchCommandInstruction(small) != small || AppendLaunchBrief("sheet", small) != "sheet" {
		t.Fatal("a brief that fits must travel unchanged and not be repeated")
	}
	full := "EMERGENCY RELAUNCH\n" + strings.Repeat("é", LaunchInstructionMax)
	short := LaunchCommandInstruction(full)
	if len(short) > 2048 || !strings.HasPrefix(short, "EMERGENCY RELAUNCH\n") || !strings.Contains(short, "odea welcome --full") {
		t.Fatalf("short prompt = %q", short)
	}
	if !strings.Contains(AppendLaunchBrief("sheet\n", full), "## Your launch brief\n\n"+full) {
		t.Fatal("the welcome sheet must serve the whole brief")
	}
}
