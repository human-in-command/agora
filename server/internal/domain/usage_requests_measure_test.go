package domain

import "testing"

func TestRequestsMeasureOf(t *testing.T) {
	if got := RequestsMeasureOf(true); got != RequestsMeasured {
		t.Fatalf("reported counter = %q, want %q", got, RequestsMeasured)
	}
	if got := RequestsMeasureOf(false); got != RequestsNotReported {
		t.Fatalf("missing counter = %q, want %q", got, RequestsNotReported)
	}
}
