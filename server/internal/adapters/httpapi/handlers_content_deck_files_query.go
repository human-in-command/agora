package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// queryInsertAfter reads the `after` query parameter of a file deposit: the block the new
// one follows, 0 for the top, nil for the end.
func queryInsertAfter(r *http.Request) (*int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("after"))
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid 'after' block ID.", "Provide a non-negative integer.")
	}
	return &v, nil
}

// queryPanel reads the `panel` query parameter of a file deposit: the block that opens the
// panel the file joins, nil for a panel of its own.
func queryPanel(r *http.Request) (*int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("panel"))
	if raw == "" {
		return nil, nil
	}
	id, err := parsePositiveID(raw, "panel")
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// queryBlockChoices reads the `choices` query parameter of a file deposit: the same
// JSON array as in the body of the other block routes.
func queryBlockChoices(r *http.Request, audience string) ([]domain.DeckChoice, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("choices"))
	if raw == "" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidChoices,
			"The 'choices' parameter is not a JSON array.",
			`Pass an array of labels, e.g. ["Keep","Redo*"].`,
			apiv3.FieldProblem{Name: "choices", Problem: "must be a JSON array"},
		)
	}
	return checkedBlockChoices(items, "attachment", audience)
}

// checkedBlockChoices decodes and validates the choices given to a block.
func checkedBlockChoices(raw []json.RawMessage, blockType, audience string) ([]domain.DeckChoice, error) {
	choices, err := decodeDeckChoices(raw)
	if err != nil {
		return nil, err
	}
	choices, ref := domain.ValidateBlockChoices(blockType, choices)
	if ref == nil {
		ref = domain.CheckChoicesAudience(choices, audience)
	}
	if ref != nil {
		return nil, ref
	}
	return choices, nil
}

// deckFileRequest is what the query string of a file deposit asks for: the panel
// choices, the place of the new block, and whether it sits beside the block
// before it.
type deckFileRequest struct {
	choices       []domain.DeckChoice
	storedChoices []byte
	after         *int64
	beside        bool
	panelID       *int64
}

// parseDeckFileRequest reads and checks the placement and choices of a file
// deposit. It runs before the upload, so a refused panel leaves no orphan file.
func parseDeckFileRequest(r *http.Request, deck domain.Deck) (deckFileRequest, error) {
	choices, err := queryBlockChoices(r, deck.Audience)
	if err != nil {
		return deckFileRequest{}, err
	}
	storedChoices, err := domain.EncodeBlockChoices(choices)
	if err != nil {
		return deckFileRequest{}, fmt.Errorf("encode block choices: %w", err)
	}
	afterPtr, err := queryInsertAfter(r)
	if err != nil {
		return deckFileRequest{}, err
	}
	beside := r.URL.Query().Get("beside") == "true"
	panelID, err := queryPanel(r)
	if err != nil {
		return deckFileRequest{}, err
	}
	if panelID != nil {
		ref := domain.CheckPanelContent("attachment", len(choices) > 0, beside, afterPtr != nil)
		if ref == nil {
			ref = domain.CheckPanelOpen(deck.Blocks, *panelID)
		}
		if ref != nil {
			return deckFileRequest{}, ref
		}
		afterPtr = panelID
	}
	if beside {
		if ref := domain.CheckBeside(domain.BlocksBeforeInsertion(deck.Blocks, afterPtr)); ref != nil {
			return deckFileRequest{}, ref
		}
	}
	return deckFileRequest{choices: choices, storedChoices: storedChoices, after: afterPtr, beside: beside, panelID: panelID}, nil
}

// queryDeckFileCaption reads the `caption` query parameter of a file deposit:
// whitespace collapsed, at most 500 characters, nil when empty.
func queryDeckFileCaption(r *http.Request) (*string, error) {
	rawCap := strings.TrimSpace(strings.Join(strings.Fields(r.URL.Query().Get("caption")), " "))
	if rawCap == "" {
		return nil, nil
	}
	if len(rawCap) > 500 {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Caption cannot exceed 500 characters.", "Shorten the caption.")
	}
	return &rawCap, nil
}
