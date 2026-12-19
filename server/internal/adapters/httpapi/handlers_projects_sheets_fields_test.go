package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func decodeSheetWriteBodyRequest(t *testing.T, body string) (sheetWriteBody, error) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v3/projects/7/sheet", strings.NewReader(body))
	return decodeSheetWriteBody(httptest.NewRecorder(), req)
}

func TestDecodeSheetWriteBodyRefusesUnknownFields(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantUnknown   []string
		wantProblem   string
		wantElsewhere bool
	}{
		{
			name:        "unknown field alone",
			body:        `{"no_such_field":1}`,
			wantUnknown: []string{"no_such_field"},
			wantProblem: "not accepted by a sheet write",
		},
		{
			name:        "unknown field with valid fields",
			body:        `{"title":"Alpha","mission":"Serve users.","no_such_field":1}`,
			wantUnknown: []string{"no_such_field"},
			wantProblem: "not accepted by a sheet write",
		},
		{
			name:          "known elsewhere",
			body:          `{"context_tags":["work"],"canonical_key":"forge.example.org/org/alpha"}`,
			wantUnknown:   []string{"context_tags", "canonical_key"},
			wantProblem:   "changes elsewhere",
			wantElsewhere: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeSheetWriteBodyRequest(t, tt.body)
			if err == nil {
				t.Fatalf("want a refusal for %s, got nil", tt.body)
			}
			var refusal *domain.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("want *domain.Refusal, got %T: %v", err, err)
			}
			if refusal.HTTPStatus() != 422 {
				t.Errorf("status = %d, want 422", refusal.HTTPStatus())
			}
			if refusal.Code != apiv3.CodeInvalidFields {
				t.Errorf("code = %s, want %s", refusal.Code, apiv3.CodeInvalidFields)
			}
			if !strings.HasPrefix(refusal.Why, "unknown sheet field(s): ") {
				t.Errorf("why = %q, want it to name the unknown fields", refusal.Why)
			}
			for _, name := range tt.wantUnknown {
				if !strings.Contains(refusal.Why, name) {
					t.Errorf("why = %q, want it to name %q", refusal.Why, name)
				}
			}
			if !strings.HasPrefix(refusal.WhatToDo, "accepted sheet fields: ") {
				t.Errorf("what_to_do = %q, want it to list the accepted fields", refusal.WhatToDo)
			}
			for _, field := range apiv3.SheetWriteFields {
				if !strings.Contains(refusal.WhatToDo, field) {
					t.Errorf("what_to_do = %q, want it to list accepted field %q", refusal.WhatToDo, field)
				}
			}
			if len(refusal.Fields) != len(tt.wantUnknown) {
				t.Fatalf("got %d field problems, want %d: %+v", len(refusal.Fields), len(tt.wantUnknown), refusal.Fields)
			}
			for _, problem := range refusal.Fields {
				if !strings.Contains(problem.Problem, tt.wantProblem) {
					t.Errorf("problem for %q = %q, want it to mention %q", problem.Name, problem.Problem, tt.wantProblem)
				}
				if tt.wantElsewhere && problem.Name == "context_tags" && !strings.Contains(problem.Problem, "team/thread") {
					t.Errorf("context_tags problem = %q, want it to say where it changes", problem.Problem)
				}
				if tt.wantElsewhere && problem.Name == "canonical_key" && !strings.Contains(problem.Problem, "remote") {
					t.Errorf("canonical_key problem = %q, want it to say it changes through remote", problem.Problem)
				}
			}
		})
	}
}

func TestDecodeSheetWriteBodyAcceptsEveryKnownField(t *testing.T) {
	body := `{
	  "base_version": 3,
	  "title": "Alpha",
	  "mission": "Serve users.",
	  "purpose": "Why it exists.",
	  "what_to_ask": ["one"],
	  "responsibilities": "Responsible.",
	  "out_of_scope": ["firewall"],
	  "status": "archived",
	  "references": [{"topic":"t","target_display_name":"other"}],
	  "project_key": "ALPHA",
	  "reason": "because",
	  "remote": "https://example.test/a.git",
	  "display_name": "Beta"
	}`
	got, err := decodeSheetWriteBodyRequest(t, body)
	if err != nil {
		t.Fatalf("want every known field accepted, got: %v", err)
	}
	if got.Title != "Alpha" || got.Mission != "Serve users." || got.Purpose != "Why it exists." {
		t.Errorf("text fields = %q/%q/%q", got.Title, got.Mission, got.Purpose)
	}
	if len(got.WhatToAsk) != 1 || got.WhatToAsk[0] != "one" {
		t.Errorf("what_to_ask = %v", got.WhatToAsk)
	}
	if len(got.OutOfScope) != 1 || got.OutOfScope[0] != "firewall" {
		t.Errorf("out_of_scope = %v", got.OutOfScope)
	}
	if got.Status != "archived" {
		t.Errorf("status = %q", got.Status)
	}
	if len(got.References) != 1 || got.References[0].TargetDisplayName != "other" {
		t.Errorf("references = %+v", got.References)
	}
	if got.ProjectKey == nil || *got.ProjectKey != "ALPHA" {
		t.Errorf("project_key = %v", got.ProjectKey)
	}
	if got.Reason != "because" {
		t.Errorf("reason = %q", got.Reason)
	}
	if got.Remote != "https://example.test/a.git" {
		t.Errorf("remote = %q", got.Remote)
	}
	if got.DisplayName != "Beta" {
		t.Errorf("display_name = %q", got.DisplayName)
	}
	if got.BaseVersion == nil || *got.BaseVersion != 3 {
		t.Errorf("base_version = %v", got.BaseVersion)
	}
}

func TestSheetWriteBodyTagsMatchAcceptedFields(t *testing.T) {
	typ := reflect.TypeOf(sheetWriteBody{})
	var got []string
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = field.Name
		}
		got = append(got, name)
	}
	want := apiv3.SheetWriteFields
	if len(got) != len(want) {
		t.Fatalf("sheetWriteBody JSON fields = %v, want exactly %v", got, want)
	}
	wantSet := make(map[string]struct{}, len(want))
	for _, field := range want {
		wantSet[field] = struct{}{}
	}
	gotSet := make(map[string]struct{}, len(got))
	for _, field := range got {
		if _, ok := gotSet[field]; ok {
			t.Errorf("duplicate JSON field %q", field)
		}
		gotSet[field] = struct{}{}
		if _, ok := wantSet[field]; !ok {
			t.Errorf("sheetWriteBody field %q is not in apiv3.SheetWriteFields", field)
		}
	}
	for _, field := range want {
		if _, ok := gotSet[field]; !ok {
			t.Errorf("accepted sheet field %q is missing from sheetWriteBody", field)
		}
	}
}
