package domain

// What a guest of a gateway sees of the documents of its thread, and under which
// number. A document is either a row of the documents table or a deck with no
// such row; the two kinds are numbered by two separate sequences, so a number
// alone could name one of each in the same thread.

// GuestDeckNumberShift is added to the number of a deck-only document when a
// visible document row carries the same number in that thread. Every other
// document keeps its own number.
const GuestDeckNumberShift int64 = 1 << 32

// GuestSeesDocument reports whether a document is shown to the guest of gw.
// deckState is the state of the document's deck, "" when it has none. Never shown:
// an archived document, one made for agents, a deck that is a draft (including
// one withdrawn back to draft, whatever its round), and, when the guest was not
// given the history, a document that came into the thread before the guest did.
func GuestSeesDocument(gw GatewayRecord, doc Document, deckState string) bool {
	if doc.ArchivedAt != nil {
		return false
	}
	if doc.Audience == "agents" {
		return false
	}
	if deckState == "draft" {
		return false
	}
	effectiveAt := doc.CreatedAt
	if doc.AttachedAt != nil && doc.AttachedAt.After(effectiveAt) {
		effectiveAt = *doc.AttachedAt
	}
	if !gw.IncludeHistory && effectiveAt.Before(gw.CreatedAt) {
		return false
	}
	return true
}

// DeckBackedByRow reports whether a deck of its own thread is represented by a
// row of the documents table: the guest then reads it through that row, never as
// a deck of its own.
func DeckBackedByRow(deck Deck) bool {
	return deck.IsOrigin && deck.LegacyDocumentID != nil
}

// GuestDeckNumber is the number a guest reads for a deck-only document:
// the deck's own number, shifted when a visible document row has the same one.
func GuestDeckNumber(deckID int64, rowSameNumber bool) int64 {
	if rowSameNumber {
		return deckID + GuestDeckNumberShift
	}
	return deckID
}

// SplitGuestNumber gives the number a guest asked for as the underlying number
// and whether it is a shifted deck number.
func SplitGuestNumber(number int64) (int64, bool) {
	if number >= GuestDeckNumberShift {
		return number - GuestDeckNumberShift, true
	}
	return number, false
}
