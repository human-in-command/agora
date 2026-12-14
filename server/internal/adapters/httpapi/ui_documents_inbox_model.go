package httpapi

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	deckAutoFileDays     = 3
	deckBatchIDsMax      = 200
	deckPreviewMaxImages = 6
	deckPreviewMaxRunes  = 160
)

type deckNews struct {
	Added    int
	Modified int
	Remarks  int
	Replies  int
}

func (n deckNews) hasAny() bool {
	return n.Added > 0 || n.Modified > 0 || n.Remarks > 0 || n.Replies > 0
}

func (n deckNews) toJSON() map[string]any {
	return map[string]any{
		"added":    n.Added,
		"modified": n.Modified,
		"remarks":  n.Remarks,
		"replies":  n.Replies,
	}
}

type deckInboxRow struct {
	ID                  int64
	ThreadID            int64
	ThreadSubject       string
	OriginThreadID      int64
	OriginThreadSubject string
	IsOrigin            bool
	AccessMode          string
	Title               string
	Nature              string
	Audience            string
	DeckState           string
	Round               int
	ReadyAt             *time.Time
	CreatedAt           time.Time
	ArchivedAt          *time.Time
	PinnedAt            *time.Time
	PinnedBy            *string
	OwnerAgent          int64
	ThreadState         string
	ThreadClosedAt      *time.Time
	Author              string
	AuthorRole          string
	SeenAt              *time.Time
	MaxBlockID          int64
	MaxRemarkID         int64
	MaxVersionID        int64
	OpenedAt            *time.Time
	FiledAt             *time.Time
	FiledComment        *string
	DismissedAt         *time.Time
	LiveBlocks          int
	VersionMax          int
	WaitingAgent        bool
	BlockUpdatedAt      *time.Time
	RemarkAt            *time.Time
}

func deckInboxRowFromPort(r ports.DeckInboxQueryRow) deckInboxRow {
	return deckInboxRow{
		ID:                  r.ID,
		ThreadID:            r.ThreadID,
		ThreadSubject:       r.ThreadSubject,
		OriginThreadID:      r.OriginThreadID,
		OriginThreadSubject: r.OriginThreadSubject,
		IsOrigin:            r.IsOrigin,
		AccessMode:          r.AccessMode,
		Title:               r.Title,
		Nature:              r.Nature,
		Audience:            r.Audience,
		DeckState:           r.DeckState,
		Round:               r.Round,
		ReadyAt:             r.ReadyAt,
		CreatedAt:           r.CreatedAt,
		ArchivedAt:          r.ArchivedAt,
		PinnedAt:            r.PinnedAt,
		PinnedBy:            r.PinnedBy,
		OwnerAgent:          r.OwnerAgent,
		ThreadState:         r.ThreadState,
		ThreadClosedAt:      r.ThreadClosedAt,
		Author:              r.Author,
		AuthorRole:          r.AuthorRole,
		SeenAt:              r.SeenAt,
		MaxBlockID:          r.MaxBlockID,
		MaxRemarkID:         r.MaxRemarkID,
		MaxVersionID:        r.MaxVersionID,
		OpenedAt:            r.OpenedAt,
		FiledAt:             r.FiledAt,
		FiledComment:        r.FiledComment,
		DismissedAt:         r.DismissedAt,
		LiveBlocks:          r.LiveBlocks,
		VersionMax:          r.VersionMax,
		WaitingAgent:        r.WaitingAgent,
		BlockUpdatedAt:      r.BlockUpdatedAt,
		RemarkAt:            r.RemarkAt,
	}
}

type deckInboxItem struct {
	row             deckInboxRow
	toReview        int
	news            deckNews
	state           string
	comment         *string
	activityAt      time.Time
	resuming        bool
	attachedThreads []domain.DeckThreadLink
}

type deckViewCounts struct {
	ForMe    int
	ToDecide int
	Notes    int
	Filed    int
	Archived int
	New      int
}

func (c deckViewCounts) toJSON() map[string]any {
	return map[string]any{
		"for_me":    c.ForMe,
		"to_decide": c.ToDecide,
		"notes":     c.Notes,
		"filed":     c.Filed,
		"archived":  c.Archived,
		"new":       c.New,
	}
}

func isValidDeckInboxView(view string) bool {
	switch view {
	case "", "for_me", "to_decide", "notes", "filed", "archived", "all":
		return true
	default:
		return false
	}
}

func parseOffsetCursor(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if strings.HasPrefix(s, "o") && len(s) > 1 {
		n, err := strconv.Atoi(s[1:])
		if err == nil && n >= 0 {
			return n, nil
		}
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n, nil
	}
	return 0, domain.InvalidInput(
		apiv3.CodeInvalidField,
		"after: unknown cursor; pass back the received next_cursor value as-is.",
		"Fix the after cursor parameter and retry the request.",
	)
}

