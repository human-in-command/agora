package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// The tests in this file prove that the typed responses, system events and
// helpers of the documents batch write the exact same JSON bytes and outputs as
// the untyped maps they replaced.

func TestDeckVisitAndDocumentWireUnchanged(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 19, 10, 0, 0, 123, time.UTC)

	visitAfter := deckVisitResponse{
		OK:     true,
		SeenAt: at.Format(time.RFC3339Nano),
	}
	visitBefore := struct {
		OK     bool   `json:"ok"`
		SeenAt string `json:"seen_at"`
		News   any    `json:"news"`
	}{
		OK:     true,
		SeenAt: at.Format(time.RFC3339Nano),
	}
	assertSameWire(t, "deckVisitResponse", visitBefore, visitAfter)

	deckID := int64(42)
	pinnedBy := "louis"
	content := "Body with <tag> & ampersand"
	doc := domain.Document{
		ID:        7,
		ThreadID:  11,
		DeckID:    &deckID,
		Title:     "Spec <v1> & notes",
		Version:   2,
		Author:    goldenAuthor(),
		Audience:  "human",
		PinnedAt:  &at,
		PinnedBy:  pinnedBy,
		CreatedAt: at,
		Content:   content,
	}

	for _, includeContent := range []bool{false, true} {
		after := documentToJSON(doc, includeContent)
		before := struct {
			ID         int64                 `json:"id"`
			ThreadID   int64                 `json:"thread_id"`
			DeckID     *int64                `json:"deck_id"`
			Title      string                `json:"title"`
			Version    int                   `json:"version"`
			Author     actorIdentityResponse `json:"author"`
			Audience   string                `json:"audience"`
			Pinned     bool                  `json:"pinned"`
			PinnedAt   *string               `json:"pinned_at"`
			PinnedBy   *string               `json:"pinned_by"`
			CreatedAt  string                `json:"created_at"`
			ArchivedAt *string               `json:"archived_at"`
			ArchivedBy *string               `json:"archived_by"`
			SecretLike []any                 `json:"secret_like"`
			Content    *string               `json:"content,omitempty"`
		}{
			ID:         doc.ID,
			ThreadID:   doc.ThreadID,
			DeckID:     doc.DeckID,
			Title:      doc.Title,
			Version:    doc.Version,
			Author:     actorIdentityToJSON(doc.Author),
			Audience:   doc.Audience,
			Pinned:     doc.PinnedAt != nil,
			PinnedAt:   optionalTimeString(doc.PinnedAt),
			PinnedBy:   optionalString(doc.PinnedBy),
			CreatedAt:  doc.CreatedAt.UTC().Format(time.RFC3339Nano),
			ArchivedAt: optionalTimeString(doc.ArchivedAt),
			ArchivedBy: optionalString(doc.ArchivedBy),
			SecretLike: []any{},
		}
		if includeContent {
			c := doc.Content
			before.Content = &c
		}
		assertSameWire(t, fmt.Sprintf("documentToJSON(includeContent=%v)", includeContent), before, after)
	}
}

func TestDocumentAndDeckLifecycleEventsWireUnchanged(t *testing.T) {
	t.Parallel()
	const (
		whoName  = "Louis <admin>"
		title    = "Plan <Q1> & Review"
		threadID = int64(5141)
		docID    = int64(99)
	)

	for _, op := range []string{"archiver", "restaurer"} {
		before := map[string]any{
			"par":         "humain",
			"qui":         whoName,
			"titre":       title,
			"document":    docID,
			"fil":         threadID,
			"archive_doc": op,
		}
		after := documentArchiveEvent{
			ArchiveDoc: op,
			Document:   docID,
			Fil:        threadID,
			Par:        "humain",
			Qui:        whoName,
			Titre:      title,
		}
		assertSameWire(t, "documentArchiveEvent/"+op, before, after)

		deckBefore := map[string]any{
			"par":         "humain",
			"qui":         whoName,
			"titre":       title,
			"document":    docID,
			"fil":         threadID,
			"travail":     true,
			"archive_doc": op,
		}
		deckAfter := deckLifecycleEvent{
			ArchiveDoc: op,
			Document:   docID,
			Fil:        threadID,
			Par:        "humain",
			Qui:        whoName,
			Titre:      title,
			Travail:    true,
		}
		assertSameWire(t, "deckLifecycleEvent/archive/"+op, deckBefore, deckAfter)
	}

	for _, ep := range []string{"epingler", "desepingler"} {
		before := map[string]any{
			"par":         "humain",
			"qui":         whoName,
			"titre":       title,
			"document":    docID,
			"fil":         threadID,
			"travail":     true,
			"epingle_doc": ep,
		}
		after := deckLifecycleEvent{
			Document:   docID,
			EpingleDoc: ep,
			Fil:        threadID,
			Par:        "humain",
			Qui:        whoName,
			Titre:      title,
			Travail:    true,
		}
		assertSameWire(t, "deckLifecycleEvent/pin/"+ep, before, after)
	}
}

