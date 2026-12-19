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
		t.Fatal("a deck made in the thread with a documents row is backed by it")
	}
	if !DeckBackedByRow(Deck{IsOrigin: false, LegacyDocumentID: &row}) {
		t.Fatal("a deck attached from another thread is backed by the row it has there, archived or not")
	}
	if DeckBackedByRow(Deck{IsOrigin: true}) || DeckBackedByRow(Deck{}) {
		t.Fatal("a deck with no documents row is not backed")
	}
}

func TestGuestNumbersNeverCollide(t *testing.T) {
	made := Deck{ID: 12, IsOrigin: true}
	attached := Deck{ID: 12}
	if got := GuestDeckNumber(attached); got != 12 {
		t.Fatalf("number of an attached deck = %d, want its own, 12", got)
	}
	shifted := GuestDeckNumber(made)
	if shifted != 12+GuestDeckNumberShift {
		t.Fatalf("number of a deck made in the thread = %d, want 12 shifted", shifted)
	}
	if id, fromThread := SplitGuestNumber(shifted); id != 12 || !fromThread {
		t.Fatalf("SplitGuestNumber(%d) = %d, %v, want 12, true", shifted, id, fromThread)
	}
	if id, fromThread := SplitGuestNumber(12); id != 12 || fromThread {
		t.Fatalf("SplitGuestNumber(12) = %d, %v, want 12, false", id, fromThread)
	}
}
