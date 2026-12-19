package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const guestTestThread = 10

var (
	guestTestEntry  = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	guestTestBefore = guestTestEntry.Add(-time.Hour)
	guestTestAfter  = guestTestEntry.Add(time.Hour)
)

// guestDocsRepo serves the documents and decks of one thread, the way the
// repository does: a deck is reachable from a thread it is linked to.
type guestDocsRepo struct {
	ports.ContentRepository
	rows  map[int64]domain.Document
	decks map[int64]domain.Deck
}

func (r *guestDocsRepo) GetDocument(_ context.Context, threadID, docID int64) (domain.Document, error) {
	if doc, ok := r.rows[docID]; ok && doc.ThreadID == threadID {
		return doc, nil
	}
	return domain.Document{}, domain.ErrNotFound
}

func (r *guestDocsRepo) GetDeck(_ context.Context, threadID, deckID int64, _ bool) (domain.Deck, error) {
	dk, ok := r.decks[deckID]
	if !ok || !deckLinkedTo(dk, threadID) {
		return domain.Deck{}, domain.ErrNotFound
	}
	return dk, nil
}

func deckLinkedTo(dk domain.Deck, threadID int64) bool {
	if dk.OriginThreadID == threadID {
		return true
	}
	for _, l := range dk.AttachedThreads {
		if l.ThreadID == threadID {
			return true
		}
	}
	return false
}

func guestTestGateway() domain.GatewayRecord {
	return domain.GatewayRecord{ID: 1, ThreadID: guestTestThread, AgentID: 50, Name: "Visitor", CreatedAt: guestTestEntry, Permissions: domain.GatewayPermissionReadWrite}
}

// guestTestDeck is a deck made in the guest's thread, ready, for humans, after the entry.
func guestTestDeck(id int64, text string) domain.Deck {
	body := text
	return domain.Deck{
		ID: id, ThreadID: guestTestThread, OriginThreadID: guestTestThread, IsOrigin: true,
		Title: "Deck " + text, State: "ready", Round: 1, Audience: "human", CreatedAt: guestTestAfter,
		Owner:  domain.ActorIdentity{AgentID: 7, Name: "secret-folder", Machine: "m1", AgentType: "claude", SessionRole: "reviewer"},
		Blocks: []domain.Block{{ID: id * 10, DeckID: id, Type: "text", Content: &body, Version: 1}},
	}
}

func guestTestService(repo *guestDocsRepo) *ContentService { return &ContentService{repo: repo} }

// guestTestList is what the guest's list shows, as numbers.
func guestTestList(t *testing.T, s *ContentService, gw domain.GatewayRecord, repo *guestDocsRepo) map[int64]domain.Document {
	t.Helper()
	var rows []domain.Document
	for _, doc := range repo.rows {
		if doc.ArchivedAt == nil {
			rows = append(rows, doc)
		}
	}
	var decks []domain.Deck
	for _, dk := range repo.decks {
		decks = append(decks, dk)
	}
	listed, err := s.guestVisibleDocuments(context.Background(), gw, rows, decks)
	if err != nil {
		t.Fatalf("guestVisibleDocuments: %v", err)
	}
	out := make(map[int64]domain.Document, len(listed))
	for _, doc := range listed {
		if _, dup := out[doc.ID]; dup {
			t.Fatalf("number %d listed twice", doc.ID)
		}
		out[doc.ID] = doc
	}
	return out
}

func guestTestRead(s *ContentService, gw domain.GatewayRecord, number int64) (domain.Document, error) {
	return s.guestDocumentByNumber(context.Background(), gw, number)
}