func formerBuildDeckReviewExitMessage(threadID int64, deck domain.Deck, whoName string, remarks []domain.BlockRemark) (string, map[string]any, bool) {
	if len(remarks) == 0 && deck.Nature != "decide" {
		return "", nil, false
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deck.ID,
		"fil":         threadID,
		"travail":     true,
		"archive_doc": "archiver",
		"fini":        true,
		"range":       true,
		"round":       max(deck.Round, 1),
	}
	if len(remarks) == 0 {
		return fmt.Sprintf("%s finished with %q", whoName, deck.Title), eventData, true
	}
	shortSummary, detail := buildFeedbackSummaries(deck, deck.Blocks, remarks)
	eventData["retours"] = true
	if shortSummary != "" {
		eventData["resume"] = shortSummary
	}
	if detail != "" {
		eventData["detail"] = detail
	}
	head := fmt.Sprintf("%s finished with %q", whoName, deck.Title)
	if shortSummary != "" {
		head += fmt.Sprintf(" (%s)", shortSummary)
	}
	head += fmt.Sprintf(" — odea deck read %d %d", threadID, deck.ID)
	content := head
	if detail != "" {
		content = head + "\n" + detail
	}
	return content, eventData, true
}

func TestDeckReviewExitMessageWireUnchanged(t *testing.T) {
	t.Parallel()
	blkID := int64(12)
	heading := "Block <1> & 2"
	deck := domain.Deck{
		ID:     55,
		Title:  "Decision <A> & B",
		Nature: "decide",
		Round:  0,
		Blocks: []domain.Block{
			{ID: blkID, Type: "markdown", Content: &heading},
		},
	}
	remarks := []domain.BlockRemark{
		{
			ID:      1,
			BlockID: &blkID,
			Body:    "Fix <this> & that",
			Anchor:  []byte(`{"quote":"old <text> & more"}`),
		},
	}

	cases := []struct {
		name    string
		deck    domain.Deck
		remarks []domain.BlockRemark
	}{
		{"decide_no_remarks", deck, nil},
		{"read_no_remarks", domain.Deck{ID: 56, Title: "Read", Nature: "read", Round: 2}, nil},
		{"with_remarks", deck, remarks},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bContent, bData, bEmit := formerBuildDeckReviewExitMessage(99, tc.deck, "Louis", tc.remarks)
			aContent, aData, aEmit := buildDeckReviewExitMessage(99, tc.deck, "Louis", tc.remarks)
			if bContent != aContent || bEmit != aEmit {
				t.Fatalf("mismatch: before=(%q,%v) after=(%q,%v)", bContent, bEmit, aContent, aEmit)
			}
			if bEmit {
				assertSameWire(t, tc.name, bData, aData)
			}
		})
	}
}

func formerGroupDeckFileEvent(rawEventData []byte, createdAt, now time.Time, in deckFileGroupInput) ([]byte, int, bool, error) {
	var prevData map[string]any
	if len(rawEventData) == 0 || json.Unmarshal(rawEventData, &prevData) != nil || prevData == nil {
		return nil, 0, false, nil
	}
	prevCount := 0
	if f, ok := prevData["fichiers"].(float64); ok && f >= 1 {
		prevCount = int(f)
	}
	lastAt := createdAt.UTC()
	if rawLast, ok := prevData["dernier"].(string); ok && rawLast != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, rawLast); err == nil {
			lastAt = parsed.UTC()
		} else if parsed, err := time.Parse(time.RFC3339, rawLast); err == nil {
			lastAt = parsed.UTC()
		}
	}
	gap := now.Sub(lastAt)
	if prevCount < 1 || gap < 0 || gap > deckFileGroupingWindow {
		return nil, 0, false, nil
	}
	newCount := prevCount + 1
	var blocs []int64
	if rawBlocs, ok := prevData["blocs"].([]any); ok {
		for _, b := range rawBlocs {
			if bf, ok := b.(float64); ok && bf > 0 {
				blocs = append(blocs, int64(bf))
			}
		}
	}
	blocs = append(blocs, in.blockID)
	prevData["par"] = in.by
	prevData["qui"] = in.whoName
	prevData["titre"] = in.title
	prevData["document"] = in.deckID
	prevData["fil"] = in.threadID
	prevData["travail"] = true
	prevData["fichiers"] = newCount
	prevData["blocs"] = blocs
	prevData["dernier"] = now.Format(time.RFC3339Nano)
	updatedRaw, err := json.Marshal(prevData)
	if err != nil {
		return nil, 0, false, err
	}
	return updatedRaw, newCount, true, nil
}

