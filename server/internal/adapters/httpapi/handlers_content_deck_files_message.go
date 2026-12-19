package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"odea/server/internal/domain"
)

// deckFileGroupingWindow is how long after the last file a new file still joins
// the same thread message.
const deckFileGroupingWindow = 5 * time.Minute

func formatDeckFileAdditionContent(whoName string, count int, deckTitle string) string {
	if count == 1 {
		return fmt.Sprintf("%s added 1 file to %q", whoName, deckTitle)
	}
	return fmt.Sprintf("%s added %d files to %q", whoName, count, deckTitle)
}

// deckFileEvent is the event data of a thread message that reports files added
// to a deck. Fields follow the sorted JSON names, the order the former map
// encoder used.
type deckFileEvent struct {
	Blocs    []int64 `json:"blocs"`
	Dernier  string  `json:"dernier"`
	Document int64   `json:"document"`
	Fichiers int     `json:"fichiers"`
	Fil      int64   `json:"fil"`
	Par      string  `json:"par"`
	Qui      string  `json:"qui"`
	Titre    string  `json:"titre"`
	Travail  bool    `json:"travail"`
}

// deckFileGroupInput is what a file addition says about itself when it is
// folded into the previous message.
type deckFileGroupInput struct {
	by       string
	whoName  string
	title    string
	deckID   int64
	threadID int64
	blockID  int64
}

// groupDeckFileEvent folds one more file into the event data of the previous
// file message, when that message holds a file count, was last touched within
// the grouping window and not in the future. It keeps every key it does not
// own. It reports false when the new file must open a message of its own.
func groupDeckFileEvent(rawEventData []byte, createdAt, now time.Time, in deckFileGroupInput) ([]byte, int, bool, error) {
	var prevData map[string]json.RawMessage
	if len(rawEventData) == 0 || json.Unmarshal(rawEventData, &prevData) != nil || prevData == nil {
		return nil, 0, false, nil
	}
	prevCount := 0
	if rawCount, ok := prevData["fichiers"]; ok {
		var f float64
		if json.Unmarshal(rawCount, &f) == nil && f >= 1 {
			prevCount = int(f)
		}
	}
	gap := now.Sub(lastDeckFileAt(prevData, createdAt))
	if prevCount < 1 || gap < 0 || gap > deckFileGroupingWindow {
		return nil, 0, false, nil
	}
	newCount := prevCount + 1
	var blocs []int64
	if rawBlocksField, ok := prevData["blocs"]; ok {
		var rawBlocs []json.RawMessage
		if json.Unmarshal(rawBlocksField, &rawBlocs) == nil {
			for _, b := range rawBlocs {
				var bf float64
				if json.Unmarshal(b, &bf) == nil && bf > 0 {
					blocs = append(blocs, int64(bf))
				}
			}
		}
	}
	blocs = append(blocs, in.blockID)
	ev := deckFileEvent{
		Blocs:    blocs,
		Dernier:  now.Format(time.RFC3339Nano),
		Document: in.deckID,
		Fichiers: newCount,
		Fil:      in.threadID,
		Par:      in.by,
		Qui:      in.whoName,
		Titre:    in.title,
		Travail:  true,
	}
	evRaw, err := json.Marshal(ev)
	if err != nil {
		return nil, 0, false, fmt.Errorf("marshal grouped deck event fields: %w", err)
	}
	var evFields map[string]json.RawMessage
	if err := json.Unmarshal(evRaw, &evFields); err != nil {
		return nil, 0, false, fmt.Errorf("unmarshal grouped deck event fields: %w", err)
	}
	for k, v := range evFields {
		prevData[k] = v
	}
	updatedRaw, err := json.Marshal(prevData)
	if err != nil {
		return nil, 0, false, fmt.Errorf("marshal grouped deck event_data: %w", err)
	}
	return updatedRaw, newCount, true, nil
}

// lastDeckFileAt is when the previous file message was last touched: its
// "dernier" stamp when it holds a readable one, else the message creation time.
func lastDeckFileAt(prevData map[string]json.RawMessage, createdAt time.Time) time.Time {
	raw, ok := prevData["dernier"]
	if !ok {
		return createdAt.UTC()
	}
	var rawLast string
	if json.Unmarshal(raw, &rawLast) != nil || rawLast == "" {
		return createdAt.UTC()
	}
	if parsed, err := time.Parse(time.RFC3339Nano, rawLast); err == nil {
		return parsed.UTC()
	}
	if parsed, err := time.Parse(time.RFC3339, rawLast); err == nil {
		return parsed.UTC()
	}
	return createdAt.UTC()
}

