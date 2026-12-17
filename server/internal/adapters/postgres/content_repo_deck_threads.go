package postgres

// ContentRepo deck-thread attachment: deck id resolution, audience and access
// policies, attach/detach, bulk visibility and per-link reads.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

// SetDeckPinnedForThread writes the pin markers on the deck and on its link to one
// thread. Both writes belong to the same transaction: callers wrap the call.
func (r *ContentRepo) SetDeckPinnedForThread(ctx context.Context, deckID, threadID int64, pinnedAt *time.Time, pinnedBy *string) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4
	`, pinnedAt, pinnedBy, deckID, threadID); err != nil {
		return fmt.Errorf("pin deck %d in thread %d: %w", deckID, threadID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3 AND thread_id = $4
	`, pinnedAt, pinnedBy, deckID, threadID); err != nil {
		return fmt.Errorf("pin deck %d: %w", deckID, err)
	}
	return nil
}

func (r *ContentRepo) ResolveDeckID(ctx context.Context, rawID int64) (int64, error) {
	if rawID <= 0 {
		return 0, domain.ErrNotFound
	}
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `SELECT id FROM decks WHERE id = $1`, rawID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("resolve deck %d: %w", rawID, err)
	}
	return r.ResolveLegacyDocumentDeckID(ctx, rawID)
}

func (r *ContentRepo) ResolveLegacyDocumentDeckID(ctx context.Context, legacyDocID int64) (int64, error) {
	if legacyDocID <= 0 {
		return 0, domain.ErrNotFound
	}
	q := QuerierFromContext(ctx, r.pool)
	var deckID *int64
	err := q.QueryRow(ctx, `SELECT deck_id FROM documents WHERE id = $1`, legacyDocID).Scan(&deckID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("resolve legacy document %d: %w", legacyDocID, err)
	}
	if deckID == nil || *deckID <= 0 {
		return 0, domain.ErrNotFound
	}
	return *deckID, nil
}

func (r *ContentRepo) GetThreadDeckPolicy(ctx context.Context, threadID int64, now time.Time) (domain.ThreadDeckPolicy, error) {
	q := QuerierFromContext(ctx, r.pool)
	var p domain.ThreadDeckPolicy
	err := q.QueryRow(ctx, `
		SELECT
			t.id, t.state, t.scope, COALESCE(t.access, 'free'), COALESCE(t.team_visibility, 'team'),
			t.owner_user_id, t.team_id, t.created_by,
			EXISTS (
				SELECT 1 FROM gateways g
				WHERE g.thread_id = t.id
				  AND g.revoked_at IS NULL
				  AND g.expires_at > $2
			) AS has_active_gateway,
			EXISTS (
				SELECT 1 FROM thread_participants tp
				JOIN agents pa ON pa.id = tp.agent_id
				WHERE tp.thread_id = t.id
				  AND pa.agent_type IN ('human', 'humain')
			) AS has_human_participant
		FROM threads t
		WHERE t.id = $1
	`, threadID, now).Scan(
		&p.ID, &p.State, &p.Scope, &p.Access, &p.TeamVisibility,
		&p.OwnerUserID, &p.TeamID, &p.CreatedBy, &p.HasActiveGateway, &p.HasHumanParticipant,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadDeckPolicy{}, domain.ErrNotFound
		}
		return domain.ThreadDeckPolicy{}, fmt.Errorf("get thread deck policy %d: %w", threadID, err)
	}
	return p, nil
}

func (r *ContentRepo) GetDeckPolicyInfo(ctx context.Context, deckID int64, now time.Time) (ports.DeckPolicyInfo, error) {
	q := QuerierFromContext(ctx, r.pool)
	var info ports.DeckPolicyInfo
	err := q.QueryRow(ctx, `
		SELECT
			dk.id, dk.title, COALESCE(NULLIF(dk.audience, ''), 'human'), dk.archived_at, dk.owner_agent,
			t.id, t.state, t.scope, COALESCE(t.access, 'free'), COALESCE(t.team_visibility, 'team'),
			t.owner_user_id, t.team_id, t.created_by,
			EXISTS (
				SELECT 1 FROM gateways g
				WHERE g.thread_id = t.id
				  AND g.revoked_at IS NULL
				  AND g.expires_at > $2
			) AS has_active_gateway
		FROM decks dk
		JOIN threads t ON t.id = dk.thread_id
		WHERE dk.id = $1
	`, deckID, now).Scan(
		&info.DeckID, &info.Title, &info.Audience, &info.ArchivedAt, &info.OwnerAgent,
		&info.OriginThread.ID, &info.OriginThread.State, &info.OriginThread.Scope,
		&info.OriginThread.Access, &info.OriginThread.TeamVisibility,
		&info.OriginThread.OwnerUserID, &info.OriginThread.TeamID,
		&info.OriginThread.CreatedBy, &info.OriginThread.HasActiveGateway,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.DeckPolicyInfo{}, domain.ErrNotFound
		}
		return ports.DeckPolicyInfo{}, fmt.Errorf("get deck policy info %d: %w", deckID, err)
	}

	rows, err := q.Query(ctx, `SELECT thread_id FROM deck_threads WHERE deck_id = $1 ORDER BY is_origin DESC, attached_at ASC`, deckID)
	if err != nil {
		return ports.DeckPolicyInfo{}, fmt.Errorf("list deck %d attached thread ids: %w", deckID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return ports.DeckPolicyInfo{}, fmt.Errorf("scan attached thread id: %w", err)
		}
		info.AttachedThreadIDs = append(info.AttachedThreadIDs, tid)
	}
	if err := rows.Err(); err != nil {
		return ports.DeckPolicyInfo{}, err
	}
	return info, nil
}

