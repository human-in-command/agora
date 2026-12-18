package opencode

import "testing"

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
