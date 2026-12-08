package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
)

func strPtr(s string) *string     { return &s }
func timePtr(t time.Time) *time.Time { return &t }

func TestComputeDeckState(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	opened := now.Add(-2 * time.Hour)
	filed := now.Add(-1 * time.Hour)
	readyAfterFiled := now.Add(-30 * time.Minute)
	readyBeforeFiled := now.Add(-90 * time.Minute)
	closedOld := now.Add(-5 * 24 * time.Hour)
	closedRecent := now.Add(-12 * time.Hour)
	dismissedAfter := closedOld.Add(time.Hour)
	dismissedBefore := closedOld.Add(-time.Hour)

	tests := []struct {
		name        string
		row         deckInboxRow
		news        deckNews
		wantState   string
		wantComment string
	}{
		{
			name:      "never opened on open thread is new",
			row:       deckInboxRow{Audience: "human", ThreadState: "open"},
			news:      deckNews{Added: 2},
			wantState: "new",
		},
		{
			name:      "opened with no news is open",
			row:       deckInboxRow{Audience: "human", ThreadState: "open", OpenedAt: &opened},
			news:      deckNews{},
			wantState: "open",
		},
		{
			name:      "opened with news is modified",
			row:       deckInboxRow{Audience: "human", ThreadState: "open", OpenedAt: &opened},
			news:      deckNews{Modified: 1},
			wantState: "modified",
		},
		{
			name:        "filed explicitly with no news stays filed with comment",
			row:         deckInboxRow{Audience: "human", ThreadState: "open", OpenedAt: &opened, FiledAt: &filed, FiledComment: strPtr("read")},
			news:        deckNews{},
			wantState:   "filed",
			wantComment: "read",
		},
		{
			name:        "filed unopened stays filed with unopened comment",
			row:         deckInboxRow{Audience: "human", ThreadState: "open", FiledAt: &filed, FiledComment: strPtr("unopened")},
			news:        deckNews{},
			wantState:   "filed",
			wantComment: "unopened",
		},
		{
			name:      "filed document with new activity comes back as modified",
			row:       deckInboxRow{Audience: "human", ThreadState: "open", OpenedAt: &opened, FiledAt: &filed, FiledComment: strPtr("read")},
			news:      deckNews{Replies: 1},
			wantState: "modified",
		},
		{
			name:      "filed deck re-delivered as ready after filed_at comes back as modified",
			row:       deckInboxRow{Audience: "human", ThreadState: "open", DeckState: "ready", ReadyAt: &readyAfterFiled, OpenedAt: &opened, FiledAt: &filed, FiledComment: strPtr("decided")},
			news:      deckNews{},
			wantState: "modified",
		},
		{
			name:        "filed deck with ready_at before filed_at stays filed",
			row:         deckInboxRow{Audience: "human", ThreadState: "open", DeckState: "ready", ReadyAt: &readyBeforeFiled, OpenedAt: &opened, FiledAt: &filed, FiledComment: strPtr("decided")},
			news:        deckNews{},
			wantState:   "filed",
			wantComment: "decided",
		},
		{
			name:        "filed reviewed deck stays filed even if ready_at is after filed_at",
			row:         deckInboxRow{Audience: "human", ThreadState: "open", DeckState: "reviewed", ReadyAt: &readyAfterFiled, OpenedAt: &opened, FiledAt: &filed, FiledComment: strPtr("decided")},
			news:        deckNews{},
			wantState:   "filed",
			wantComment: "decided",
		},
		{
			name:        "human document in thread closed over 3 days ago is auto-filed",
			row:         deckInboxRow{Audience: "human", ThreadState: "closed", ThreadClosedAt: &closedOld},
			news:        deckNews{Added: 3},
			wantState:   "filed",
			wantComment: "automatic",
		},
		{
			name:      "human document in thread closed under 3 days ago is not auto-filed",
			row:       deckInboxRow{Audience: "human", ThreadState: "closed", ThreadClosedAt: &closedRecent},
			news:      deckNews{},
			wantState: "new",
		},
		{
			name:      "agent note in old closed thread is not auto-filed",
			row:       deckInboxRow{Audience: "agents", ThreadState: "closed", ThreadClosedAt: &closedOld},
			news:      deckNews{},
			wantState: "new",
		},
		{
			name:      "dismissed after close prevents auto-filing",
			row:       deckInboxRow{Audience: "human", ThreadState: "closed", ThreadClosedAt: &closedOld, DismissedAt: &dismissedAfter},
			news:      deckNews{},
			wantState: "new",
		},
		{
			name:        "dismissed before close still auto-files",
			row:         deckInboxRow{Audience: "human", ThreadState: "closed", ThreadClosedAt: &closedOld, DismissedAt: &dismissedBefore},
			news:        deckNews{},
			wantState:   "filed",
			wantComment: "automatic",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotState, gotComment := computeDeckState(tc.row, tc.news, now)
			if gotState != tc.wantState {
				t.Fatalf("state = %q, want %q", gotState, tc.wantState)
			}
			gotCommentStr := ""
			if gotComment != nil {
				gotCommentStr = *gotComment
			}
			if gotCommentStr != tc.wantComment {
				t.Fatalf("comment = %q, want %q", gotCommentStr, tc.wantComment)
			}
		})
	}
}