// lastDeckFileMessage finds the latest file message of this deck by this agent in
// the thread, and locks it. It reports false when there is none.
func lastDeckFileMessage(ctx context.Context, tx pgx.Tx, threadID, causedByAgent, deckID int64) (id int64, rawEventData []byte, createdAt time.Time, found bool, err error) {
	err = tx.QueryRow(ctx, `
		SELECT id, event_data, created_at
		FROM messages
		WHERE thread_id = $1
		  AND kind = 'system'
		  AND event = 'document'
		  AND deleted_at IS NULL
		  AND caused_by_agent = $2
		  AND event_data ? 'fichiers'
		  AND event_data->>'document' = $3
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE
	`, threadID, causedByAgent, strconv.FormatInt(deckID, 10)).Scan(&id, &rawEventData, &createdAt)
	if err == nil {
		return id, rawEventData, createdAt, id > 0, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, time.Time{}, false, nil
	}
	return 0, nil, time.Time{}, false, fmt.Errorf("query last deck file system message: %w", err)
}

// hasInterveningMessage reports whether someone wrote in the thread after the
// given message: a file then opens a message of its own.
func hasInterveningMessage(ctx context.Context, tx pgx.Tx, threadID, afterID int64) (bool, error) {
	var hasIntervening bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM messages
			WHERE thread_id = $1
			  AND id > $2
			  AND kind <> 'system'
			  AND deleted_at IS NULL
		)
	`, threadID, afterID).Scan(&hasIntervening); err != nil {
		return false, fmt.Errorf("check intervening messages for deck file grouping: %w", err)
	}
	return hasIntervening, nil
}

// upsertDeckFileAdditionMessage reports a file added to a deck in the thread:
// it folds the file into the agent's previous file message when nothing else was
// written since and the grouping window is open, else posts a new message. It
// returns the message and whether the file was grouped.
func (rt *Router) upsertDeckFileAdditionMessage(
	ctx context.Context,
	tx pgx.Tx,
	th domain.ThreadSummary,
	deckID int64,
	deckTitle string,
	blockID int64,
	causedByAgent int64,
	by string,
	whoName string,
	now time.Time,
) (int64, bool, error) {
	candidateID, rawEventData, createdAt, found, err := lastDeckFileMessage(ctx, tx, th.ID, causedByAgent, deckID)
	if err != nil {
		return 0, false, err
	}
	if found {
		hasIntervening, err := hasInterveningMessage(ctx, tx, th.ID, candidateID)
		if err != nil {
			return 0, false, err
		}
		if !hasIntervening {
			updatedRaw, newCount, ok, err := groupDeckFileEvent(rawEventData, createdAt, now, deckFileGroupInput{
				by: by, whoName: whoName, title: deckTitle, deckID: deckID, threadID: th.ID, blockID: blockID,
			})
			if err != nil {
				return 0, false, err
			}
			if ok {
				content := formatDeckFileAdditionContent(whoName, newCount, deckTitle)
				if _, err := tx.Exec(ctx, `
					UPDATE messages
					SET content = $1, event_data = $2::jsonb
					WHERE id = $3
				`, content, updatedRaw, candidateID); err != nil {
					return 0, false, fmt.Errorf("update grouped deck system message: %w", err)
				}
				return candidateID, true, nil
			}
		}
	}

	eventData := deckFileEvent{
		Blocs:    []int64{blockID},
		Dernier:  now.Format(time.RFC3339Nano),
		Document: deckID,
		Fichiers: 1,
		Fil:      th.ID,
		Par:      by,
		Qui:      whoName,
		Titre:    deckTitle,
		Travail:  true,
	}
	content := formatDeckFileAdditionContent(whoName, 1, deckTitle)
	msgID, err := rt.insertDeckSystemMessage(ctx, tx, th, causedByAgent, content, eventData, now)
	if err != nil {
		return 0, false, err
	}
	return msgID, false, nil
}