func computeDeckActivityAt(createdAt time.Time, blockUpdatedAt, remarkAt *time.Time) time.Time {
	best := createdAt
	if blockUpdatedAt != nil && blockUpdatedAt.After(best) {
		best = *blockUpdatedAt
	}
	if remarkAt != nil && remarkAt.After(best) {
		best = *remarkAt
	}
	return best
}

func isDeckFiledAutomatically(audience, threadState string, threadClosedAt, dismissedAt *time.Time, now time.Time) bool {
	if audience != "human" || threadState != "closed" {
		return false
	}
	if threadClosedAt == nil {
		return false
	}
	cutoff := now.Add(-deckAutoFileDays * 24 * time.Hour)
	if threadClosedAt.After(cutoff) {
		return false
	}
	if dismissedAt != nil && !dismissedAt.Before(*threadClosedAt) {
		return false
	}
	return true
}

func computeDeckState(row deckInboxRow, news deckNews, now time.Time) (string, *string) {
	hasNews := news.hasAny()
	if row.FiledAt != nil {
		if hasNews || (row.DeckState == "ready" && row.ReadyAt != nil && row.ReadyAt.After(*row.FiledAt)) {
			return "modified", nil
		}
		return "filed", row.FiledComment
	}
	if isDeckFiledAutomatically(row.Audience, row.ThreadState, row.ThreadClosedAt, row.DismissedAt, now) {
		auto := "automatic"
		return "filed", &auto
	}
	if row.OpenedAt == nil {
		return "new", nil
	}
	if hasNews {
		return "modified", nil
	}
	return "open", nil
}

func keepDeckView(item deckInboxItem, view string) bool {
	if view == "archived" {
		return item.row.ArchivedAt != nil
	}
	if item.row.ArchivedAt != nil {
		return false
	}
	isFiled := item.state == "filed"
	switch view {
	case "all":
		return true
	case "":
		return !isFiled
	case "filed":
		return isFiled
	}
	if isFiled {
		return false
	}
	switch view {
	case "notes":
		return item.row.Audience == "agents"
	case "to_decide":
		return item.row.Nature == "decide"
	default:
		return item.row.Audience != "agents" && item.row.Nature != "decide"
	}
}

func isYesterday(instant, now time.Time, loc *time.Location) bool {
	loc = domain.LocationOrUTC(loc)
	yNow := now.In(loc).AddDate(0, 0, -1)
	inst := instant.In(loc)
	return inst.Year() == yNow.Year() && inst.Month() == yNow.Month() && inst.Day() == yNow.Day()
}

func keepDeckFilters(item deckInboxItem, now time.Time, toDecide, modified, yesterday bool, loc *time.Location) bool {
	if toDecide && (item.row.Nature != "decide" || item.toReview <= 0) {
		return false
	}
	if modified && !item.news.hasAny() {
		return false
	}
	if yesterday && !isYesterday(item.activityAt, now, loc) {
		return false
	}
	return true
}

func countDeckViews(items []deckInboxItem) deckViewCounts {
	var c deckViewCounts
	for _, it := range items {
		if keepDeckView(it, "for_me") {
			c.ForMe++
		}
		if keepDeckView(it, "to_decide") {
			c.ToDecide++
		}
		if keepDeckView(it, "notes") {
			c.Notes++
		}
		if keepDeckView(it, "filed") {
			c.Filed++
		}
		if keepDeckView(it, "archived") {
			c.Archived++
		}
		if it.row.ArchivedAt == nil && it.row.Audience != "agents" && it.state == "new" {
			c.New++
		}
	}
	return c
}

func sortDeckInboxItems(items []deckInboxItem) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].activityAt.Equal(items[j].activityAt) {
			return items[i].activityAt.After(items[j].activityAt)
		}
		return items[i].row.ID > items[j].row.ID
	})
}

