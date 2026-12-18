package apiv3

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestErrorResponseJSON(t *testing.T) {
	t.Parallel()

	t.Run("minimal omits optional fields", func(t *testing.T) {
		t.Parallel()
		resp := NewErrorResponse(CodeNotFound, "thread not found", "Check the thread identifier.")
		raw, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("marshal minimal error response: %v", err)
		}

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal minimal error response: %v", err)
		}
		if decoded["error"] != string(CodeNotFound) {
			t.Fatalf("error = %v, want %q", decoded["error"], CodeNotFound)
		}
		if decoded["why"] != "thread not found" {
			t.Fatalf("why = %v, want %q", decoded["why"], "thread not found")
		}
		if decoded["what_to_do"] != "Check the thread identifier." {
			t.Fatalf("what_to_do = %v, want %q", decoded["what_to_do"], "Check the thread identifier.")
		}
		for _, omitted := range []string{"resource", "id", "fields"} {
			if _, ok := decoded[omitted]; ok {
				t.Fatalf("expected optional field %q to be omitted, got %v", omitted, decoded[omitted])
			}
		}
	})

	t.Run("full preserves resource id and fields", func(t *testing.T) {
		t.Parallel()
		resp := NewErrorResponse(CodeInvalidField, "invalid subject", "Use 3 to 200 characters.").
			WithResource("thread", 42).
			WithFields(FieldProblem{Name: "subject", Problem: "3 to 200 characters"})

		raw, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("marshal full error response: %v", err)
		}

		var roundTrip ErrorResponse
		if err := json.Unmarshal(raw, &roundTrip); err != nil {
			t.Fatalf("unmarshal full error response: %v", err)
		}
		if roundTrip.Error != CodeInvalidField || roundTrip.Resource != "thread" {
			t.Fatalf("unexpected round-trip response: %+v", roundTrip)
		}
		if len(roundTrip.Fields) != 1 || roundTrip.Fields[0].Name != "subject" {
			t.Fatalf("unexpected fields after round-trip: %+v", roundTrip.Fields)
		}
	})

	t.Run("with fields copies slice", func(t *testing.T) {
		t.Parallel()
		in := []FieldProblem{{Name: "role", Problem: "too long"}}
		resp := NewErrorResponse(CodeInvalidField, "bad role", "Shorten it.").WithFields(in...)
		in[0].Name = "mutated"
		if resp.Fields[0].Name != "role" {
			t.Fatalf("expected defensive copy of fields, got %q", resp.Fields[0].Name)
		}
	})
}

func TestBoundsSanity(t *testing.T) {
	t.Parallel()

	if SubjectMinLen <= 0 || SubjectMinLen >= SubjectMaxLen {
		t.Fatalf("invalid subject bounds: [%d, %d]", SubjectMinLen, SubjectMaxLen)
	}
	if MessageMinLen <= 0 || MessageMinLen >= MessageMaxLen {
		t.Fatalf("invalid message bounds: [%d, %d]", MessageMinLen, MessageMaxLen)
	}
	if PageLimitMin <= 0 || PageLimitDefault < PageLimitMin || PageLimitDefault > PageLimitMax {
		t.Fatalf("invalid pagination bounds: min=%d default=%d max=%d", PageLimitMin, PageLimitDefault, PageLimitMax)
	}
	if RoleMinLen <= 0 || RoleMinLen >= RoleMaxLen {
		t.Fatalf("invalid role bounds: [%d, %d]", RoleMinLen, RoleMaxLen)
	}
	if EventPayloadMaxBytes >= 8000 {
		t.Fatalf("EventPayloadMaxBytes (%d) must stay below PostgreSQL 8000-byte NOTIFY ceiling", EventPayloadMaxBytes)
	}
}

func TestRefusalCodeFormatting(t *testing.T) {
	t.Parallel()

	samples := []RefusalCode{
		CodeInternalError,
		CodeNotFound,
		CodeInvalidField,
		CodeNotParticipant,
		CodeNotReceived,
		CodeConfirmationRequired,
		CodeThreadClosed,
		CodeTooManyRequests,
		CodeAttachmentTooLarge,
		CodeNotSameAccount,
		CodeBlockDecided,
		CodeReviewStarted,
		CodeEmptyRound,
		CodeInvalidChoices,
		CodeFileNotAttachable,
	}
	for _, code := range samples {
		s := string(code)
		if s == "" || s != strings.ToLower(s) || strings.ContainsAny(s, " -") {
			t.Fatalf("refusal code %q is not lowercase snake_case", s)
		}
	}
}

func TestNormalizeLaunchReasonCodeTranslatedCodes(t *testing.T) {
	t.Parallel()
	translated := map[string]RefusalCode{
		"tool_to_confirm":             CodeToolToConfirm,
		"tool_excluded":               CodeToolExcluded,
		"no_usable_model":             CodeNoUsableModel,
		"starter_unavailable":         CodeStarterUnavailable,
		"repository_needs_approval":   CodeRepositoryNeedsApproval,
		"repository_not_approved":     CodeRepositoryNotApproved,
		"account_exhausted":           CodeAccountExhausted,
		" Repository_Needs_Approval ": CodeRepositoryNeedsApproval,
	}
	for raw, want := range translated {
		if got := NormalizeLaunchReasonCode(raw); got != want {
			t.Errorf("NormalizeLaunchReasonCode(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := NormalizeLaunchReasonCode("something_else"); got != "" {
		t.Errorf("unknown code normalized to %q, want empty (raw text path)", got)
	}
}
