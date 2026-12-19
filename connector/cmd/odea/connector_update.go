package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/delivery"
	"agora/connector/internal/grammar"
	"agora/connector/internal/machine"
	"agora/connector/internal/operations"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

// -- the autonomous update ----------------------------------------------

// Bounds of the update loop.
const (
	firstUpdate    = 2 * time.Minute
	betweenUpdates = time.Hour
)

// stopSignal: the service signal that stops it for a newer version.
const stopSignal = contract.SignalStop

// closeService: the closing of the service (delivery, socket, locks), set
// by startConnectorService; nil before.
var closeService func()

// stopPayload: the payload of the "stop" signal — {"for": "<version>"}: the
// version that asks the connector in place to let its place. The older "pour"
// key is still sent beside "for", so that a connector of a previous version
// also accepts it. Written by the Windows senders
// (cmd/odea/handover_windows.go), read by stopPurpose: one place for each,
// so that the two sides never diverge again (they did: the senders kept the
// French key when the reader took the English one, and every stop on request
// was refused as unreadable).
func stopPayload(version string) map[string]any {
	return map[string]any{"for": version, "pour": version}
}

// stopPurpose: the version the "stop" signal is asked for ("" if absent):
// the "for" key, otherwise the older "pour" one.
func stopPurpose(sig any) string {
	s, ok := sig.(map[string]any)
	if !ok {
		return ""
	}
	purpose, _ := s["for"].(string)
	if purpose == "" {
		purpose, _ = s["pour"].(string)
	}
	return purpose
}

// shutdownSignal: the "stop" signal (its shape: {"for": "<version>"}; the
// older "pour" key is still read, see stopPayload).
func shutdownSignal(c *connector.Connector, log func(string)) operations.Signal {
	return func(sig any, _ int, _ bool) (*pyjson.Object, error) {
		purpose := stopPurpose(sig)
		ok, reason := update.AcceptShutdown(version.Version, purpose)
		if !ok {
			return pyjson.O("code", grammar.REFUSAL, "output", "stop refused: "+reason), nil
		}
		log("shutdown requested via socket: " + reason)
		go func() {
			time.Sleep(300 * time.Millisecond) // the response leaves first
			if c.Stop != nil {
				c.Stop()
			}
		}()
		return pyjson.O("code", grammar.OK, "output", reason), nil
	}
}

// updateGuard: if this version is on trial and not ready yet, a guard:
// not ready within 60 s of the installation → back to the previous version,
// and restart on it (restartAfterFallback: exit, the service manager restarts;
// Windows: restarted and seen answering).
func updateGuard(m contract.Machine, ch state.Paths, log func(string)) {
	e := update.Read(ch.Update)
	if e.Trial == "" || e.Trial != version.Version || e.Ready {
		return
	}
	log(fmt.Sprintf("update: version %s on trial (previous %s)", e.Trial, e.Previous))
	go func() {
		time.Sleep(max(time.Second, time.Until(e.Since.Add(update.ReadyTimeout))))
		if update.Read(ch.Update).Ready {
			return
		}
		v, err := update.RollBack(ch)
		if err != nil {
			log(fmt.Sprintf("update: version %s not ready in %s, rollback failed (%v)", e.Trial, update.ReadyTimeout, err))
			return
		}
		log(fmt.Sprintf("update: version %s not ready in %s: rolled back to %s", v, update.ReadyTimeout, e.Previous))
		restartAfterFallback(m, ch, e.Previous, log)
	}()
}

// markReady: socket open and a successful call to Odea → the trial of an
// update is over (nothing if no trial).
func markReady(c *connector.Connector, ch state.Paths, loadedConf bool, log func(string)) {
	for i := 0; !loadedConf && i < 6; i++ {
		time.Sleep(10 * time.Second)
		_, err := c.ReadConfig()
		loadedConf = err == nil
		if loadedConf {
			reparerHooks(c, ch, log) // the choices read late, the startup repair too
		}
	}
	if !loadedConf {
		return
	}
	e := update.Read(ch.Update)
	if e.Trial == version.Version && !e.Ready {
		if err := update.MarkReady(ch); err == nil {
			log(fmt.Sprintf("update: version %s ready", version.Version))
		}
	}
}

// turnsInFlightSignal: the service signal that returns the tools' turns in
// flight.
const turnsInFlightSignal = contract.SignalTurnsInFlight