func (r *ContentRepo) AttachDeckToThread(ctx context.Context, link domain.DeckThreadLink) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	mode := link.AccessMode
	if mode == "" {
		mode = domain.DeckAccessModeEdit
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO deck_threads (
			deck_id, thread_id, is_origin, access_mode, attached_at, attached_by_agent, attached_by_session
		) VALUES ($1, $2, FALSE, $3, $4, $5, $6)
		ON CONFLICT (deck_id, thread_id) DO NOTHING
	`, link.DeckID, link.ThreadID, mode, link.AttachedAt, link.AttachedByAgent, link.AttachedBySession)
	if err != nil {
		return false, fmt.Errorf("attach deck %d to thread %d: %w", link.DeckID, link.ThreadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) UpdateDeckAudience(ctx context.Context, deckID int64, audience string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE decks
		SET audience = $2
		WHERE id = $1 AND audience <> $2
	`, deckID, audience)
	if err != nil {
		return false, fmt.Errorf("update deck %d audience to %q: %w", deckID, audience, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) UpdateDeckThreadAccessMode(ctx context.Context, deckID, threadID int64, accessMode string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE deck_threads
		SET access_mode = $3
		WHERE deck_id = $1 AND thread_id = $2 AND NOT is_origin AND access_mode <> $3
	`, deckID, threadID, accessMode)
	if err != nil {
		return false, fmt.Errorf("update deck %d thread %d access_mode: %w", deckID, threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) ListVisibleDeckThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	out := make(map[int64][]domain.DeckThreadLink, len(deckIDs))
	if userID <= 0 || len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = ANY($2::bigint[])
		  AND (
			(t.scope = 'personal' AND t.owner_user_id = $1)
			OR (
				t.scope = 'team'
				AND t.team_id IS NOT NULL
				AND (
					(COALESCE(t.team_visibility, 'team') = 'team' AND EXISTS (
						SELECT 1 FROM team_members tm
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'
					))
					OR EXISTS (
						SELECT 1 FROM thread_participants tp
						JOIN agents pa ON pa.id = tp.agent_id
						JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $1
						WHERE tp.thread_id = t.id
						  AND pa.agent_type IN ('human', 'humain')
						  AND pa.user_id = $1
					)
					OR EXISTS (
						SELECT 1 FROM thread_participants tp
						JOIN agents pa ON pa.id = tp.agent_id
						JOIN machines pm ON pm.id = pa.machine_id
						JOIN availabilities av ON av.agent_id = pa.id
						                       AND av.team_id = t.team_id
						                       AND av.liaison_session_id = tp.session_id
						                       AND av.revoked_at IS NULL
						                       AND (av.expires_at IS NULL OR av.expires_at > now())
						JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = pm.owner_user_id
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE tp.thread_id = t.id
						  AND pa.agent_type NOT IN ('human', 'humain')
						  AND pm.owner_user_id = $1
						  AND tp.session_id IS NOT NULL
						  AND COALESCE(mb.role, 'member') <> 'guest'
					)
				)
			)
		  )
		ORDER BY dt.deck_id ASC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("list visible deck threads bulk: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			l        domain.DeckThreadLink
			pinnedBy *string
		)
		if err := rows.Scan(
			&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
			&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
			&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
		); err != nil {
			return nil, fmt.Errorf("scan visible deck thread link: %w", err)
		}
		if pinnedBy != nil {
			l.PinnedBy = *pinnedBy
		}
		out[l.DeckID] = append(out[l.DeckID], l)
	}
	return out, rows.Err()
}

func (r *ContentRepo) DetachDeckFromThread(ctx context.Context, deckID, threadID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		DELETE FROM deck_threads
		WHERE deck_id = $1 AND thread_id = $2 AND NOT is_origin
	`, deckID, threadID)
	if err != nil {
		return false, fmt.Errorf("detach deck %d from thread %d: %w", deckID, threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) ListDeckThreads(ctx context.Context, deckID int64) ([]domain.DeckThreadLink, error) {
	byDeck, err := r.listDeckThreadsBulk(ctx, []int64{deckID})
	if err != nil {
		return nil, err
	}
	return byDeck[deckID], nil
}

func (r *ContentRepo) listDeckThreadsBulk(ctx context.Context, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	out := make(map[int64][]domain.DeckThreadLink, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = ANY($1::bigint[])
		ORDER BY dt.deck_id ASC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("list deck threads bulk: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			l        domain.DeckThreadLink
			pinnedBy *string
		)
		if err := rows.Scan(
			&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
			&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
			&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
		); err != nil {
			return nil, fmt.Errorf("scan deck thread link: %w", err)
		}
		if pinnedBy != nil {
			l.PinnedBy = *pinnedBy
		}
		out[l.DeckID] = append(out[l.DeckID], l)
	}
	return out, rows.Err()
}

func (r *ContentRepo) GetDeckThreadLink(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, "")
}

func (r *ContentRepo) GetDeckThreadLinkForShare(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, " FOR SHARE OF dt")
}

func (r *ContentRepo) GetDeckThreadLinkForUpdate(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, " FOR UPDATE OF dt")
}

func (r *ContentRepo) getDeckThreadLink(ctx context.Context, deckID, threadID int64, lockClause string) (domain.DeckThreadLink, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		l        domain.DeckThreadLink
		pinnedBy *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = $1 AND dt.thread_id = $2`+lockClause, deckID, threadID).Scan(
		&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
		&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
		&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeckThreadLink{}, domain.ErrNotFound
		}
		return domain.DeckThreadLink{}, fmt.Errorf("get deck thread link (%d, %d): %w", deckID, threadID, err)
	}
	if pinnedBy != nil {
		l.PinnedBy = *pinnedBy
	}
	return l, nil
}