func TestKeepDeckViewAndCountViews(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	items := []deckInboxItem{
		{row: deckInboxRow{ID: 1, Nature: "read", Audience: "human"}, state: "new"},
		{row: deckInboxRow{ID: 2, Nature: "read", Audience: "human"}, state: "open"},
		{row: deckInboxRow{ID: 3, Nature: "decide", Audience: "human"}, state: "new"},
		{row: deckInboxRow{ID: 4, Nature: "read", Audience: "agents"}, state: "new"},
		{row: deckInboxRow{ID: 5, Nature: "read", Audience: "human"}, state: "filed", comment: strPtr("read")},
		{row: deckInboxRow{ID: 6, Nature: "decide", Audience: "human"}, state: "filed", comment: strPtr("decided")},
		{row: deckInboxRow{ID: 7, Nature: "read", Audience: "human", ArchivedAt: timePtr(now)}, state: "new"},
	}

	counts := countDeckViews(items)
	if counts.ForMe != 2 {
		t.Fatalf("counts.ForMe = %d, want 2", counts.ForMe)
	}
	if counts.ToDecide != 1 {
		t.Fatalf("counts.ToDecide = %d, want 1", counts.ToDecide)
	}
	if counts.Notes != 1 {
		t.Fatalf("counts.Notes = %d, want 1", counts.Notes)
	}
	if counts.Filed != 2 {
		t.Fatalf("counts.Filed = %d, want 2", counts.Filed)
	}
	if counts.Archived != 1 {
		t.Fatalf("counts.Archived = %d, want 1", counts.Archived)
	}
	// Only live human items with state == "new" (IDs 1 and 3; excludes open, notes, filed, archived).
	if counts.New != 2 {
		t.Fatalf("counts.New = %d, want 2", counts.New)
	}

	// Default empty view excludes filed and archived.
	liveUnfiled := 0
	liveAll := 0
	for _, it := range items {
		if keepDeckView(it, "") {
			liveUnfiled++
		}
		if keepDeckView(it, "all") {
			liveAll++
		}
	}
	if liveUnfiled != 4 {
		t.Fatalf("empty view kept %d items, want 4", liveUnfiled)
	}
	if liveAll != 6 {
		t.Fatalf("all view kept %d items, want 6", liveAll)
	}
}

func TestKeepDeckFiltersAndSorting(t *testing.T) {
	loc := loadParisLocation()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, loc)
	yesterday := time.Date(2026, 12, 1, 22, 30, 0, 0, loc)
	twoDaysAgo := time.Date(2026, 11, 30, 15, 0, 0, 0, loc)

	a := deckInboxItem{
		row:        deckInboxRow{ID: 10, Nature: "decide"},
		toReview:   2,
		news:       deckNews{Added: 1},
		activityAt: yesterday,
	}
	b := deckInboxItem{
		row:        deckInboxRow{ID: 20, Nature: "decide"},
		toReview:   0,
		news:       deckNews{},
		activityAt: yesterday,
	}
	c := deckInboxItem{
		row:        deckInboxRow{ID: 30, Nature: "read"},
		toReview:   1,
		news:       deckNews{Modified: 1},
		activityAt: twoDaysAgo,
	}

	if !keepDeckFilters(a, now, true, true, true) {
		t.Fatalf("expected item a to match all filters")
	}
	if keepDeckFilters(b, now, true, false, false) {
		t.Fatalf("expected item b with to_review=0 to fail to_decide filter")
	}
	if keepDeckFilters(c, now, true, false, false) {
		t.Fatalf("expected read item c to fail to_decide filter")
	}
	if keepDeckFilters(c, now, false, true, true) {
		t.Fatalf("expected item from two days ago to fail yesterday filter")
	}

	list := []deckInboxItem{c, a, b}
	sortDeckInboxItems(list)
	if list[0].row.ID != 20 || list[1].row.ID != 10 || list[2].row.ID != 30 {
		t.Fatalf("unexpected sort order: got [%d, %d, %d], want [20, 10, 30]",
			list[0].row.ID, list[1].row.ID, list[2].row.ID)
	}
}

