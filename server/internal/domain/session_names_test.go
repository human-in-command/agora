package domain

import (
	"reflect"
	"testing"
)

func TestNameSessions(t *testing.T) {
	codes := SessionCodesIn(`{"invited":"app-claude@box#abcde"}`, "app-claude@box#abcde joined, then app-codex@box#fghij")
	if want := []string{"abcde", "fghij"}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("codes = %v, want %v", codes, want)
	}
	got := NameSessions(map[string]any{
		"invited": "app-claude@box#abcde",
		"other":   "app-codex@box#fghij",
		"with":    []any{"app-claude@box#abcde"},
		"reason":  "see app-claude@box#abcde",
		"id":      int64(3),
	}, map[string]string{"abcde": "Night watch"})
	want := map[string]any{
		"invited": "app-claude@box#Night watch",
		"other":   "app-codex@box#fghij",
		"with":    []any{"app-claude@box#Night watch"},
		"reason":  "see app-claude@box#abcde",
		"id":      int64(3),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
