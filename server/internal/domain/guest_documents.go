package domain

// What a guest of a gateway sees of the documents of its thread, and under which
// number. A document is either a row of the documents table or a deck with no
// such row; the two kinds are numbered by two separate sequences, so a number
// alone could name one of each in the same thread.

// GuestDeckNumberShift is added to the number of a deck made in the guest's own
// thread and without a documents row, so that it can never be taken for a row.
// A deck attached into the thread from another one, and a row, keep their number.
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

// DeckBackedByRow reports whether a deck is represented by a row of the
// documents table, made in its own thread: the guest then reads it through that
// row only. When the row is archived the deck is gone with it, whether the deck
// was made in the guest's thread or attached into it.
func DeckBackedByRow(deck Deck) bool {
	return deck.LegacyDocumentID != nil
}

// GuestDeckNumber is the number a guest reads for a deck with no documents row:
// the deck's own number when it was attached into the thread, that number
// shifted when it was made in the thread. The number never depends on the other
// documents of the thread, so it never changes.
func GuestDeckNumber(deck Deck) int64 {
	if deck.IsOrigin {
		return deck.ID + GuestDeckNumberShift
	}
	return deck.ID
}

// SplitGuestNumber gives the number a guest asked for as the underlying number
// and whether it names a deck made in the thread (a shifted number).
func SplitGuestNumber(number int64) (int64, bool) {
	if number >= GuestDeckNumberShift {
		return number - GuestDeckNumberShift, true
	}
	return number, false
}