func TestIsDeckBlockHeader(t *testing.T) {
	if !isDeckBlockHeader("text", "\n# Section Title\nShort intro line.") {
		t.Fatalf("expected heading with short intro to be treated as header")
	}
	if isDeckBlockHeader("attachment", "# Section Title") {
		t.Fatalf("expected attachment block not to be treated as header")
	}
	if isDeckBlockHeader("text", "# Title\n| col1 | col2 |") {
		t.Fatalf("expected heading with table not to be treated as header")
	}
	if isDeckBlockHeader("text", "# Title\n```\ncode\n```") {
		t.Fatalf("expected heading with code block not to be treated as header")
	}
	if isDeckBlockHeader("text", "# Title\n## Subheading") {
		t.Fatalf("expected heading with subheading not to be treated as header")
	}
	if isDeckBlockHeader("text", "# Title\n"+strings.Repeat("a", 401)) {
		t.Fatalf("expected heading with body > 400 UTF-16 units not to be treated as header")
	}
}

func TestParseOffsetCursor(t *testing.T) {
	if n, err := parseOffsetCursor(""); err != nil || n != 0 {
		t.Fatalf("empty cursor = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := parseOffsetCursor("o40"); err != nil || n != 40 {
		t.Fatalf("o40 cursor = (%d, %v), want (40, nil)", n, err)
	}
	if n, err := parseOffsetCursor("15"); err != nil || n != 15 {
		t.Fatalf("15 cursor = (%d, %v), want (15, nil)", n, err)
	}
	if _, err := parseOffsetCursor("bad"); err == nil {
		t.Fatalf("expected error for malformed cursor")
	}
}

func TestUIListDocumentsHandlerValidation(t *testing.T) {
	rt := &Router{deps: Dependencies{}}
	operatorActor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	withOp := func(req *http.Request) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), actorContextKey{}, operatorActor))
	}

	req := withOp(httptest.NewRequest(http.MethodGet, "/api/v3/ui/documents?view=bogus", nil))
	rec := httptest.NewRecorder()
	rt.handleUIListDocumentsParity(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown view status = %d, want 422", rec.Code)
	}

	req = withOp(httptest.NewRequest(http.MethodGet, "/api/v3/ui/documents?after=invalid", nil))
	rec = httptest.NewRecorder()
	rt.handleUIListDocumentsParity(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid cursor status = %d, want 422", rec.Code)
	}

	req = withOp(httptest.NewRequest(http.MethodGet, "/api/v3/ui/documents?view=for_me&limit=1", nil))
	rec = httptest.NewRecorder()
	rt.handleUIListDocumentsParity(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid empty-db request status = %d, want 200", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	counts, ok := payload["counts"].(map[string]any)
	if !ok {
		t.Fatalf("missing counts object in response")
	}
	for _, k := range []string{"for_me", "to_decide", "notes", "filed", "archived", "new"} {
		if _, exists := counts[k]; !exists {
			t.Fatalf("missing count key %q", k)
		}
	}

	// Empty ids body on POST /api/v3/ui/documents/file returns 422.
	req = withOp(httptest.NewRequest(http.MethodPost, "/api/v3/ui/documents/file", bytes.NewBufferString(`{"ids":[]}`)))
	rec = httptest.NewRecorder()
	rt.handleUIFileDocuments(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty ids status = %d, want 422", rec.Code)
	}
}
