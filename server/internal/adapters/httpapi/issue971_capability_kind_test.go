package httpapi

import (
	"testing"

	"agora/shared/apiv3"
)

// A connector sends the owner's tool-decision codes as capability reasons
// (#971): the kind inference recognizes the codes like the sentences they
// replace, so an upgrading machine keeps its unavailable kind.
func TestInferMissingCapabilityKindToolDecisionCodes(t *testing.T) {
	for _, reason := range []string{"tool_to_confirm", "tool_excluded"} {
		if got := inferMissingCapabilityKind(reason); got != apiv3.CapabilityUnavailable {
			t.Errorf("inferMissingCapabilityKind(%q) = %q, want unavailable", reason, got)
		}
	}
	if got := inferMissingCapabilityKind("tool detected on this machine, to be confirmed by the owner"); got != apiv3.CapabilityUnavailable {
		t.Errorf("legacy sentence no longer inferred: %q", got)
	}
}