func TestGroupDeckFileEventWireUnchanged(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	now := created.Add(2 * time.Minute)
	in := deckFileGroupInput{
		by:       "agent",
		whoName:  "Agent <1>",
		title:    "Files & <Docs>",
		deckID:   10,
		threadID: 20,
		blockID:  30,
	}

	inputs := []string{
		"", "null", "[]", "not-json",
		`{"fichiers":0}`,
		`{"fichiers":"2"}`,
		fmt.Sprintf(`{"fichiers":1,"dernier":%q}`, created.Add(-10*time.Minute).Format(time.RFC3339Nano)),
		fmt.Sprintf(`{"fichiers":1,"dernier":%q}`, now.Add(time.Minute).Format(time.RFC3339)),
		fmt.Sprintf(`{"fichiers":2,"blocs":[10,0,"bad",20],"dernier":%q,"extra":{"z":1,"a":"<tag>&"}}`, created.Add(time.Minute).Format(time.RFC3339Nano)),
		`{"fichiers":1,"blocs":[]}`,
	}

	for i, raw := range inputs {
		bBytes, bCount, bOK, bErr := formerGroupDeckFileEvent([]byte(raw), created, now, in)
		aBytes, aCount, aOK, aErr := groupDeckFileEvent([]byte(raw), created, now, in)
		if (bErr != nil) != (aErr != nil) || bCount != aCount || bOK != aOK || string(bBytes) != string(aBytes) {
			t.Errorf("case %d (%s): mismatch\nbefore: (%s, %d, %v, %v)\n after: (%s, %d, %v, %v)",
				i, raw, bBytes, bCount, bOK, bErr, aBytes, aCount, aOK, aErr)
		}
	}
}

func formerRemarkAnchorSuffix(anchor []byte) string {
	if len(anchor) == 0 {
		return ""
	}
	var anchorMap map[string]any
	if json.Unmarshal(anchor, &anchorMap) != nil {
		return ""
	}
	if q, ok := anchorMap["quote"].(string); ok && strings.TrimSpace(q) != "" {
		return fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
	}
	if q, ok := anchorMap["citation"].(string); ok && strings.TrimSpace(q) != "" {
		return fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
	}
	return ""
}

func TestRemarkAnchorSuffixUnchanged(t *testing.T) {
	t.Parallel()
	cases := []string{
		"", "null", "[]", "not-json", "{}",
		`{"quote":"a <b>&</b> c"}`,
		`{"Quote":"upper"}`,
		`{"quote":123,"citation":"fallback <q>"}`,
		`{"quote":null,"citation":"   "}`,
		`{"other":"x"}`,
	}
	for _, raw := range cases {
		if b, a := formerRemarkAnchorSuffix([]byte(raw)), remarkAnchorSuffix([]byte(raw)); b != a {
			t.Errorf("anchor %q: before=%q after=%q", raw, b, a)
		}
	}
}

func TestStaleBlockVersionRefusalUnchanged(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 19, 10, 0, 0, 123, time.UTC)
	before := domain.Conflict(
		apiv3.CodeStaleVersion,
		"Block version mismatch.",
		"Reload the block and retry with its current version.",
	).WithDetails(map[string]any{
		"current_version": 4,
		"current_by":      "louis@sentinel",
		"current_at":      at.UTC().Format(time.RFC3339Nano),
	})
	after := domain.StaleBlockVersion(4, "louis@sentinel", at)
	bStatus, bResp := domain.ToErrorResponse(before)
	aStatus, aResp := domain.ToErrorResponse(after)
	if bStatus != aStatus {
		t.Fatalf("status mismatch: before=%d after=%d", bStatus, aStatus)
	}
	assertSameWire(t, "StaleBlockVersion", bResp, aResp)
}

