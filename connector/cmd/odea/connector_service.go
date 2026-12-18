package main

import (
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/cmdusage"
	"agora/connector/internal/config"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/delivery"
	"agora/connector/internal/grammar"
	"agora/connector/internal/incidents"
	"agora/connector/internal/local"
	"agora/connector/internal/operations"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

// startConnectorService: the local socket, the reception of the hook
// shims, delivery, and the background loops — until the service stops.
func startConnectorService(c *connector.Connector, conf *pyjson.Object, locks []contract.Lock, ch state.Paths, errConf error, log func(string)) int {
	g, err := grammar.Embedded()
	if err != nil {
		log(fmt.Sprintf("grammar: %v", err))
		return grammar.USAGE
	}
	commands := newUsageCollector(c)
	usageFile := filepath.Join(ch.State, "command_usage.json")
	commands.Load(usageFile)
	go commands.Loop()
	service := newOperationsService(c, g, ch, commands, log)
	// The reception of the hook shims (`demarrer`) and the delivery
	// of messages — the sessions resumed at startup from the state (their
	// cursors are at Odea's). "livraison": false: no push (the sessions are
	// declared, they read their threads).
	deliverer, accueil, watches := serviceDelivery(c, conf, log)
	// `odea welcome` adds the connector's wake-up line for the session, like
	// the hook.
	service.Wakeup = accueil.WakeupOf
	if deliverer != nil {
		// Release (without detaching) the served session when the connector
		// has just reported its termination action — see
		// internal/connector.Connector.AfterTerminate.
		c.AfterTerminate = func(tool, key, why string) { deliverer.DropByKey(tool, key, why) }
	}
	wireToolsToConnector(c, accueil)
	registerCoreSignals(service, c, deliverer, accueil, log)
	registerDrainSignals(service, c, deliverer, log)
	registerToolSignals(service, c, log)
	longOnes := map[string]local.LongCommand{}
	if deliverer != nil {
		longOnes[contract.SignalWait] = watches.Wait(deliverer, g.Protocol)
	}
	srv := serveLocal(service, c, g, longOnes, ch, errConf, log)
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, syscall.SIGTERM, os.Interrupt)
	c.Stop = func() { shutdown <- syscall.SIGTERM }
	shut := func() {
		if deliverer != nil {
			deliverer.Shutdown() // the locks are released; the state remains, for resumption
		}
		srv.Stop()
		if err := commands.Save(usageFile); err != nil {
			log(fmt.Sprintf("command usage not kept: %v", err))
		}
		for _, v := range locks {
			_ = v.Release()
		}
	}
	closeService = shut
	go func() {
		<-shutdown
		shut()
		os.Exit(0)
	}()
	resumeDelivery(c, deliverer, log)
	startServiceLoops(c, ch, shut, log, deliverer, accueil)
	c.Loop()
	return grammar.OK
}

// newUsageCollector: counts the commands run on this machine and sends the totals to Odea.
func newUsageCollector(c *connector.Connector) *cmdusage.Collector {
	return &cmdusage.Collector{Send: func(totals []cmdusage.Total) error {
		list := make([]any, len(totals))
		for i, t := range totals {
			list[i] = pyjson.O("session_id", t.Session, "command", t.Command, "outcome", t.Outcome,
				"error", t.Error, "le_ms", t.LeMS, "uses", t.Uses)
		}
		_, err := c.Call("POST", "/api/v3/connector/usage", pyjson.O("totals", list), 10*time.Second, 0)
		return err
	}}
}

