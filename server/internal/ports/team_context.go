package ports

import (
	"context"
)

// TeamContextRepository reads the stored work/personal context tags of teams behind a
// persistence port. Nothing sets them any more: a team is judged on its threads and
// availabilities (`domain.TeamContextVisible`).
type TeamContextRepository interface {
	TeamContextTagsByIDs(ctx context.Context, teamIDs []int64) (map[int64][]string, error)
}