func (it deckInboxItem) toJSON() map[string]any {
	var commentVal any
	if it.comment != nil && *it.comment != "" {
		commentVal = *it.comment
	}
	var pinnedByVal any
	if it.row.PinnedBy != nil && *it.row.PinnedBy != "" {
		pinnedByVal = *it.row.PinnedBy
	}
	versionMax := it.row.VersionMax
	if versionMax < 1 {
		versionMax = 1
	}
	originThreadID := it.row.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = it.row.ThreadID
	}
	originThreadSubject := it.row.OriginThreadSubject
	if originThreadSubject == "" {
		originThreadSubject = it.row.ThreadSubject
	}
	accessMode, _ := domain.NormalizeDeckAccessMode(it.row.AccessMode)
	if accessMode == "" {
		accessMode = domain.DeckAccessModeEdit
	}
	attachedJSON, attachedCount := deckThreadLinksToJSON(it.attachedThreads)
	return map[string]any{
		"id":                    it.row.ID,
		"thread_id":             it.row.ThreadID,
		"thread_subject":        it.row.ThreadSubject,
		"origin_thread_id":      originThreadID,
		"origin_thread_subject": originThreadSubject,
		"is_origin":             it.row.IsOrigin,
		"access_mode":           accessMode,
		"attached_threads":      attachedJSON,
		"attached_count":        attachedCount,
		"title":                 it.row.Title,
		"nature":                it.row.Nature,
		"audience":              it.row.Audience,
		"deck_state":            it.row.DeckState,
		"round":                 it.row.Round,
		"to_review":             it.toReview,
		"blocks":                it.row.LiveBlocks,
		"activity_at":           it.activityAt.UTC().Format(time.RFC3339Nano),
		"seen_at":               nullableTime(it.row.SeenAt),
		"news":                  it.news.toJSON(),
		"state":                 it.state,
		"comment":               commentVal,
		"opened_at":             nullableTime(it.row.OpenedAt),
		"filed_at":              nullableTime(it.row.FiledAt),
		"archived_at":           nullableTime(it.row.ArchivedAt),
		"pinned":                it.row.PinnedAt != nil,
		"pinned_at":             nullableTime(it.row.PinnedAt),
		"pinned_by":             pinnedByVal,
		"author":                it.row.Author,
		"author_role":           nullableString(it.row.AuthorRole),
		"thread_state":          it.row.ThreadState,
		"created_at":            it.row.CreatedAt.UTC().Format(time.RFC3339Nano),
		"version_max":           versionMax,
		"resuming":              it.resuming,
	}
}

type deckPreview struct {
	PreviewAttachmentIDs []int64
	Excerpt              string
	HasImages            bool
	HasText              bool
	HasFiles             bool
}

type attachmentDeckInfo struct {
	DeckID        int64
	DocumentTitle string
}

var (
	deckMDLinkPattern             = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	deckMDTableSepPattern         = regexp.MustCompile(`^(?:\|?\s*:?-{3,}:?\s*(?:\|\s*:?-{3,}:?\s*)+\|?|\|\s*:?-{3,}:?\s*\|)$`)
	deckMDHRulePattern            = regexp.MustCompile(`^(?:[-*_]\s*){3,}$`)
	deckMDItalicUnderscorePattern = regexp.MustCompile(`(^|[\s(\[{"'.,;:!?])_([^_\n]+?)_([\s)\]}"'.,;:!?]|$)`)
)

func stripLeadingMarkdownHeader(line string) string {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(s, "#") {
		return s
	}
	trimmed := strings.TrimLeft(s, "#")
	if trimmed == "" || trimmed[0] == ' ' || trimmed[0] == '\t' {
		return strings.TrimSpace(trimmed)
	}
	return s
}

func stripInlineMarkdown(text string) string {
	s := deckMDLinkPattern.ReplaceAllString(text, "$1")
	s = strings.NewReplacer("`", "", "~~", "", "*", "", "__", "").Replace(s)
	// Run twice so adjacent italic spans sharing a space (e.g. "_a_ _b_") both strip.
	s = deckMDItalicUnderscorePattern.ReplaceAllString(s, "$1$2$3")
	s = deckMDItalicUnderscorePattern.ReplaceAllString(s, "$1$2$3")
	return strings.Join(strings.Fields(s), " ")
}

func cleanDeckExcerptTableLine(s string) string {
	rawCells := strings.Split(s, "|")
	cells := make([]string, 0, len(rawCells))
	for _, cell := range rawCells {
		if c := stripInlineMarkdown(cell); c != "" {
			cells = append(cells, c)
		}
	}
	return strings.Join(cells, " · ")
}

func cleanDeckExcerptLine(line string) string {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") {
		return ""
	}
	if deckMDHRulePattern.MatchString(s) || deckMDTableSepPattern.MatchString(s) {
		return ""
	}
	for strings.HasPrefix(s, ">") {
		s = strings.TrimLeft(s[1:], " \t")
	}
	s = stripLeadingMarkdownHeader(s)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "|") || strings.Contains(s, " | ") || (strings.Contains(s, "|") && strings.HasSuffix(s, "|")) {
		return cleanDeckExcerptTableLine(s)
	}
	return stripInlineMarkdown(s)
}

func buildDeckExcerpt(content string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		if cleaned := cleanDeckExcerptLine(line); cleaned != "" {
			parts = append(parts, cleaned)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	joined := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	runes := []rune(joined)
	if len(runes) > deckPreviewMaxRunes {
		truncated := strings.TrimRight(string(runes[:deckPreviewMaxRunes-1]), " \t\n\r")
		return truncated + "…"
	}
	return joined
}

func applyDeckPreview(item map[string]any, p deckPreview) {
	ids := p.PreviewAttachmentIDs
	if ids == nil {
		ids = []int64{}
	}
	item["preview_attachment_ids"] = ids
	item["excerpt"] = p.Excerpt
	item["has_images"] = p.HasImages
	item["has_text"] = p.HasText
	item["has_files"] = p.HasFiles
}
