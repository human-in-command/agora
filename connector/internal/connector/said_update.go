package connector

// The install triggered at opening. The server says, in the response of the
// action long poll (field `version_servie`), the published client version
// when it differs from the one this connector declares — and it is open to
// it (the manifest's `machines` respected by the server). The connector
// wakes its update loop: the install comes in seconds instead of at the
// hourly deadline. The wake-up leaves ONCE per said version: the long poll
// repeats the field at each response as long as the machine has not declared
// the new one (or as long as a rollback refuses it) — the loop keeps its
// schedule, its refused versions and all its guard (update.Pick).

// SayServedVersion: Odea says a served version; wake the update loop if it
// has not been said already. Empty: nothing.
func (c *Connector) SayServedVersion(v string) {
	if v == "" {
		return
	}
	c.mu.Lock()
	if v == c.saidUpdate {
		c.mu.Unlock()
		return
	}
	c.saidUpdate = v
	c.mu.Unlock()
	c.wakeUpdate()
}

// wakeUpdate: wakes the update loop; a wake-up already waiting is enough (the
// round it triggers reads the last said version).
func (c *Connector) wakeUpdate() {
	select {
	case c.updateWake <- struct{}{}:
	default:
	}
}

// UpdateWakeup: the channel of the wake-ups of the update loop.
func (c *Connector) UpdateWakeup() <-chan struct{} { return c.updateWake }
