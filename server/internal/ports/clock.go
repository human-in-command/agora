// Package ports defines the infrastructure interfaces owned by the Agora
// application core. Adapters implement these ports without leaking external
// driver types into the domain or application layers.
package ports

import (
	"sync"
	"time"
)

// Clock provides the current UTC instant.
// Production uses RealClock; tests inject a controllable FakeClock.
type Clock interface {
	Now() time.Time
}

// RealClock implements Clock using the system wall clock normalized to UTC.
type RealClock struct{}

// Now returns the current system time in UTC.
func (RealClock) Now() time.Time {
	return time.Now().UTC()
}

// FakeClock implements Clock with a deterministic, concurrency-safe UTC instant
// for unit and integration tests.
type FakeClock struct {
	mu  sync.RWMutex
	now time.Time
}

// NewFakeClock creates a FakeClock initialized to the given instant in UTC.
func NewFakeClock(initial time.Time) *FakeClock {
	return &FakeClock{now: initial.UTC()}
}

// Now returns the current frozen UTC instant.
func (c *FakeClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

// Set replaces the current instant with t (normalized to UTC).
func (c *FakeClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t.UTC()
	c.mu.Unlock()
}

// Advance moves the clock forward by d and returns the new UTC instant.
func (c *FakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	c.now = c.now.Add(d)
	next := c.now
	c.mu.Unlock()
	return next
}
