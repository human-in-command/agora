package opencode

import (
	"strings"
	"testing"
)

func TestKeylessCatalogKeepsOnlyZeroCostModels(t *testing.T) {
	out := "opencode/paid\n{\n  \"cost\": {\"input\": 3, \"output\": 9},\n  \"limit\": {\"context\": 900000},\n  \"capabilities\": {\"toolcall\": true}\n}\n" +
		"opencode/unpriced\n{\n  \"capabilities\": {\"toolcall\": true}\n}\n" +
		"opencode/big-pickle\n{\n  \"cost\": {\"input\": 0, \"output\": 0},\n  \"limit\": {\"context\": 200000},\n  \"capabilities\": {\"toolcall\": true}\n}\n"
	got, err := VerboseModelsFor(KeylessProvider, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "opencode/big-pickle" || !got[0].Default {
		t.Fatalf("keyless catalog = %+v, want only opencode/big-pickle as default", got)
	}
}

func TestCatalogWithoutAccountReadsTheKeylessProvider(t *testing.T) {
	a := &Agent{}
	if got := a.catalogProvider(); got != KeylessProvider {
		t.Fatalf("provider without account = %q, want %q", got, KeylessProvider)
	}
}

const plainListing = "opencode/big-pickle\nopencode/flint-v1.1-free\nopencode/deepseek-v4.1-flash-free\nopencode/paid-model\nopenrouter/foo/bar\nopenrouter/foo/bar:free\n"

func TestModelsForReadsThePlainListingOfTheModernCLI(t *testing.T) {
	got, err := ModelsFor(KeylessProvider, plainListing)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "opencode/deepseek-v4.1-flash-free" || !got[0].Default || got[1].ID != "opencode/flint-v1.1-free" {
		t.Fatalf("plain keyless catalog = %+v", got)
	}
	or, _ := ModelsFor(FreeProvider, plainListing)
	if len(or) != 1 || or[0].ID != "openrouter/foo/bar:free" {
		t.Fatalf("plain openrouter catalog = %+v", or)
	}
}

func TestModelsForKeepsTheVerboseListingOfTheLegacyCLI(t *testing.T) {
	out := "opencode/big-pickle\n{\n  \"cost\": {\"input\": 0, \"output\": 0},\n  \"capabilities\": {\"toolcall\": true}\n}\n"
	got, err := ModelsFor(KeylessProvider, out)
	if err != nil || len(got) != 1 || got[0].ID != "opencode/big-pickle" {
		t.Fatalf("verbose catalog = %+v, err=%v", got, err)
	}
}

func TestModernCLI(t *testing.T) {
	for v, want := range map[string]bool{"": false, "1.19.6": false, "2.6.3": true, "10.0.0": true, "x": false} {
		if got := ModernCLI(v); got != want {
			t.Errorf("ModernCLI(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestModernTurnArgsDropDirAndVariant(t *testing.T) {
	argv, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "hi", Folder: "/r", Model: "opencode/big-pickle",
		Variant: "high", Resumption: "ses_abc12345", Modern: true})
	if err != nil {
		t.Fatal(err)
	}
	line := " " + joinArgs(argv) + " "
	for _, bad := range []string{" --dir ", " --variant ", " --model ", " --session "} {
		if contains(line, bad) {
			t.Errorf("modern command carries %q: %v", bad, argv)
		}
	}
	for _, want := range []string{" -m opencode/big-pickle ", " -s ses_abc12345 ", " --auto ", " --format json "} {
		if !contains(line, want) {
			t.Errorf("modern command misses %q: %v", want, argv)
		}
	}
}

func joinArgs(a []string) string  { return strings.Join(a, " ") }
func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestVersionIn(t *testing.T) {
	for out, want := range map[string]string{"1.19.6\n": "1.19.6", "opencode v2.6.3\n": "2.6.3", "v2.6.3": "2.6.3", "opencode\n": "", "": ""} {
		if got := versionIn(out); got != want {
			t.Errorf("versionIn(%q) = %q, want %q", out, got, want)
		}
	}
}

func TestLogLevelIsLowercaseOnlyForTheModernCLI(t *testing.T) {
	level := func(modern bool) string {
		argv, err := OpenCodeCommand("linux", "/bin/opencode", Turn{Invite: "hi", Folder: "/r", Modern: modern})
		if err != nil {
			t.Fatal(err)
		}
		for i, a := range argv {
			if a == "--log-level" {
				return argv[i+1]
			}
		}
		return ""
	}
	if got := level(true); got != "error" {
		t.Errorf("modern --log-level = %q, want error", got)
	}
	if got := level(false); got != "ERROR" {
		t.Errorf("legacy --log-level = %q, want ERROR", got)
	}
}
