package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// --- Encrypted Secrets ---

// --- Encrypted Secrets ---

func (rt *Router) handleEntrustSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Secret              string  `json:"secret"`
		Value               string  `json:"value"`
		Note                string  `json:"note"`
		Label               string  `json:"label"`
		ForHuman            bool    `json:"for_human"`
		RecipientSessionIDs []int64 `json:"recipient_session_ids"`
		TTLSeconds          int     `json:"ttl_seconds"`
		TTLS                int     `json:"ttl_s"`
		TTLMinutes          int     `json:"ttl_minutes"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretVal := body.Secret
	if body.ForHuman && body.Value != "" {
		secretVal = body.Value
	} else if secretVal == "" && body.Value != "" {
		secretVal = body.Value
	}
	ttlSeconds := body.TTLSeconds
	if body.TTLS != 0 {
		ttlSeconds = body.TTLS
	}
	res, err := rt.deps.Content.EntrustSecret(r.Context(), actor, threadID, app.EntrustSecretInput{
		Secret:              secretVal,
		Note:                body.Note,
		Label:               body.Label,
		ForHuman:            body.ForHuman,
		RecipientSessionIDs: body.RecipientSessionIDs,
		TTLSeconds:          ttlSeconds,
		TTLMinutes:          body.TTLMinutes,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, res.Record.MessageID, domain.MessageKindSystem)
	if body.ForHuman {
		if raw, err := json.Marshal(secretEntrustedEvent{
			SecretID:     res.Record.ID,
			ThreadID:     res.Record.ThreadID,
			Label:        res.Label,
			AuthorHandle: res.AuthorHandle,
			ExpiresAt:    res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			TTLMinutes:   res.TTLMinutes,
			MessageID:    res.Record.MessageID,
		}); err == nil {
			rt.publishSecretEvent(r.Context(), "secret.entrusted", threadID, res.OwnerUserID, 0, raw)
		}
		if raw, err := json.Marshal(secretMessageCreatedEvent{
			ThreadID:  res.Record.ThreadID,
			MessageID: res.Record.MessageID,
		}); err == nil {
			rt.publishSecretEvent(r.Context(), "message.created", threadID, res.OwnerUserID, 0, raw)
		}
		WriteJSON(w, http.StatusCreated, entrustHumanSecretResponse{
			ID:         res.Record.ID,
			ThreadID:   res.Record.ThreadID,
			Label:      res.Label,
			ForHuman:   true,
			ExpiresAt:  res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			TTLMinutes: res.TTLMinutes,
			MessageID:  res.Record.MessageID,
		})
		return
	}
	WriteJSON(w, http.StatusCreated, entrustSecretResponse{
		ID:             res.Record.ID,
		MessageID:      res.Record.MessageID,
		ThreadID:       res.Record.ThreadID,
		Note:           res.Record.Note,
		RecipientCount: res.Record.RecipientCount,
		ExpiresAt:      res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
		KeyID:          res.KeyID,
	})
}

func (rt *Router) handleListHumanSecrets(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Content.ListHumanSecrets(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]humanSecretListItem, 0, len(list))
	for _, s := range list {
		items = append(items, humanSecretListItemFromMeta(s))
	}
	WriteJSON(w, http.StatusOK, humanSecretListResponse{
		Items: items,
	})
}

func (rt *Router) handleRevealHumanSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.RevealHumanSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if raw, err := json.Marshal(secretConsumedEvent{
		SecretID:   res.ID,
		ThreadID:   res.ThreadID,
		ConsumedAt: res.RevealedAt.UTC().Format(time.RFC3339Nano),
	}); err == nil {
		rt.publishSecretEvent(r.Context(), "secret.consumed", threadID, res.OwnerUserID, actor.UserID, raw)
	}
	WriteJSON(w, http.StatusOK, revealHumanSecretResponse{
		ID:         res.ID,
		ThreadID:   res.ThreadID,
		Label:      res.Label,
		Value:      res.Value,
		RevealedAt: res.RevealedAt.UTC().Format(time.RFC3339Nano),
		Consumed:   res.Consumed,
	})
}

func (rt *Router) handleDestroyHumanSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.DestroyHumanSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if raw, err := json.Marshal(secretDestroyedEvent{
		SecretID:    res.ID,
		ThreadID:    res.ThreadID,
		DestroyedAt: res.DestroyedAt.UTC().Format(time.RFC3339Nano),
	}); err == nil {
		rt.publishSecretEvent(r.Context(), "secret.destroyed", threadID, res.OwnerUserID, actor.UserID, raw)
	}
	WriteJSON(w, http.StatusOK, destroyHumanSecretResponse{
		ID:        res.ID,
		ThreadID:  res.ThreadID,
		Destroyed: res.Destroyed,
	})
}

func (rt *Router) publishThreadMessageWakeup(ctx context.Context, threadID, messageID int64, kind string) {
	if threadID <= 0 {
		return
	}
	if kind == "" {
		kind = domain.MessageKindMessage
	}
	if kind != domain.MessageKindSystem {
		rt.wakeHibernatedThread(ctx, threadID)
	}
	if rt.deps.EventBus == nil {
		return
	}
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}
	payload := threadMessageWakeupEvent{
		ThreadID: threadID,
		Kind:     domain.MessageKind(kind),
	}
	if messageID > 0 {
		payload.MessageID = messageID
	}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
		return
	}
	channels := rt.collectThreadWakeupChannels(ctx, threadID)

	for _, ch := range channels {
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "message_created",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

// collectThreadWakeupChannels lists the channels a thread wakeup must reach:
// the thread itself, then its owner, team and every participating machine or
// human user, each exactly once.
func (rt *Router) collectThreadWakeupChannels(ctx context.Context, threadID int64) []string {
	channels := []string{fmt.Sprintf("thread_%d", threadID)}
	var ownerUserID, teamID *int64
	if err := rt.deps.DB.QueryRow(ctx, `SELECT owner_user_id, team_id FROM threads WHERE id = $1`, threadID).Scan(&ownerUserID, &teamID); err != nil {
		return channels
	}
	userSeen := make(map[int64]struct{})
	machSeen := make(map[int64]struct{})
	if ownerUserID != nil && *ownerUserID > 0 {
		userSeen[*ownerUserID] = struct{}{}
		channels = append(channels, fmt.Sprintf("user_%d", *ownerUserID))
	}
	if teamID != nil && *teamID > 0 {
		channels = append(channels, fmt.Sprintf("team_%d", *teamID))
	}
	rt.appendThreadParticipantChannels(ctx, threadID, userSeen, machSeen, &channels)
	return channels
}

// appendThreadParticipantChannels adds the machine and human-user channels of
// the thread's participants, skipping duplicates and zero ids.
func (rt *Router) appendThreadParticipantChannels(ctx context.Context, threadID int64, userSeen, machSeen map[int64]struct{}, channels *[]string) {
	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT COALESCE(a.machine_id, 0), COALESCE(a.user_id, 0)
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		WHERE tp.thread_id = $1
	`, threadID)
	if qErr != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var mid, uid int64
		if rows.Scan(&mid, &uid) != nil {
			continue
		}
		if mid > 0 {
			if _, ok := machSeen[mid]; !ok {
				machSeen[mid] = struct{}{}
				*channels = append(*channels, fmt.Sprintf("machine_%d", mid))
			}
		}
		if uid > 0 {
			if _, ok := userSeen[uid]; !ok {
				userSeen[uid] = struct{}{}
				*channels = append(*channels, fmt.Sprintf("user_%d", uid))
			}
		}
	}
}

func (rt *Router) publishSecretEvent(ctx context.Context, eventType string, threadID, ownerUserID, actorUserID int64, raw json.RawMessage) {
	if rt.deps.EventBus == nil || len(raw) == 0 {
		return
	}
	ev := ports.Event{
		Type:    eventType,
		Payload: raw,
	}
	if threadID > 0 {
		_ = rt.deps.EventBus.Publish(ctx, fmt.Sprintf("thread_%d", threadID), ev)
	}
	if ownerUserID > 0 {
		_ = rt.deps.EventBus.Publish(ctx, UIUserEventChannel(ownerUserID), ev)
	}
	if actorUserID > 0 && actorUserID != ownerUserID {
		_ = rt.deps.EventBus.Publish(ctx, UIUserEventChannel(actorUserID), ev)
	}
}

func (rt *Router) handleClaimSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ClaimSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, claimSecretResponse{
		ID:     res.ID,
		Secret: res.Secret,
		Note:   res.Note,
		Erased: res.Erased,
	})
}
