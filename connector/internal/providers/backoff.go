package providers

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The back-off on 429 from Anthropic's usage API. Measured: the connector
// read the plans every 5 min; after about 36 h at that pace the API answered
// 429, and the next reading, 5 min later, kept the limit going. From now on:
// on 429, `Retry-After` if provided, otherwise 10, 20, 40 min, capped at 1
// h; the normal pace returns at the first success. Pure logic (the clock is
// given): testable without a network.

// Reason429: the cause said to the interface ("429" is its short form).
const Reason429 = "provider: too many requests (429)"

const (
	backoffBase = 10 * time.Minute
	backoffCap  = time.Hour
)

// BackoffDelay: the wait after the n-th consecutive 429 (n ≥ 1). `retryAfter`
// > 0 (the provider's header) is authoritative, under the cap.
func BackoffDelay(n int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return min(retryAfter, backoffCap)
	}
	d := backoffBase
	for i := 1; i < n && d < backoffCap; i++ {
		d *= 2
	}
	return min(d, backoffCap)
}

// ReadRetryAfter: the value of the `Retry-After` header (whole seconds or
// HTTP date) → the wait; 0 if missing, unreadable or already past.
func ReadRetryAfter(value string, now time.Time) time.Duration {
	v := strings.TrimSpace(value)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil {
		if s > 0 {
			return time.Duration(s) * time.Second
		}
		return 0
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// Backoff: the waiting state after 429s. The zero value is ready.
type Backoff struct {
	mu   sync.Mutex
	n    int
	upTo time.Time
}

// Waiting: how much longer before being allowed to call (0: allowed).
func (r *Backoff) Waiting(now time.Time) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d := r.upTo.Sub(now); d > 0 {
		return d
	}
	return 0
}

// Failure429: a 429 has just been received at `now`.
func (r *Backoff) Failure429(now time.Time, retryAfter time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	r.upTo = now.Add(BackoffDelay(r.n, retryAfter))
}

// Success: the normal pace returns.
func (r *Backoff) Success() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n, r.upTo = 0, time.Time{}
}
