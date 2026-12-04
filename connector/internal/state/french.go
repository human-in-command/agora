package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agora/connector/internal/machine"
)

// FrenchUse is the count of the French command words typed on this machine
// while they remain accepted as aliases: they can be removed once it stops
// moving.
type FrenchUse struct {
	Total int            `json:"total"`
	Words map[string]int `json:"words"`
	Since time.Time      `json:"since"`
	Last  time.Time      `json:"last"`
}

var frenchLock sync.Mutex

// ReadFrenchUse reads the counter; empty if absent or unreadable.
func ReadFrenchUse(file string) FrenchUse {
	var u FrenchUse
	if raw, err := os.ReadFile(file); err == nil && json.Unmarshal(raw, &u) != nil {
		u = FrenchUse{}
	}
	return u
}

// CountFrench adds the words of one call to the counter. Best effort: it never
// creates the folder of the machine and never fails a command. Two processes
// writing at once may lose a count, which does not change what is looked for:
// whether the counter still moves.
func CountFrench(file string, words []string) {
	if len(words) == 0 || file == "" {
		return
	}
	if st, err := os.Stat(filepath.Dir(file)); err != nil || !st.IsDir() {
		return
	}
	frenchLock.Lock()
	defer frenchLock.Unlock()
	u := ReadFrenchUse(file)
	if u.Words == nil {
		u.Words = map[string]int{}
	}
	now := time.Now().UTC().Truncate(time.Second)
	if u.Since.IsZero() {
		u.Since = now
	}
	u.Last = now
	for _, w := range words {
		u.Words[w]++
		u.Total++
	}
	if raw, err := json.MarshalIndent(u, "", "  "); err == nil {
		_ = machine.WriteAtomic(file, append(raw, '\n'), 0o600)
	}
}
