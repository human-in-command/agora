package main

import (
	"strings"
	"testing"
)

func TestSchemaSpecs_QuotaHistoryLegacyFRAndSelfRefFKs(t *testing.T) {
	specs := allTableSpecs()
	byTable := make(map[string]tableSpec, len(specs))
	for _, s := range specs {
		byTable[s.pgTable] = s
	}

	qh, ok := byTable["quota_history"]
	if !ok || qh.customQuery == nil {
		t.Fatalf("expected quota_history table spec with customQuery")
	}
	frQuery := qh.customQuery("quotas_historique", nil)
	for _, want := range []string{"JOIN comptes", "qh.compte_id", "qh.fenetre", "qh.utilisation", "qh.remise_le", "qh.mesure_le"} {
		if !strings.Contains(frQuery, want) {
			t.Errorf("legacy FR quota_history query missing %q: %s", want, frQuery)
		}
	}
	enQuery := qh.customQuery("quota_history", nil)
	if !strings.Contains(enQuery, "JOIN tool_accounts") {
		t.Errorf("EN quota_history query missing JOIN tool_accounts: %s", enQuery)
	}

	expectedSelfRefs := map[string]string{
		"machines":     "merged_into_machine_id",
		"repositories": "merged_into_id",
		"sessions":     "relaunch_of",
		"threads":      "refers_to",
		"actions":      "parent_action_id",
	}
	for tbl, colName := range expectedSelfRefs {
		spec, ok := byTable[tbl]
		if !ok {
			t.Fatalf("missing table spec %s", tbl)
		}
		found := false
		for _, c := range spec.selfRefFKCols {
			if c == colName {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("table %s missing selfRefFKCols entry %q", tbl, colName)
		}
	}
}
