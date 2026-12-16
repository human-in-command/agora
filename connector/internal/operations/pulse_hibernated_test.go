package operations

import (
	"testing"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func TestPulseHibernatedLabel(t *testing.T) {
	payload := pyjson.O("items", []any{
		pyjson.O("handle", "project-gemini@host", "sessions", []any{
			pyjson.O(
				"session_id", int64(4201),
				"code", "stby1",
				"role", "Product Owner",
				"state", "hibernated",
				"hibernated", true,
			),
		}),
	})
	g := NewOnes(func(method, path string, body any) (any, error) {
		return payload, nil
	}, &local.Identification{SessionID: 1}, nil)

	out, err := g.pulse(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `project-gemini@host#stby1 "Product Owner" · standby (wakes on a human message, or one that asks it something)`
	if out.Text != want {
		t.Errorf("pulse hibernated output:\ngot:\n%s\nwant:\n%s", out.Text, want)
	}
}
