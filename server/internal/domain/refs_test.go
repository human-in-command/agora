package domain

import (
	"reflect"
	"testing"
)

func TestExtractTextRefs_ExplicitAndPlain(t *testing.T) {
	got := ExtractTextRefs(
		"See [[thread:4002]], [[msg:4002/150905]], [[card:4002/150910|decision]], [[doc:4002/12]], legacy [[msg:99]] and [[doc:7]].",
		"Also msg 5913, message #12, fil 635, thread #9, Thread 400, doc #8.",
	)
	if got.Empty() {
		t.Fatalf("expected non-empty refs")
	}
	wantThreads := []int64{9, 400, 635, 4002}
	wantMessages := []int64{12, 99, 5913, 150905, 150910}
	wantDocs := []int64{7, 8, 12}

	if !reflect.DeepEqual(got.ThreadIDs, wantThreads) {
		t.Errorf("ThreadIDs = %v, want %v", got.ThreadIDs, wantThreads)
	}
	if !reflect.DeepEqual(got.MessageIDs, wantMessages) {
		t.Errorf("MessageIDs = %v, want %v", got.MessageIDs, wantMessages)
	}
	if !reflect.DeepEqual(got.DocumentIDs, wantDocs) {
		t.Errorf("DocumentIDs = %v, want %v", got.DocumentIDs, wantDocs)
	}
}

func TestExtractTextRefs_ScopedDoesNotCollectThreadID(t *testing.T) {
	// For [[msg:T/M]] and [[doc:T/D]], only M and D are collected (not T),
	// so resolving the item always checks visibility on the item's actual thread.
	got := ExtractTextRefs("[[msg:100/200]] and [[doc:300/400]]")
	if len(got.ThreadIDs) != 0 {
		t.Errorf("ThreadIDs = %v, want empty", got.ThreadIDs)
	}
	if !reflect.DeepEqual(got.MessageIDs, []int64{200}) {
		t.Errorf("MessageIDs = %v, want [200]", got.MessageIDs)
	}
	if !reflect.DeepEqual(got.DocumentIDs, []int64{400}) {
		t.Errorf("DocumentIDs = %v, want [400]", got.DocumentIDs)
	}
}

func TestExtractTextRefs_IgnoresInvalidAndLookalikes(t *testing.T) {
	got := ExtractTextRefs(
		"[[thread:1/2]] [[msg:0]] [[msg:1/0]] PR #77 agora#79 doc 7 error message 404 thread 4",
	)
	if !got.Empty() {
		t.Errorf("expected empty refs, got %+v", got)
	}
}
