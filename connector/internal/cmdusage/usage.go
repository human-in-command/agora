// Package cmdusage counts the commands agents run, for the administration
// screen: which command, how it ended, how long it took. Never an argument
// nor a content. Totals stay in memory and leave in batches: no network call
// per command, and a failure here never reaches a command. A connector that
// stops leaves the totals not sent yet to the next one (Save, Load).
package cmdusage

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sync"
	"time"

	"agora/connector/internal/api"
)

// Outcomes of a command. A refusal is Agora doing its work (a guardrail, a
// missing right); an error is a command that did not work.
const (
	OK      = "ok"
	Refused = "refused"
	Error   = "error"
)

const (
	// Unknown names a command the grammar does not have: the typed word is
	// never reported.
	Unknown = "unknown"
	// Every is the time between two batches.
	Every = 5 * time.Minute
	// BatchSize is the number of totals in one request (the server's limit).
	BatchSize = 500
	maxKeys   = 2000
)

// durationBounds are the upper bounds of the duration classes, in
// milliseconds. The last one also takes everything longer.
var durationBounds = []int{50, 100, 150, 250, 400, 600, 1000, 1500, 2500, 4000, 6000, 10000,
	15000, 30000, 60000, 120000, 300000, 600000}

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Key is what a total counts. Session only lets the server find the agent: it
// is not stored there.
type Key struct {
	Session int64
	Command string
	Outcome string
	Error   string
	LeMS    int
}

// Total is a key and its number of uses.
type Total struct {
	Key
	Uses int64
}

// Collector holds the totals not sent yet. A nil Collector counts nothing.
type Collector struct {
	Send func([]Total) error

	mu     sync.Mutex
	totals map[Key]int64
}

func durationClass(d time.Duration) int {
	for _, b := range durationBounds {
		if d <= time.Duration(b)*time.Millisecond {
			return b
		}
	}
	return durationBounds[len(durationBounds)-1]
}

// Record counts one command.
func (c *Collector) Record(session int64, command, outcome, slug string, d time.Duration) {
	if c == nil || command == "" {
		return
	}
	if outcome == OK {
		slug = ""
	} else if !slugRE.MatchString(slug) {
		slug = "other"
	}
	c.add(Key{session, command, outcome, slug, durationClass(d)}, 1)
}

func (c *Collector) add(k Key, n int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.totals == nil {
		c.totals = map[Key]int64{}
	}
	if _, known := c.totals[k]; !known && len(c.totals) >= maxKeys {
		return
	}
	c.totals[k] += n
}

// Flush sends the totals. What Agora could not receive waits for the next
// batch; what it refused (a server without this route) is dropped.
func (c *Collector) Flush() {
	if c == nil || c.Send == nil {
		return
	}
	c.mu.Lock()
	taken := c.totals
	c.totals = nil
	c.mu.Unlock()
	list := make([]Total, 0, len(taken))
	for k, n := range taken {
		list = append(list, Total{k, n})
	}
	for len(list) > 0 {
		n := min(len(list), BatchSize)
		if err := c.Send(list[:n]); err != nil {
			if waits(err) {
				for _, t := range list {
					c.add(t.Key, t.Uses)
				}
			}
			return
		}
		list = list[n:]
	}
}

// Save writes the totals not sent yet to a file, for the next connector: an
// update restarts the connector between two batches.
func (c *Collector) Save(path string) error {
	if c == nil {
		return nil
	}
	c.Load(path) // a file nobody took back yet is not lost
	c.mu.Lock()
	taken := c.totals
	c.totals = nil
	c.mu.Unlock()
	if len(taken) == 0 {
		return nil
	}
	list := make([]Total, 0, len(taken))
	for k, n := range taken {
		list = append(list, Total{k, n})
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// Load takes back what Save wrote, and removes the file. Nothing to read, or
// nothing readable: nothing to take back.
func (c *Collector) Load(path string) {
	if c == nil {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil || os.Remove(path) != nil { // left in place, it would be counted twice
		return
	}
	var list []Total
	if json.Unmarshal(b, &list) != nil {
		return
	}
	for _, t := range list {
		if t.Command != "" && t.Uses > 0 {
			c.add(t.Key, t.Uses)
		}
	}
}

func waits(err error) bool {
	var refusal *api.Refusal
	return !errors.As(err, &refusal) || refusal.Code >= 500
}

// Loop sends a batch every Every, for ever.
func (c *Collector) Loop() {
	for {
		time.Sleep(Every)
		func() {
			defer func() { _ = recover() }()
			c.Flush()
		}()
	}
}
