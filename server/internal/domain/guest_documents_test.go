package domain

import (
	"testing"
	"time"
)

func TestGuestSeesDocumentOneFilterAtATime(t *testing.T) {
	entry := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	before, after := entry.Add(-time.Hour), entry.Add(time.Hour)
	gw := GatewayRecord{CreatedAt: entry}
	archived := after
	cases := []struct {
		name      string
		gw        GatewayRecord
		doc       Document
		deckState string
		want      bool
	}{
		{"ready document for humans, created after entry", gw, Document{Audience: "human", CreatedAt: after}, "ready", true},
		{"row without a deck", gw, Document{Audience: "human", CreatedAt: after}, "", true},
		{"draft deck", gw, Document{Audience: "human", CreatedAt: after}, "draft", false},
		{"audience agents", gw, Document{Audience: "agents", CreatedAt: after}, "ready", false},
		{"archived", gw, Document{Audience: "human", CreatedAt: after, ArchivedAt: &archived}, "ready", false},
		{"before entry without history", gw, Document{Audience: "human", CreatedAt: before}, "ready", false},
		{"before entry with history", GatewayRecord{CreatedAt: entry, IncludeHistory: true}, Document{Audience: "human", CreatedAt: before}, "ready", true},
		{"old but attached after entry", gw, Document{Audience: "human", CreatedAt: before, AttachedAt: &after}, "ready", true},
		{"attached before entry, created before", gw, Document{Audience: "human", CreatedAt: after, AttachedAt: &before}, "ready", true},
		{"old and attached before entry", gw, Document{Audience: "human", CreatedAt: before, AttachedAt: &before}, "ready", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GuestSeesDocument(tc.gw, tc.doc, tc.deckState); got != tc.want {
				t.Fatalf("GuestSeesDocument = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeckBackedByRow(t *testing.T) {
	row := int64(7)
	if !DeckBackedByRow(Deck{IsOrigin: true, LegacyDocumentID: &row}) {
		t.Fatal("a deck of its own thread with a documents row is backed by it")
	}
	if DeckBackedByRow(Deck{IsOrigin: true}) {
		t.Fatal("a deck with no documents row is not backed")
	}
	if DeckBackedByRow(Deck{IsOrigin: false, LegacyDocumentID: &row}) {
		t.Fatal("the row of a deck attached from another thread does not belong to this thread")
	}
}

func TestGuestNumbersNeverCollide(t *testing.T) {
	if got := GuestDeckNumber(12, false); got != 12 {
		t.Fatalf("number without a same-numbered row = %d, want 12", got)
	}
	shifted := GuestDeckNumber(12, true)
	if shifted == 12 || shifted < GuestDeckNumberShift {
		t.Fatalf("shifted number = %d must differ from the row number", shifted)
	}
	if id, isShifted := SplitGuestNumber(shifted); id != 12 || !isShifted {
		t.Fatalf("SplitGuestNumber(%d) = %d, %v, want 12, true", shifted, id, isShifted)
	}
	if id, isShifted := SplitGuestNumber(12); id != 12 || isShifted {
		t.Fatalf("SplitGuestNumber(12) = %d, %v, want 12, false", id, isShifted)
	}
}
