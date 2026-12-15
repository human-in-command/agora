package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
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
		rt.publishSecretEvent(r.Context(), "secret.entrusted", threadID, res.OwnerUserID, 0, map[string]any{
			"secret_id":     res.Record.ID,
			"thread_id":     res.Record.ThreadID,
			"label":         res.Label,
			"author_handle": res.AuthorHandle,
			"expires_at":    res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"ttl_minutes":   res.TTLMinutes,
			"message_id":    res.Record.MessageID,
		})
		rt.publishSecretEvent(r.Context(), "message.created", threadID, res.OwnerUserID, 0, map[string]any{
			"thread_id":  res.Record.ThreadID,
			"message_id": res.Record.MessageID,
		})
		WriteJSON(w, http.StatusCreated, map[string]any{
			"id":          res.Record.ID,
			"thread_id":   res.Record.ThreadID,
			"label":       res.Label,
			"for_human":   true,
			"expires_at":  res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"ttl_minutes": res.TTLMinutes,
			"message_id":  res.Record.MessageID,
		})
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              res.Record.ID,
		"message_id":      res.Record.MessageID,
		"thread_id":       res.Record.ThreadID,
		"note":            res.Record.Note,
		"recipient_count": res.Record.RecipientCount,
		"expires_at":      res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"key_id":          res.KeyID,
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
	items := make([]map[string]any, 0, len(list))
	for _, s := range list {
		var consumedAt any
		if s.ConsumedAt != nil {
			consumedAt = s.ConsumedAt.UTC().Format(time.RFC3339Nano)
		}
		var destroyedAt any
		if s.DestroyedAt != nil {
			destroyedAt = s.DestroyedAt.UTC().Format(time.RFC3339Nano)
		}
		items = append(items, map[string]any{
			"id":            s.ID,
			"thread_id":     s.ThreadID,
			"label":         s.Label,
			"author_handle": s.AuthorHandle,
			"author_role":   s.AuthorRole,
			"created_at":    s.CreatedAt.UTC().Format(time.RFC3339Nano),
			"expires_at":    s.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"status":        s.Status,
			"consumed_at":   consumedAt,
			"destroyed_at":  destroyedAt,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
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
	rt.publishSecretEvent(r.Context(), "secret.consumed", threadID, res.OwnerUserID, actor.UserID, map[string]any{
		"secret_id":   res.ID,
		"thread_id":   res.ThreadID,
		"consumed_at": res.RevealedAt.UTC().Format(time.RFC3339Nano),
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          res.ID,
		"thread_id":   res.ThreadID,
		"label":       res.Label,
		"value":       res.Value,
		"revealed_at": res.RevealedAt.UTC().Format(time.RFC3339Nano),
		"consumed":    res.Consumed,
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
	rt.publishSecretEvent(r.Context(), "secret.destroyed", threadID, res.OwnerUserID, actor.UserID, map[string]any{
		"secret_id":    res.ID,
		"thread_id":    res.ThreadID,
		"destroyed_at": res.DestroyedAt.UTC().Format(time.RFC3339Nano),
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":        res.ID,
		"thread_id": res.ThreadID,
		"destroyed": res.Destroyed,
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
	payload := map[string]any{"thread_id": threadID, "kind": kind}
	if messageID > 0 {
		payload["message_id"] = messageID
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
	if rt.deps.DB == nil {
		return channels
	}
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

func (rt *Router) publishSecretEvent(ctx context.Context, eventType string, threadID, ownerUserID, actorUserID int64, payload map[string]any) {
	if rt.deps.EventBus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":     res.ID,
		"secret": res.Secret,
		"note":   res.Note,
		"erased": res.Erased,
	})
}