// suspendDeliverySignal / liftDeliverySignal: the drain of a
// redeployment — delivery is suspended while the turns in flight finish,
// then lifted if the update did not succeed.
const (
	suspendDeliverySignal = contract.SignalSuspendDelivery
	liftDeliverySignal    = contract.SignalLiftDelivery
)

// turnsInFlight: the turns in flight of all the tools that can tell them
// (contract.TurnsInFlight; no tool name here).
func turnsInFlight(tools []contract.Tool) []string {
	var out []string
	for _, o := range tools {
		if t, ok := o.(contract.TurnsInFlight); ok {
			out = append(out, t.TurnsInFlight()...)
		}
	}
	return out
}

// drainSignal: the payload of the turns_in_flight signal of a drain — {"update":
// version, "hints": {…}} (the command's identification variables, as the
// agent's commands send them). Outside a drain (bare signal, or a version
// from before the payload): empty version, no clue.
func drainSignal(sig any) (version string, hints map[string]string) {
	s, ok := sig.(map[string]any)
	if !ok {
		return "", nil
	}
	version = strings.TrimSpace(pyjson.Str(s["update"]))
	if raw, ok := s["hints"].(map[string]any); ok {
		hints = map[string]string{}
		for k, v := range raw {
			if v := strings.TrimSpace(pyjson.Str(v)); v != "" {
				hints[k] = v
			}
		}
	}
	return version, hints
}

// callingSession: the session key of the querying command (the drain's
// wait does not wait for itself). The COMMAND's identification variables
// first — it knows who it is (an agent turn can only lie about itself, and
// the stake does not go beyond exclusion from the wait); ancestry as a
// fallback (it designates the session of a turn's shell by its engine — on
// the ZCode side: with two turns in flight in the same engine, it does not
// resolve; neither do the clues when the engine does not set its variable in
// the shell, the fallback is then documented: the wait takes everyone, as
// before). Outside a session (a terminal): "" likewise.
func callingSession(sv *operations.Service, pid int, aPID bool, hints map[string]string) string {
	for _, trial := range []struct {
		pid  int
		aPID bool
	}{{0, false}, {pid, aPID}} { // 1. the clues alone, 2. ancestry as a fallback
		id, err := sv.Identifier(trial.pid, trial.aPID, hints, "")
		if err != nil || id == nil || id.SessionID == 0 {
			continue
		}
		sessions, err := sv.Sessions(operations.FreshSessionsS)
		if err != nil {
			continue
		}
		for _, s := range sessions {
			if n, _ := pyjson.Int(s.Get("session_id")); n == id.SessionID {
				return pyjson.Str(s.Get("session_key"))
			}
		}
	}
	return ""
}

// drainSet: what the tours_en_vol signal remembers of the current drain, so
// as to log only its transitions (instrumentation): the setting (the awaited
// turns, that of the command excluded where applicable) and the end of the
// wait (no turn in flight any more).
type drainSet struct {
	mu         sync.Mutex
	version    string
	inProgress bool
}

// noteDown: the transitions of the drain. An update that finds turns in flight
// says so; the end of the wait too; the expiry will be said by the
// suspension's log ("suspension expirée"). Outside a drain (bare signal):
// nothing, the state is reset.
func (d *drainSet) noteDown(version string, turns []string, excluded bool, journal func(string)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case version == "":
		d.version, d.inProgress = "", false
		return
	case version != d.version:
		d.version, d.inProgress = version, len(turns) > 0
	case d.inProgress && len(turns) == 0:
		d.inProgress = false
		journal("update: no more turns in flight")
		return
	case !d.inProgress && len(turns) > 0:
		d.inProgress = true
	default:
		return
	}
	if len(turns) > 0 {
		l := fmt.Sprintf("update %s: waiting for %d turn(s) in flight (%s)", version, len(turns), strings.Join(turns, ", "))
		if excluded {
			l += " — command's own turn excluded"
		}
		journal(l)
	}
}

// updateLoop: at startup then every hour, the published version; if it
// applies, signed and tried, it replaces the binary and the service restarts
// on it (same PID).
func updateLoop(c *connector.Connector, ch state.Paths, shut func(), log func(string), deliverer *delivery.Deliverer) {
	if exe, err := os.Executable(); err != nil || filepath.Dir(exe) != ch.Bin {
		return // a binary outside ~/.odea/bin (trial, compilation) is not replaced
	}
	// The first check and the following ones wait for their time — or the
	// server's wake-up. The keys are read again from ~/.odea/config.json at
	// each round to take TOFU pinning into account.
	saidNoKey := false
	wakeup := c.UpdateWakeup()
	select {
	case <-wakeup:
	case <-time.After(firstUpdate):
	}
	for {
		if len(update.KeysFromConfig(ch.Config)) == 0 {
			if !saidNoKey {
				log("update: no pinned publication key, waiting")
				saidNoKey = true
			}
			select {
			case <-wakeup:
			case <-time.After(betweenUpdates):
			}
			continue
		}
		saidNoKey = false
		checkForUpdate(c, ch, shut, log, deliverer)
		select {
		case <-wakeup:
			log("update: woken (version announced by Odea or authentication refused): checking right away")
		case <-time.After(betweenUpdates):
		}
	}
}

