package postgres

import (
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// disableJITUnlessSet turns PostgreSQL's JIT compilation off for the pool's connections
// unless the DSN already decides it (a `jit` parameter, or `-c jit=…` in `options`).
//
// Agora runs many small OLTP queries; a few of them (the Network overview's sessions
// query among them) have an estimated cost just above the default jit_above_cost of
// 100000, which makes PostgreSQL compile ~150-200 ms of machine code before running a
// ~30 ms query. Measured on a production-sized database: 300 ms with JIT, 35 ms without.
// Setting it here, rather than with ALTER DATABASE, makes every installation benefit and
// keeps the setting in version control.
func disableJITUnlessSet(cfg *pgxpool.Config) {
	params := cfg.ConnConfig.RuntimeParams
	if params == nil {
		params = map[string]string{}
		cfg.ConnConfig.RuntimeParams = params
	}
	if _, set := params["jit"]; set {
		return
	}
	if strings.Contains(params["options"], "jit=") {
		return
	}
	params["jit"] = "off"
}
