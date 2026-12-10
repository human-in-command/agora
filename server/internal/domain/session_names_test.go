package domain

import (
	"reflect"
	"testing"
)

func TestNameSessions(t *testing.T) {
	data := map[string]any{
		"invited": "app-claude@box#abcde",
		"qui":     "app-codex@box#fghij",
		"avec":    []any{"app-claude@box#abcde"},
		"reason":  "app-claude@box#klmno",
		"id":      int64(3),
	}
	refs := SessionRefsIn(data)
	if want := map[string]string{"app-claude@box#abcde": "abcde", "app-codex@box#fghij": "fghij"}; !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %v, want %v", refs, want)
	}
	got := NameSessions(data, map[string]string{"app-claude@box#abcde": "Night watch", "app-claude@box#klmno": "Never in a reason"})
	want := map[string]any{
		"invited": "app-claude@box#Night watch",
		"qui":     "app-codex@box#fghij",
		"avec":    []any{"app-claude@box#Night watch"},
		"reason":  "app-claude@box#klmno",
		"id":      int64(3),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
