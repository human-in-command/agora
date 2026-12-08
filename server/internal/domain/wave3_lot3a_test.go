package domain

import (
	"strings"
	"testing"
	"time"
)

func TestSecretDeliveredBodyCarriesInstructionNoteAndPlaintext(t *testing.T) {
	note := "deploy key"
	body := SecretDeliveredBody("alice", &note, "p@ss\nline2")
	if !strings.Contains(body, "Secret intentionally shared by alice") {
		t.Fatalf("missing mandatory instruction: %q", body)
	}
	if !strings.Contains(body, "What it is for: deploy key") {
		t.Fatalf("missing note: %q", body)
	}
	if !strings.HasSuffix(body, "Secret:\np@ss\nline2") {
		t.Fatalf("plaintext must come last: %q", body)
	}
	if strings.Contains(SecretDeliveredBody("alice", nil, "x"), "What it is for") {
		t.Fatal("no note line expected without a note")
	}
}

func TestNewPermissionBlockNormalizes(t *testing.T) {
	if NewPermissionBlock("  ", "") != nil {
		t.Fatal("empty block must be nil")
	}
	p := NewPermissionBlock("Bash\x00", "ls\x07 -la\n"+strings.Repeat("x", 600))
	if p == nil || p.Tool != "Bash" {
		t.Fatalf("unexpected tool: %+v", p)
	}
	if strings.ContainsRune(p.Description, 0x07) {
		t.Fatal("control characters must be replaced")
	}
	if got := len([]rune(p.Description)); got != PermissionDescriptionMaxRunes {
		t.Fatalf("description length = %d, want %d", got, PermissionDescriptionMaxRunes)
	}
	if !strings.Contains(p.Description, "\n") {
		t.Fatal("newlines must be kept")
	}
}

func TestPermissionBlockKey(t *testing.T) {
	since := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	perm := NewPermissionBlock("Bash", "")
	cases := []struct {
		name   string
		state  string
		detail string
		since  *time.Time
		perm   *PermissionBlock
		want   bool
	}{
		{"prompt", "waiting", "permission prompt", &since, nil, true},
		{"sandbox", "waiting", "Sandbox Request", &since, nil, true},
		{"block only", "waiting", "", &since, perm, true},
		{"other detail", "waiting", "idle prompt", &since, nil, false},
		{"not waiting", "working", "permission prompt", &since, nil, false},
		{"no since", "waiting", "permission prompt", nil, nil, false},
	}
	for _, c := range cases {
		got := PermissionBlockKey(c.state, c.detail, c.since, c.perm)
		if (got != "") != c.want {
			t.Errorf("%s: key=%q want present=%v", c.name, got, c.want)
		}
	}
}

func TestDecidePermissionWait(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	old := now.Add(-11 * time.Minute).Format(time.RFC3339Nano)
	recent := now.Add(-time.Minute).Format(time.RFC3339Nano)
	th := PermissionWaitDefaultThreshold

	if closeIDs, create := DecidePermissionWait("waiting", old, nil, false, now, th); len(closeIDs) != 0 || !create {
		t.Fatalf("long block must create: close=%v create=%v", closeIDs, create)
	}
	if _, create := DecidePermissionWait("waiting", recent, nil, false, now, th); create {
		t.Fatal("short block must not create")
	}
	if _, create := DecidePermissionWait("waiting", old, nil, true, now, th); create {
		t.Fatal("one card per block: a closed or seen card forbids another")
	}
	open := []OpenPermissionWait{{ID: 7, Key: old}}
	if closeIDs, create := DecidePermissionWait("waiting", old, open, true, now, th); len(closeIDs) != 0 || create {
		t.Fatalf("same block keeps the open card: close=%v create=%v", closeIDs, create)
	}
	if closeIDs, _ := DecidePermissionWait("working", "", open, true, now, th); len(closeIDs) != 1 || closeIDs[0] != 7 {
		t.Fatalf("leaving the block closes the card: %v", closeIDs)
	}
	if closeIDs, _ := DecidePermissionWait("waiting", recent, open, false, now, th); len(closeIDs) != 1 {
		t.Fatalf("another block closes the old card: %v", closeIDs)
	}
	if closeIDs, create := DecidePermissionWait("unknown", "", open, true, now, th); len(closeIDs) != 0 || create {
		t.Fatal("unknown state closes and creates nothing")
	}
	if closeIDs, create := DecidePermissionWait("waiting", old, open, false, now, 0); create || len(closeIDs) != 0 {
		t.Fatalf("threshold 0 disables creation only: close=%v create=%v", closeIDs, create)
	}
	if closeIDs, create := DecidePermissionWait("idle", "", open, true, now, 0); create || len(closeIDs) != 1 {
		t.Fatal("threshold 0 still closes open cards")
	}
}

func TestDecideAnnouncementTakeOrder(t *testing.T) {
	author := int64(5)
	base := AnnouncementTakeState{MessageID: 9, AuthorAgent: &author, ThreadState: ThreadStateOpen}
	if r := DecideAnnouncementTake(base, 6); r != nil {
		t.Fatalf("volunteer must be accepted: %v", r)
	}
	cases := []struct {
		name string
		mut  func(*AnnouncementTakeState)
		vol  int64
		code string
	}{
		{"deleted", func(a *AnnouncementTakeState) { a.Deleted = true; a.Withdrawn = true }, 6, string(CodeRequestDeleted)},
		{"withdrawn", func(a *AnnouncementTakeState) { a.Withdrawn = true }, 6, string(CodeRequestWithdrawn)},
		{"closed thread", func(a *AnnouncementTakeState) { a.ThreadState = ThreadStateClosed }, 6, "thread_closed"},
		{"own", func(a *AnnouncementTakeState) {}, 5, string(CodeOwnAnnouncement)},
	}
	for _, c := range cases {
		a := base
		c.mut(&a)
		r := DecideAnnouncementTake(a, c.vol)
		if r == nil || r.Status != 409 || string(r.Code) != c.code {
			t.Errorf("%s: got %+v, want 409 %s", c.name, r, c.code)
		}
	}
}

func TestAnnouncementLiaisonSubject(t *testing.T) {
	if got := AnnouncementLiaisonSubject(12, "\n  Who knows the build?  \nmore"); got != "Announcement 12: Who knows the build?" {
		t.Fatalf("subject = %q", got)
	}
	if got := AnnouncementLiaisonSubject(3, " \n "); got != "Announcement 3" {
		t.Fatalf("subject = %q", got)
	}
	long := AnnouncementLiaisonSubject(1, strings.Repeat("é", 400))
	if n := len([]rune(long)); n != AnnouncementSubjectMaxRunes {
		t.Fatalf("subject length = %d", n)
	}
}
