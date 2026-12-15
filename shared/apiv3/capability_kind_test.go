package apiv3

import "testing"

func TestNormalizeCapabilityAbsenceKind(t *testing.T) {
	t.Parallel()

	valid := []CapabilityAbsenceKind{
		CapabilityUnsupported,
		CapabilityNotApplicable,
		CapabilityUnavailable,
	}
	for _, want := range valid {
		if got := NormalizeCapabilityAbsenceKind(string(want)); got != want {
			t.Fatalf("NormalizeCapabilityAbsenceKind(%q) = %q, want %q", want, got, want)
		}
		if got := NormalizeCapabilityAbsenceKind("  " + string(want) + "\n"); got != want {
			t.Fatalf("NormalizeCapabilityAbsenceKind(padded %q) = %q, want %q", want, got, want)
		}
	}

	if got := NormalizeCapabilityAbsenceKind("NOT_APPLICABLE"); got != CapabilityNotApplicable {
		t.Fatalf("NormalizeCapabilityAbsenceKind(uppercase) = %q, want %q", got, CapabilityNotApplicable)
	}

	for _, invalid := range []string{"", "yes", "no", "unknown", "unseen"} {
		if got := NormalizeCapabilityAbsenceKind(invalid); got != "" {
			t.Fatalf("NormalizeCapabilityAbsenceKind(%q) = %q, want empty", invalid, got)
		}
	}
}
