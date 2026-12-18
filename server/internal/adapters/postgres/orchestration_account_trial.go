package postgres

import (
	"context"
	"fmt"
	"time"
)

// ClaimAccountTrial takes the single trial of a free account until a moment: one
// statement, so that two launches never both hold it. It writes only the "trial"
// key of the capabilities.
func (r *OrchestrationRepo) ClaimAccountTrial(ctx context.Context, accountID int64, now, until time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE tool_accounts
		SET capabilities = jsonb_set(COALESCE(capabilities, '{}'::jsonb), '{trial}',
		                             jsonb_build_object('until', $3::text), true)
		WHERE id = $1
		  AND (jsonb_typeof(capabilities->'trial') IS DISTINCT FROM 'object'
		       OR (capabilities->'trial'->>'until')::timestamptz <= $2)
	`, accountID, now.UTC(), until.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, fmt.Errorf("claim trial of account %d: %w", accountID, err)
	}
	return tag.RowsAffected() == 1, nil
}