func TestDeckInboxItemToJSONCommentAndPinnedByUnchanged(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	empty := ""
	decided := "decided"
	pinnedBy := "louis"

	for _, tc := range []struct {
		name     string
		comment  *string
		pinnedBy *string
	}{
		{"both_nil", nil, nil},
		{"both_empty", &empty, &empty},
		{"both_set", &decided, &pinnedBy},
	} {
		it := deckInboxItem{
			row: deckInboxRow{
				ID:            1,
				ThreadID:      2,
				ThreadSubject: "Sub",
				Title:         "Doc",
				Nature:        "read",
				Audience:      "human",
				DeckState:     "open",
				Round:         1,
				PinnedBy:      tc.pinnedBy,
				Author:        "agent",
				ThreadState:   "open",
				CreatedAt:     at,
			},
			state:      "open",
			comment:    tc.comment,
			activityAt: at,
		}
		after := it.toJSON()
		var bComment, bPinnedBy any
		if tc.comment != nil && *tc.comment != "" {
			bComment = *tc.comment
		}
		if tc.pinnedBy != nil && *tc.pinnedBy != "" {
			bPinnedBy = *tc.pinnedBy
		}
		before := struct {
			ID                   int64        `json:"id"`
			ThreadID             int64        `json:"thread_id"`
			ThreadSubject        string       `json:"thread_subject"`
			OriginThreadID       int64        `json:"origin_thread_id"`
			OriginThreadSubject  string       `json:"origin_thread_subject"`
			IsOrigin             bool         `json:"is_origin"`
			AccessMode           string       `json:"access_mode"`
			AttachedThreads      any          `json:"attached_threads"`
			AttachedCount        int          `json:"attached_count"`
			Title                string       `json:"title"`
			Nature               string       `json:"nature"`
			Audience             string       `json:"audience"`
			DeckState            string       `json:"deck_state"`
			Round                int          `json:"round"`
			ToReview             int          `json:"to_review"`
			Blocks               int          `json:"blocks"`
			ActivityAt           string       `json:"activity_at"`
			SeenAt               any          `json:"seen_at"`
			News                 deckNewsJSON `json:"news"`
			State                string       `json:"state"`
			Comment              any          `json:"comment"`
			OpenedAt             any          `json:"opened_at"`
			FiledAt              any          `json:"filed_at"`
			ArchivedAt           any          `json:"archived_at"`
			Pinned               bool         `json:"pinned"`
			PinnedAt             any          `json:"pinned_at"`
			PinnedBy             any          `json:"pinned_by"`
			Author               string       `json:"author"`
			AuthorRole           any          `json:"author_role"`
			ThreadState          string       `json:"thread_state"`
			CreatedAt            string       `json:"created_at"`
			VersionMax           int          `json:"version_max"`
			Resuming             bool         `json:"resuming"`
			PreviewAttachmentIDs []int64      `json:"preview_attachment_ids"`
			Excerpt              string       `json:"excerpt"`
			HasImages            bool         `json:"has_images"`
			HasText              bool         `json:"has_text"`
			HasFiles             bool         `json:"has_files"`
			Spaces               *[]string    `json:"spaces,omitempty"`
			AllSpaces            *bool        `json:"all_spaces,omitempty"`
			ContextProjects      *[]string    `json:"context_projects,omitempty"`
		}{
			ID:                   after.ID,
			ThreadID:             after.ThreadID,
			ThreadSubject:        after.ThreadSubject,
			OriginThreadID:       after.OriginThreadID,
			OriginThreadSubject:  after.OriginThreadSubject,
			IsOrigin:             after.IsOrigin,
			AccessMode:           after.AccessMode,
			AttachedThreads:      after.AttachedThreads,
			AttachedCount:        after.AttachedCount,
			Title:                after.Title,
			Nature:               after.Nature,
			Audience:             after.Audience,
			DeckState:            after.DeckState,
			Round:                after.Round,
			ToReview:             after.ToReview,
			Blocks:               after.Blocks,
			ActivityAt:           after.ActivityAt,
			SeenAt:               after.SeenAt,
			News:                 after.News,
			State:                after.State,
			Comment:              bComment,
			OpenedAt:             after.OpenedAt,
			FiledAt:              after.FiledAt,
			ArchivedAt:           after.ArchivedAt,
			Pinned:               after.Pinned,
			PinnedAt:             after.PinnedAt,
			PinnedBy:             bPinnedBy,
			Author:               after.Author,
			AuthorRole:           after.AuthorRole,
			ThreadState:          after.ThreadState,
			CreatedAt:            after.CreatedAt,
			VersionMax:           after.VersionMax,
			Resuming:             after.Resuming,
			PreviewAttachmentIDs: after.PreviewAttachmentIDs,
			Excerpt:              after.Excerpt,
			HasImages:            after.HasImages,
			HasText:              after.HasText,
			HasFiles:             after.HasFiles,
			Spaces:               after.Spaces,
			AllSpaces:            after.AllSpaces,
			ContextProjects:      after.ContextProjects,
		}
		assertSameWire(t, "deckInboxItem.toJSON/"+tc.name, before, after)
	}
}
