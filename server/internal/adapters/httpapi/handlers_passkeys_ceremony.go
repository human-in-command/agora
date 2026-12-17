package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"agora/server/internal/ports"
)

type passkeyCeremony struct {
	Kind      passkeyCeremonyKind `json:"kind"`
	Challenge []byte              `json:"challenge"`
	UserID    int64               `json:"user_id"`
	Label     string              `json:"label"`
	ExpiresAt time.Time           `json:"expires_at"`
}

// passkeyCeremonyStore persists short-lived WebAuthn ceremonies in the shared
// EphemeralStore when configured (cluster-ready via Valkey or PostgreSQL),
// falling back to a process-local map only when EphemeralStore is nil
// (lightweight unit tests).
type passkeyCeremonyStore struct {
	ephemeral ports.EphemeralStore
	mu        sync.Mutex
	items     map[string]passkeyCeremony
}

func newPasskeyCeremonyStore(ephemeral ports.EphemeralStore) *passkeyCeremonyStore {
	return &passkeyCeremonyStore{
		ephemeral: ephemeral,
		items:     make(map[string]passkeyCeremony),
	}
}

func (s *passkeyCeremonyStore) open(ctx context.Context, kind passkeyCeremonyKind, now time.Time, userID int64, label string) (string, []byte, error) {
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return "", nil, err
	}
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return "", nil, err
	}
	id := hex.EncodeToString(idBytes[:])
	ceremony := passkeyCeremony{
		Kind:      kind,
		Challenge: challenge,
		UserID:    userID,
		Label:     label,
		ExpiresAt: now.Add(passkeyCeremonyTTL),
	}

	if s.ephemeral != nil {
		payload, err := json.Marshal(ceremony)
		if err != nil {
			return "", nil, err
		}
		if err := s.ephemeral.SetKV(ctx, passkeyCeremonyKeyPrefix+id, payload, passkeyCeremonyTTL); err != nil {
			return "", nil, err
		}
		return id, challenge, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.items {
		if !v.ExpiresAt.After(now) {
			delete(s.items, k)
		}
	}
	if len(s.items) >= passkeyMaxCeremonies {
		for k := range s.items {
			delete(s.items, k)
			if len(s.items) < passkeyMaxCeremonies {
				break
			}
		}
	}
	s.items[id] = ceremony
	return id, challenge, nil
}

func (s *passkeyCeremonyStore) take(ctx context.Context, id string, kind passkeyCeremonyKind, now time.Time) (passkeyCeremony, bool) {
	if id == "" {
		return passkeyCeremony{}, false
	}
	if s.ephemeral != nil {
		raw, ok, err := s.ephemeral.GetAndDeleteKV(ctx, passkeyCeremonyKeyPrefix+id)
		if err != nil || !ok {
			return passkeyCeremony{}, false
		}
		var c passkeyCeremony
		if err := json.Unmarshal(raw, &c); err != nil {
			return passkeyCeremony{}, false
		}
		if c.Kind != kind || !c.ExpiresAt.After(now) {
			return passkeyCeremony{}, false
		}
		return c, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.items[id]
	if !ok {
		return passkeyCeremony{}, false
	}
	delete(s.items, id)
	if c.Kind != kind || !c.ExpiresAt.After(now) {
		return passkeyCeremony{}, false
	}
	return c, true
}