// newOperationsService: the operations served on the local socket, wired to the connector.
func newOperationsService(c *connector.Connector, g *grammar.Grammar, ch state.Paths, commands *cmdusage.Collector, log func(string)) *operations.Service {
	return &operations.Service{
		Usage: commands,
		API: func(m, ch string, body any, session int64) (any, error) {
			rep, err := c.Call(m, ch, body, operations.CallS, session)
			if err == nil && m == "POST" && strings.HasSuffix(ch, "/messages") {
				c.WakeSessions(false)
			}
			return rep, err
		},
		APIWithAlias: func(alias, m, ch string, body any, session int64) (any, error) {
			rep, err := c.CallWithAlias(alias, m, ch, body, operations.CallS, session)
			if err == nil && m == "POST" && strings.HasSuffix(ch, "/messages") {
				c.WakeSessions(false)
			}
			return rep, err
		},
		FrenchUse:         frenchUseFile(),
		BlockVersionsFile: filepath.Join(ch.State, "doc_versions.json"),
		Machine:           c.Machine, Tools: c.Tools, Grammar: g, Journal: log, ToolState: c.ToolState,
		BinaryVersion: version.Version, // read by the takeover
		// `odea file` / `odea attachment` (300 s: 100 MB at most).
		Download: func(ch string, session int64) (*api.File, error) {
			return c.Download(ch, 300*time.Second, session, operations.MaxAttachment)
		},
		DownloadWithAlias: func(alias, ch string, session int64) (*api.File, error) {
			return c.DownloadWithAlias(alias, ch, 300*time.Second, session, operations.MaxAttachment)
		},
		// `odea write --file` / `odea doc --file` / `odea attach`, same timeout (300 s: 100 MB at most).
		Deposit: func(ch string, bytesList []byte, session int64) (any, error) {
			return c.Deposit(ch, bytesList, operations.RepositoryType, 300*time.Second, session)
		},
		DepositWithAlias: func(alias, ch string, bytesList []byte, session int64) (any, error) {
			return c.DepositWithAlias(alias, ch, bytesList, operations.RepositoryType, 300*time.Second, session)
		},
	}
}

// wireToolsToConnector: what the tools take from the connector (trust, approval, declaration).
func wireToolsToConnector(c *connector.Connector, accueil *delivery.Welcome) {
	// The trust of a folder (cursor-agent --trust) comes from the roots
	// confirmed in Odea, nothing else. And the repository must be approved
	// in Odea — ticked, or under a trusted root (claude-code,
	// cursor-agent): otherwise neither spawn nor trust.
	for _, o := range c.Tools {
		if j, ok := o.(contract.TrustByConnector); ok {
			j.WireTrust(c.TrustForLaunch)
		}
		if j, ok := o.(contract.RepositoryApproval); ok {
			j.WireApproval(c.ApprovedForLaunch)
		}
	}
	// The sessions no hook declares (cursor-agent -p) are declared by the
	// connector itself, which spawned them.
	for _, o := range c.Tools {
		if d, ok := o.(contract.DeclaredByConnector); ok {
			d.WireDeclaration(accueil.DeclareLaunched)
		}
		// The short welcome sheet, when the first prompt overflows.
		if f, ok := o.(contract.WelcomeSheetByConnector); ok {
			f.WireWelcomeSheet(accueil.ReadWelcomeSheet)
		}
	}
}

// registerCoreSignals: the hook shim signals and the incident handler.
func registerCoreSignals(service *operations.Service, c *connector.Connector, deliverer *delivery.Deliverer, accueil *delivery.Welcome, log func(string)) {
	unsub := &delivery.Unsubscription{Call: accueil.Call, Deliverer: deliverer, Welcome: accueil, Journal: log,
		Sessions:   func() ([]*pyjson.Object, error) { return service.Sessions(operations.SessionsRereadS) },
		Identifier: service.Identifier}
	service.Signals = map[string]operations.Signal{
		contract.SignalStart:    signalOf(accueil.Start),
		contract.SignalEndCheck: signalOf(accueil.EndCheck),
		contract.SignalOff:      unsub.Off,
		"incident":              incidentSignalHandler(),
		operations.UsageSignal:  service.CountUnreadable,
	}
	hostname, _ := os.Hostname()
	incidents.SetDefault(incidents.New(c.URL, c.Token, hostname))
}

// registerDrainSignals: the turns in flight and the suspension of delivery, for `odea update`.
func registerDrainSignals(service *operations.Service, c *connector.Connector, deliverer *delivery.Deliverer, log func(string)) {
	// The tools' turns in flight, which `odea update` (another process)
	// waits for before restarting the service. The drain does not
	// wait for itself — when the signal carries the update in progress
	// ({"update": version, "hints": …}), the calling session is designated as
	// in the rest of the CLI (the ancestry of the socket peer, its
	// variables) and its turn is removed from the returned list. Only the
	// transitions of the drain are said in the log: the next incident reads
	// at a glance.
	drain := &drainSet{}
	service.Signals[turnsInFlightSignal] = func(sig any, pid int, aPID bool) (*pyjson.Object, error) {
		version, hints := drainSignal(sig)
		turns := turnsInFlight(c.Tools)
		excluded := false
		if version != "" {
			turns, excluded = update.WithoutTurnOf(turns, callingSession(service, pid, aPID, hints))
		}
		drain.noteDown(version, turns, excluded, log)
		l := fmt.Sprintf("%d turn(s) in flight", len(turns))
		if excluded {
			l += " (that of the command excluded)"
		}
		list := []any{}
		for _, t := range turns {
			list = append(list, t)
		}
		return pyjson.O("code", grammar.OK, "output", l, "turns", list), nil
	}
	// The drain of a redeployment — suspend then lift delivery at the
	// request of `odea update` (another process), around the wait
	// for the turns in flight: no new turn starts. The reason passed by the
	// command says who sets the suspension; the suspension carries a
	// deadline, the explicit lift remains.
	service.Signals[suspendDeliverySignal] = func(sig any, _ int, _ bool) (*pyjson.Object, error) {
		if deliverer == nil {
			return pyjson.O("code", grammar.OK, "output", "no delivery on this service"), nil
		}
		reason := "update asked at the socket"
		if s, ok := sig.(map[string]any); ok {
			if r := pyjson.Str(s["reason"]); r != "" {
				reason = r
			}
		}
		deliverer.Suspend(reason)
		return pyjson.O("code", grammar.OK, "output", "delivery suspended"), nil
	}
	service.Signals[liftDeliverySignal] = func(any, int, bool) (*pyjson.Object, error) {
		if deliverer != nil {
			deliverer.Lift()
		}
		return pyjson.O("code", grammar.OK, "output", "delivery resumed"), nil
	}
}

