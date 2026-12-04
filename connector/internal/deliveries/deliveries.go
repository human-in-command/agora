// Package deliveries carries the register of the deliveries an adapter has
// opened, by session key. It lives outside contrat because this register has
// a mutex (state), whereas contrat only carries the contract itself (types
// and interfaces, no state).
package deliveries

import (
	"sync"

	"agora/connector/internal/contract"
)

// Deliveries: the deliveries an adapter has opened, by session key
// (`_livraisons`, `livraison_de` in the Python).
type Deliveries struct {
	mu sync.Mutex
	m  map[string]contract.Delivery
}

// Keep: the open delivery for this key.
func (l *Deliveries) Keep(key string, liv contract.Delivery) contract.Delivery {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]contract.Delivery{}
	}
	l.m[key] = liv
	return liv
}

// Forget: only if it is still that one.
func (l *Deliveries) Forget(key string, liv contract.Delivery) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] == liv {
		delete(l.m, key)
	}
}

// ByKey: the open delivery for this key, or nil (to know which Agora
// session it serves).
func (l *Deliveries) ByKey(key string) contract.Delivery {
	if key == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[key]
}

// De follows `livraison_de`: the delivery open for the session (by its key,
// and its Agora number if known on both sides), or nil.
func (l *Deliveries) De(s *contract.LocalSession) contract.Delivery {
	if s == nil || s.Key == "" {
		return nil
	}
	l.mu.Lock()
	liv := l.m[s.Key]
	l.mu.Unlock()
	if liv == nil {
		return nil
	}
	if s.WithSessionID && liv.SessionID() != 0 && liv.SessionID() != s.SessionID {
		return nil
	}
	return liv
}