// TestGuestDocumentsCreatedInTheThread: a ready deck for humans made in the
// guest's thread after the entry is listed and readable, and the filters still
// apply one by one, for the list and for the read by number.
func TestGuestDocumentsCreatedInTheThread(t *testing.T) {
	archived := guestTestAfter
	row := int64(900)
	mk := func(id int64, edit func(*domain.Deck)) domain.Deck {
		dk := guestTestDeck(id, "text")
		if edit != nil {
			edit(&dk)
		}
		return dk
	}
	cases := []struct {
		name    string
		history bool
		deck    domain.Deck
		visible bool
	}{
		{"ready, for humans, after the entry", false, mk(21, nil), true},
		{"draft", false, mk(22, func(d *domain.Deck) { d.State = "draft" }), false},
		{"withdrawn back to draft, later round", false, mk(23, func(d *domain.Deck) { d.State = "draft"; d.Round = 3 }), false},
		{"for agents", false, mk(24, func(d *domain.Deck) { d.Audience = "agents" }), false},
		{"archived", false, mk(25, func(d *domain.Deck) { d.ArchivedAt = &archived }), false},
		{"before the entry, history not shared", false, mk(26, func(d *domain.Deck) { d.CreatedAt = guestTestBefore }), false},
		{"before the entry, history shared", true, mk(27, func(d *domain.Deck) { d.CreatedAt = guestTestBefore }), true},
		{"backed by a documents row of the thread", false, mk(28, func(d *domain.Deck) { d.LegacyDocumentID = &row }), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := guestTestGateway()
			gw.IncludeHistory = tc.history
			repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{tc.deck.ID: tc.deck}}
			s := guestTestService(repo)

			_, listed := guestTestList(t, s, gw, repo)[tc.deck.ID]
			if listed != tc.visible {
				t.Fatalf("listed = %v, want %v", listed, tc.visible)
			}
			doc, err := guestTestRead(s, gw, tc.deck.ID)
			if tc.visible {
				if err != nil || doc.ID != tc.deck.ID || !strings.Contains(doc.Content, "text") {
					t.Fatalf("read = %+v, %v, want the deck", doc, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("read of a hidden document succeeded: %+v", doc)
			}
			var ref *domain.Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("hidden document must be refused as not found, got %v", err)
			}
		})
	}
}

func TestGuestNeverSeesInternalRemarksNorAgentNames(t *testing.T) {
	gw := guestTestGateway()
	dk := guestTestDeck(21, "public text")
	dk.Blocks[0].Remarks = []domain.BlockRemark{{Body: "INTERNAL-BLOCK-REMARK"}}
	dk.GlobalRemarks = []domain.BlockRemark{{Body: "INTERNAL-GLOBAL-REMARK"}}
	dk.OriginThreadSubject = "OTHER-THREAD-SUBJECT"
	dk.Owner.Name = "secret-folder"
	repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{21: dk}}
	s := guestTestService(repo)

	doc, err := guestTestRead(s, gw, 21)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Author.Name != "reviewer" {
		t.Fatalf("author = %q, want the role of the session", doc.Author.Name)
	}
	// the wire carries the id, title, content, version, author name and date only
	leaked := strings.Join([]string{doc.Content, doc.Title, doc.Author.Name}, "|")
	for _, secret := range []string{"INTERNAL-BLOCK-REMARK", "INTERNAL-GLOBAL-REMARK", "OTHER-THREAD-SUBJECT", "secret-folder"} {
		if strings.Contains(leaked, secret) {
			t.Fatalf("guest document leaks %q: %+v", secret, doc)
		}
	}
	if listed := guestTestList(t, s, gw, repo)[21]; listed.Author.Name != "reviewer" {
		t.Fatalf("listed author = %q, want the role of the session", listed.Author.Name)
	}
}

// TestGuestDeckOfAnotherThread: a deck that is not linked to the guest's thread
// is not found, whatever its number; one attached into it is read as before.
func TestGuestDeckOfAnotherThread(t *testing.T) {
	gw := guestTestGateway()
	foreign := guestTestDeck(31, "foreign")
	foreign.ThreadID, foreign.OriginThreadID = 99, 99
	attached := guestTestDeck(32, "attached")
	attached.ThreadID, attached.OriginThreadID, attached.IsOrigin = 99, 99, false
	attached.AttachedThreads = []domain.DeckThreadLink{
		{DeckID: 32, ThreadID: 99, IsOrigin: true, AttachedAt: guestTestBefore},
		{DeckID: 32, ThreadID: guestTestThread, AttachedAt: guestTestAfter},
	}
	repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{31: foreign, 32: attached}}
	s := guestTestService(repo)

	if _, err := guestTestRead(s, gw, 31); err == nil {
		t.Fatal("a deck of another thread must not be readable")
	}
	if doc, err := guestTestRead(s, gw, 32); err != nil || doc.ThreadID != guestTestThread || !strings.Contains(doc.Content, "attached") {
		t.Fatalf("attached deck read = %+v, %v", doc, err)
	}
}