// registerToolSignals: the tools as the service sees them, and the signals specific to a tool.
func registerToolSignals(service *operations.Service, c *connector.Connector, log func(string)) {
	// The tools as the SERVICE sees them (paths, spawn and terminate
	// capabilities), for `odea state` and the final check of `agora
	// install`. And the files of the old Odea from its last detection
	// (`odea state`, without doing a new one).
	service.Signals[connector.ToolSignal] = func(any, int, bool) (*pyjson.Object, error) {
		view := c.ToolsView()
		return pyjson.O("code", grammar.OK, "output", fmt.Sprintf("%d tool(s)", len(view)), "tools", view,
			"stale", c.StaleView()), nil
	}
	// Extra signals specific to a tool (ZCode: "zcode_depot"): generic
	// iteration, no tool name here.
	for _, o := range c.Tools {
		if s, ok := o.(contract.ExtraSignals); ok {
			for name, f := range s.Signals(c, c.Tools) {
				service.Signals[name] = operations.Signal(f)
			}
		}
	}
	// On Windows, stop at the request of a newer version (its takeover, or
	// `odea update`), never of an equal or older version. Elsewhere,
	// the service manager stops the instance in place itself: no signal.
	if runtime.GOOS == "windows" {
		service.Signals[stopSignal] = shutdownSignal(c, log)
	}
}

// serveLocal: the permissions the tools wait for, then the local socket; returns the server.
func serveLocal(service *operations.Service, c *connector.Connector, g *grammar.Grammar, longOnes map[string]local.LongCommand, ch state.Paths, errConf error, log func(string)) *local.Server {
	// The permission a tool is waiting for, declared to Odea by the
	// service; the hook shim waits for the human's answer
	// (internal/connector/permissions.go). The session: that of the hook
	// shim's ancestry.
	permissions := &connector.Permissions{
		Call: func(m, ch string, body any, d time.Duration) (any, error) { return c.Call(m, ch, body, d, 0) },
		Identifier: func(pid int, aPID bool) (int64, string, error) {
			id, err := service.Identifier(pid, aPID, nil, "")
			if err != nil {
				return 0, "", err
			}
			return id.SessionID, id.AgentType, nil
		},
		Journal: log, Protocol: g.Protocol}
	longOnes[connector.PermissionSignal] = permissions.Long()
	srv := &local.Server{Address: serviceAddress(), Machine: c.Machine, Handle: service.Handle, Journal: log,
		MaxRequest: g.Limits.MaxRequest, Protocol: g.Protocol, LongSlots: longOnes}
	if err := srv.Start(); err != nil {
		log(fmt.Sprintf("local socket not started: %v", err))
	} else {
		go markReady(c, ch, errConf == nil, log)
	}
	return srv
}

// resumeDelivery: re-adopts the surviving turns, resumes the sessions, starts delivery.
func resumeDelivery(c *connector.Connector, deliverer *delivery.Deliverer, log func(string)) {
	// Readopt the surviving cursor-agent turns before the deliverer judges
	// their pulse (a first turn without session_id would be detached).
	for _, o := range c.Tools {
		if r, ok := o.(contract.ResumesTurns); ok {
			r.ResumeTurns()
		}
	}
	if deliverer != nil {
		resumedList := deliverer.Resume()
		l := ""
		if len(resumedList) > 0 {
			var s []string
			for _, r := range resumedList {
				s = append(s, fmt.Sprint(r))
			}
			l = " (" + strings.Join(s, ", ") + ")"
		}
		log(fmt.Sprintf("delivery: %d session(s) resumed%s", len(resumedList), l))
		deliverer.Start()
	}
}

