package apiv3

import "testing"

func TestParseTurnFailureKind(t *testing.T) {
	t.Parallel()
	// an older connector sends none: "other"
	if k, err := ParseTurnFailureKind(""); err != nil || k != TurnFailureOther {
		t.Fatalf("empty: %q %v", k, err)
	}
	if k, err := ParseTurnFailureKind("  Model_Gone "); err != nil || k != TurnFailureModelGone {
		t.Fatalf("model_gone: %q %v", k, err)
	}
	for _, raw := range []string{"other", "sign_in", "quota", "network"} {
		if _, err := ParseTurnFailureKind(raw); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if _, err := ParseTurnFailureKind("banana"); err == nil {
		t.Fatal("an unknown kind must be refused, not mapped to other")
	}
}
