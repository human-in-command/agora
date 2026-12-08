package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// GatewayRepo implements ports.GatewayRepository backed by PostgreSQL.
type GatewayRepo struct {
	pool *pgxpool.Pool
}

var _ ports.GatewayRepository = (*GatewayRepo)(nil)

// NewGatewayRepo creates a GatewayRepo bound to pool.
func NewGatewayRepo(pool *pgxpool.Pool) *GatewayRepo {
	return &GatewayRepo{pool: pool}
}

func (r *GatewayRepo) GetGatewayByTokenHash(ctx context.Context, tokenHash string) (domain.Gateway, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Gateway
	err := q.QueryRow(ctx, `
		SELECT id, thread_id, name, agent_id, token_hash, permissions, expires_at, revoked_at
		FROM gateways
		WHERE token_hash = $1
	`, tokenHash).Scan(
		&out.ID, &out.ThreadID, &out.Name, &out.AgentID,
		&out.TokenHash, &out.Permissions, &out.ExpiresAt, &out.RevokedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Gateway{}, domain.ErrNotFound
		}
		return domain.Gateway{}, fmt.Errorf("get gateway by token hash: %w", err)
	}
	return out, nil
}