// startServiceLoops: the background loops of the service.
func startServiceLoops(c *connector.Connector, ch state.Paths, shut func(), log func(string), deliverer *delivery.Deliverer, accueil *delivery.Welcome) {
	go accueil.Loop()
	go c.AccountsLoop()
	go c.RotationLoop()     // the machine's token is renewed
	go c.ConnectionsLoop()  // the connection state of the tools, at each heartbeat
	go c.ReconnectionLoop() // Reconnect from the "For You" card
	if c.Metrics != nil {
		go c.SessionsLoop()
	}
	if !config.Read().NoUpdate {
		go c.RestartLoop()
		go updateLoop(c, ch, shut, log, deliverer)
	}
}

// signalOf: a hook shim signal (`accueil.Start`), in the
// format of the operations.
func signalOf(f func(any, int, bool) *pyjson.Object) operations.Signal {
	return func(sig any, pid int, aPID bool) (*pyjson.Object, error) { return f(sig, pid, aPID), nil }
}

func incidentSignalHandler() operations.Signal {
	return func(sig any, _ int, _ bool) (*pyjson.Object, error) {
		obj := pyjson.Obj(sig)
		if obj != nil {
			inc := incidents.Incident{
				Kind:        pyjson.Str(obj.Get("kind")),
				Severity:    pyjson.Str(obj.Get("severity")),
				SessionCode: pyjson.Str(obj.Get("session_code")),
				Agent:       pyjson.Str(obj.Get("agent")),
				Tool:        pyjson.Str(obj.Get("tool")),
				Message:     pyjson.Str(obj.Get("message")),
			}
			if rawDetails := pyjson.Obj(obj.Get("details")); rawDetails != nil {
				details := make(map[string]any, len(rawDetails.Keys()))
				for _, k := range rawDetails.Keys() {
					details[k] = rawDetails.Get(k)
				}
				inc.Details = details
			}
			incidents.Report(inc)
		}
		return pyjson.O("code", grammar.OK, "output", "ok"), nil
	}
}

// quietOutage follows `quiet_outage_s`: ODEA_QUIET_OUTAGE_S, otherwise 300
// s.
func quietOutage() float64 {
	raw := config.Read().QuietOutageS
	if raw == "" {
		return delivery.QuietOutageS
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return delivery.QuietOutageS
	}
	return math.Max(0, f)
}

// serviceDelivery: the deliverer (nil if "livraison": false), the
// reception and the watches of the service. The state of the served sessions
// is ~/.odea/etat/livraisons.json (0600), messaging tokens included (on
// disk, purged when the session dies).
func serviceDelivery(c *connector.Connector, conf *pyjson.Object, log func(string)) (*delivery.Deliverer, *delivery.Welcome, *delivery.Watches) {
	call := func(m, ch string, body any, d time.Duration, s int64) (any, error) {
		return c.AgentCall(delivery.Agent, m, ch, body, d, s)
	}
	watches := &delivery.Watches{}
	var l *delivery.Deliverer
	if b, ok := conf.Get("livraison").(bool); ok && !b {
		log("delivery disabled (\"livraison\": false): no push, sessions read their threads")
	} else {
		l = delivery.NewDeliverer(call, c.Tools, c.Machine)
		l.ToolState, l.Journal, l.QuietOutageS, l.WatchUp = c.ToolState, log, quietOutage(), watches.Up
		l.OnActivity = c.WakeSessions
		if ch, err := state.Here(); err == nil {
			l.File, l.KeepTokens = ch.Deliveries, true
		}
	}
	a := delivery.NewWelcome(call, c.Machine, l)
	a.Tools = c.Tools
	a.Project = c.DeclaredProjectRoot
	a.ToolState, a.Journal, a.URL = c.ToolState, log, c.URL
	a.OnDeclaration = func() { c.WakeSessions(true) }
	// The mode of the spawn, for the "Permissions" line of a session born
	// from an action whose hook shim did not see the mode.
	a.LaunchPermission = c.LaunchPermission
	// The welcome sheet served to each session goes to Odea (`agora fiche
	// --servie`).
	a.PushServed = true
	if exe, err := os.Executable(); err == nil {
		a.Binary = exe
	} else {
		a.Binary = "odea"
	}
	return l, a, watches
}
