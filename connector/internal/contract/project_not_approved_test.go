package contract

import (
	"errors"
	"testing"
)

func TestProjectNotApprovedRefusalIsToldByKind(t *testing.T) {
	err := NewProjectNotApprovedRefusal(RefusalRepositoryNotApproved + " — /work/p")
	if !errors.Is(err, ProjectNotApprovedRefusal) {
		t.Fatal("a project-not-approved refusal must match its sentinel")
	}
	// The same text, built as a plain refusal, is not that refusal: only the kind counts.
	plain := NewRefusal("%s — %s", RefusalRepositoryNotApproved, "/work/p")
	if errors.Is(plain, ProjectNotApprovedRefusal) {
		t.Fatal("a plain refusal with the same text must not match")
	}
	if errors.Is(NewAlreadyDeliveredRefusal("x"), ProjectNotApprovedRefusal) {
		t.Fatal("another kind must not match")
	}
	if errors.Is(nil, ProjectNotApprovedRefusal) {
		t.Fatal("nil must not match")
	}
}