// checkForUpdate: one round — reads the published manifest and installs the update
// if it applies.
func checkForUpdate(c *connector.Connector, ch state.Paths, shut func(), log func(string), deliverer *delivery.Deliverer) {
	m, err := update.ReadManifest(c.URL, c.Token())
	if err != nil {
		return
	}
	target, reason := update.Pick(m, c.MachineName(), update.Read(ch.Update))
	if target == nil {
		if !strings.HasPrefix(reason, "up to date") {
			log("update: " + reason)
		}
		return
	}
	installUpdate(c, ch, shut, log, deliverer, m, target)
}

// installUpdate: replaces the binary and restarts the service on it. The restart waits
// for the end of the turns in flight (at most update.MaxTurnsWait), between the trial
// and the replacement. The drain — delivery is suspended during the wait: no new turn
// starts, the turns in flight finish on their own, the wait converges.
func installUpdate(c *connector.Connector, ch state.Paths, shut func(), log func(string), deliverer *delivery.Deliverer, m *update.Manifest, target *update.Target) {
	wait := func() {
		// Each step is said — called between the successful
		// trial of the binary and its replacement. The wait
		// covers all the turns in flight (it runs in the
		// service, it is not an agent turn).
		log("update " + m.Version + ": binary tested; replacing after draining turns in flight")
		if deliverer != nil {
			deliverer.Suspend("update " + m.Version)
		}
		update.AwaitTurns(func() []string { return turnsInFlight(c.Tools) },
			update.MaxTurnsWait, update.TurnsWaitStep, nil, log)
	}
	if err := update.Install(m, target, ch, tryBinary, wait); err != nil {
		log(fmt.Sprintf("update %s refused: %v", m.Version, err))
		if deliverer != nil {
			deliverer.Lift() // nothing was replaced: the machine does not stay mute
		}
		return
	}
	log(fmt.Sprintf("update: %s installed, restarting on new version", m.Version))
	shut()
	restartAfterUpdate(c.Machine, ch, m.Version, log)
}

// repairHooks: connector.RepairHooks, one log line per repaired tool.
// Only the binary of ~/.odea/bin sets the hooks (like updateGuard): a
// trial or compilation binary does not write in the settings of the
// machine's tools.
func reparerHooks(c *connector.Connector, ch state.Paths, log func(string)) {
	if !installedBinary(ch) {
		return
	}
	for _, l := range c.RepairHooks() {
		log(l)
	}
}

// installedBinary: whether the running binary is the one of ~/.odea/bin.
func installedBinary(ch state.Paths) bool {
	exe, err := os.Executable()
	return err == nil && filepath.Dir(exe) == ch.Bin
}

// reparerBinaires: connector.RepairBinaries on the configuration read,
// rewritten (backup first) if it changes.
func reparerBinaires(m contract.Machine, path string, conf *pyjson.Object, log func(string)) {
	lines, change := connector.RepairBinaries(conf, connector.Executables(tools.All(m, pyjson.New(), nil)),
		machine.PersonalFolder(), func(exe string) string {
			p, err := exec.LookPath(exe)
			if err != nil {
				return ""
			}
			return p
		})
	for _, l := range lines {
		log("tools: " + l)
	}
	if !change {
		return
	}
	p := machine.Expand(path)
	if ch, err := state.Here(); err == nil && machine.IsRegularFile(p) {
		if _, err := machine.Backup(p, ch.Backups); err != nil {
			log(fmt.Sprintf("tools: cannot back up %s (%v): config.json not rewritten", p, err))
			return
		}
	}
	if err := machine.WriteAtomic(p, config.Encode(conf), 0o600); err != nil {
		log(fmt.Sprintf("tools: %s not rewritten (%v)", p, err))
	}
}

// frenchUseFile: where the service counts the French command words ("": no home).
func frenchUseFile() string {
	paths, err := state.Here()
	if err != nil {
		return ""
	}
	return paths.French
}
