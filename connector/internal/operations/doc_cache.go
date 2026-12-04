package operations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// BlockVersionEntry holds the last-read version and text content of a block
// for a given session, so `agora doc edit` can send the expected version
// automatically and compute a diff on stale_version conflicts.
type BlockVersionEntry struct {
	Version int64  `json:"version"`
	Content string `json:"content,omitempty"`
}

type sessionBlockCache struct {
	Blocks  map[string]BlockVersionEntry `json:"blocks"`
	Targets map[string]string            `json:"targets"`
}

// BlockVersionCache stores per-session block versions in memory and optionally
// persists them to a JSON file in the connector state directory.
type BlockVersionCache struct {
	mu       sync.Mutex
	filePath string
	loaded   bool
	sessions map[string]*sessionBlockCache
}

// NewBlockVersionCache creates a cache backed by filePath (empty: memory only).
func NewBlockVersionCache(filePath string) *BlockVersionCache {
	return &BlockVersionCache{
		filePath: filePath,
		sessions: map[string]*sessionBlockCache{},
	}
}

func (c *BlockVersionCache) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.filePath == "" {
		return
	}
	raw, err := os.ReadFile(c.filePath)
	if err != nil {
		return
	}
	var data map[string]*sessionBlockCache
	if json.Unmarshal(raw, &data) == nil && data != nil {
		c.sessions = data
	}
}

func (c *BlockVersionCache) saveLocked() {
	if c.filePath == "" {
		return
	}
	raw, err := json.Marshal(c.sessions)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(c.filePath), 0o700)
	tmp := c.filePath + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, c.filePath)
	}
}

func (c *BlockVersionCache) sessionLocked(sessionID int64) *sessionBlockCache {
	c.loadLocked()
	key := strconv.FormatInt(sessionID, 10)
	sc := c.sessions[key]
	if sc == nil {
		sc = &sessionBlockCache{
			Blocks:  map[string]BlockVersionEntry{},
			Targets: map[string]string{},
		}
		c.sessions[key] = sc
	}
	if sc.Blocks == nil {
		sc.Blocks = map[string]BlockVersionEntry{}
	}
	if sc.Targets == nil {
		sc.Targets = map[string]string{}
	}
	return sc
}

func targetCacheKey(thread, deckID, pos string) string {
	return thread + ":" + deckID + ":" + pos
}

// RememberBlock stores the read version and content for blockID and records its
// (thread, deckID, pos) -> blockID mapping.
func (c *BlockVersionCache) RememberBlock(sessionID int64, thread, deckID, pos, blockID string, version int64, content string) {
	if c == nil || blockID == "" || version <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sc := c.sessionLocked(sessionID)
	sc.Blocks[blockID] = BlockVersionEntry{Version: version, Content: content}
	if thread != "" && deckID != "" && pos != "" {
		sc.Targets[targetCacheKey(thread, deckID, pos)] = blockID
	}
	c.saveLocked()
}

// RememberSingleBlock records that a single-block document maps directly to blockID.
func (c *BlockVersionCache) RememberSingleBlock(sessionID int64, thread, deckID, blockID string) {
	if c == nil || thread == "" || deckID == "" || blockID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sc := c.sessionLocked(sessionID)
	sc.Targets[targetCacheKey(thread, deckID, "")] = blockID
	c.saveLocked()
}

// LookupBlock returns the cached version entry for a block ID.
func (c *BlockVersionCache) LookupBlock(sessionID int64, blockID string) (BlockVersionEntry, bool) {
	if c == nil || blockID == "" {
		return BlockVersionEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sc := c.sessionLocked(sessionID)
	e, ok := sc.Blocks[blockID]
	return e, ok
}

// ResolveTarget looks up a cached (thread, deckID, pos) -> (blockID, entry).
func (c *BlockVersionCache) ResolveTarget(sessionID int64, thread, deckID, pos string) (string, BlockVersionEntry, bool) {
	if c == nil || thread == "" || deckID == "" {
		return "", BlockVersionEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sc := c.sessionLocked(sessionID)
	blockID, ok := sc.Targets[targetCacheKey(thread, deckID, pos)]
	if !ok && pos != "" {
		// Also check if pos itself is a cached block ID.
		if e, found := sc.Blocks[pos]; found {
			return pos, e, true
		}
		return "", BlockVersionEntry{}, false
	}
	e, ok := sc.Blocks[blockID]
	if !ok {
		return "", BlockVersionEntry{}, false
	}
	return blockID, e, true
}