// TestGuestNumbersOfTwoSequences: a row of the documents table and a deck with the
// same number in one thread are two documents; each number opens exactly what the
// list shows under it, and no other number opens the deck.
func TestGuestNumbersOfTwoSequences(t *testing.T) {
	gw := guestTestGateway()
	row := domain.Document{ID: 21, ThreadID: guestTestThread, Title: "Row 21", Content: "row content", Audience: "human", CreatedAt: guestTestAfter, Version: 1}
	repo := &guestDocsRepo{
		rows:  map[int64]domain.Document{21: row},
		decks: map[int64]domain.Deck{21: guestTestDeck(21, "deck content"), 22: guestTestDeck(22, "deck 22")},
	}
	s := guestTestService(repo)

	listed := guestTestList(t, s, gw, repo)
	shifted := domain.GuestDeckNumber(21, true)
	if len(listed) != 3 || listed[21].Title != "Row 21" || !strings.Contains(listed[shifted].Title, "deck content") || !strings.Contains(listed[22].Title, "deck 22") {
		t.Fatalf("list = %+v, want row 21, deck 21 under %d and deck 22", listed, shifted)
	}
	for number, doc := range listed {
		got, err := guestTestRead(s, gw, number)
		if err != nil || got.ID != number || got.Title != doc.Title {
			t.Fatalf("number %d opens %+v, %v, want what the list shows: %q", number, got, err, doc.Title)
		}
	}
	if _, err := guestTestRead(s, gw, domain.GuestDeckNumber(22, true)); err == nil {
		t.Fatal("a shifted number must not open a deck whose number no visible row shares")
	}
	if _, err := guestTestRead(s, gw, domain.GuestDeckNumber(404, true)); err == nil {
		t.Fatal("a shifted number of nothing must not open anything")
	}
}

// TestGuestHiddenRowDoesNotShadowADeck: a row that the guest must not see does
// not hide the deck of the same number, and does not make it change number.
func TestGuestHiddenRowDoesNotShadowADeck(t *testing.T) {
	gw := guestTestGateway()
	hidden := domain.Document{ID: 21, ThreadID: guestTestThread, Title: "Row for agents", Audience: "agents", CreatedAt: guestTestAfter}
	repo := &guestDocsRepo{
		rows:  map[int64]domain.Document{21: hidden},
		decks: map[int64]domain.Deck{21: guestTestDeck(21, "deck content")},
	}
	s := guestTestService(repo)

	listed := guestTestList(t, s, gw, repo)
	if len(listed) != 1 || !strings.Contains(listed[21].Title, "deck content") {
		t.Fatalf("list = %+v, want only the deck, under its own number", listed)
	}
	got, err := guestTestRead(s, gw, 21)
	if err != nil || strings.Contains(got.Title, "agents") || !strings.Contains(got.Content, "deck content") {
		t.Fatalf("read 21 = %+v, %v, want the deck, never the hidden row", got, err)
	}
	if _, err := guestTestRead(s, gw, domain.GuestDeckNumber(21, true)); err == nil {
		t.Fatal("the shifted number exists only while a visible row shares the number")
	}
}

// TestGuestDraftRowOfADeckStaysHidden: a documents row whose deck went back to draft
// is hidden, and its deck does not appear on its own.
func TestGuestDraftRowOfADeckStaysHidden(t *testing.T) {
	gw := guestTestGateway()
	deckID, rowID := int64(40), int64(41)
	dk := guestTestDeck(deckID, "withdrawn")
	dk.State = "draft"
	dk.LegacyDocumentID = &rowID
	row := domain.Document{ID: rowID, ThreadID: guestTestThread, DeckID: &deckID, Title: "Withdrawn", Audience: "human", CreatedAt: guestTestAfter}
	repo := &guestDocsRepo{rows: map[int64]domain.Document{rowID: row}, decks: map[int64]domain.Deck{deckID: dk}}
	s := guestTestService(repo)

	if listed := guestTestList(t, s, gw, repo); len(listed) != 0 {
		t.Fatalf("list = %+v, want nothing", listed)
	}
	for _, n := range []int64{rowID, deckID} {
		if _, err := guestTestRead(s, gw, n); err == nil {
			t.Fatalf("number %d opened a document withdrawn to draft", n)
		}
	}
}
