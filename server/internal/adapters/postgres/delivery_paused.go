package postgres

import (
	"strings"
	"time"

	"agora/server/internal/domain"
)

// addPausedAccounts adds the pauses of the owner's accounts to its exhausted windows.
func addPausedAccounts(exhausted map[int64]map[string][]domain.QuotaWindow, ownerID int64, accounts []domain.ToolAccount, now time.Time) {
	for _, w := range domain.BackoffQuotaWindows(accounts, now) {
		for _, acc := range accounts {
			if acc.ID != w.ToolAccountID {
				continue
			}
			if exhausted[ownerID] == nil {
				exhausted[ownerID] = make(map[string][]domain.QuotaWindow)
			}
			prov := strings.ToLower(acc.Provider)
			exhausted[ownerID][prov] = append(exhausted[ownerID][prov], w)
		}
	}
}
