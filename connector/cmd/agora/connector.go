package main

// `agora connector`: the machine's service (formerly `agora-connecteur`),
// and `agora state --detect`: what it detects, read only, without Agora.
//
// What a command prints, and what the socket answers to another command
// (`agora update`, the deployment), is in English. The service's own log
// lines (`log`) are the daemon's journal: out of this scope, they stay.

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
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
	"agora/connector/internal/machine"
	"agora/connector/internal/operations"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/reaper"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
	"agora/connector/internal/words"
)

// lockPaths: the single-instance lock of the service.
func lockPaths() []string {
	if c, err := state.Here(); err == nil {
		if err := os.MkdirAll(c.State, 0o700); err == nil {
			return []string{c.Lock}
		}
	}
	return nil
}

// confPath: `--config`, otherwise AGORA_POSTE_CONFIG, otherwise
// ~/.agora/config.json.
func confPath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := config.Read().MachineConfig; v != "" {
		return v
	}
	if c, err := state.Here(); err == nil {
		return c.Config
	}
	return ""
}

// tokenPath: `token_file` of the configuration, otherwise
// AGORA_TOKEN_FILE, otherwise ~/.agora/token (with fallback to legacy ~/.agora/jeton).
func tokenPath(conf *pyjson.Object) string {
	if v := conf.Get("token_file"); pyjson.Truthy(v) {
		return pyjson.Str(v)
	}
	if v := config.Read().TokenFile; v != "" {
		return v
	}
	if c, err := state.Here(); err == nil {
		return c.ExistingToken()
	}
	return ""
}

// serviceAddress: the socket of the Go service, AGORA_SOCKET otherwise
// ~/.agora/run/agora.sock.
func serviceAddress() string {
	if v := config.Read().Socket; v != "" {
		return v
	}
	c, err := state.Here()
	if err != nil {
		return ""
	}
	return c.Socket
}

type connectorOptions struct {
	config                    string
	detect, measureLocal, one bool
	withAgora                 bool
	unknownOne                string
}

func readOptions(argv []string) connectorOptions {
	var o connectorOptions
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--detect" || a == "--detecter":
			o.detect = true
		case a == "--measure-local" || a == "--mesurer-local":
			o.measureLocal = true
		case a == "--once" || a == "--une-fois":
			o.one = true
		case a == "--with-agora" || a == "--avec-agora":
			o.withAgora = true
		case a == "--config" && i+1 < len(argv):
			o.config = argv[i+1]
			i++
		case strings.HasPrefix(a, "--config="):
			o.config = strings.TrimPrefix(a, "--config=")
		default:
			if o.unknownOne == "" {
				o.unknownOne = a
			}
		}
	}
	return o
}

// runStateDetect: `agora state --detect [--measure-local]`, read only,
// without Agora: the JSON of `agora connector --detect`.
func runStateDetect(m contract.Machine, o connectorOptions, output io.Writer) int {
	conf, err := connector.ReadConf(confPath(o.config))
	if err != nil {
		conf = pyjson.New()
	}
	journal := func(m string) {
		fmt.Fprintln(os.Stderr, "agora-connector: "+m)
	}
	if o.withAgora {
		raw, err := os.ReadFile(machine.Expand(tokenPath(conf)))
		if err != nil || strings.TrimSpace(string(raw)) == "" {
			fmt.Fprintln(output, "refusal token: no readable machine token → enroll the machine")
			return grammar.REFUSAL
		}
		c := connector.New(conf, strings.TrimSpace(string(raw)), m, journal)
		d, err := connector.DetectionWithAgora(c)
		if err != nil {
			fmt.Fprintf(output, "refusal agora: %v\n", err)
			return grammar.UNREACHABLE
		}
		fmt.Fprintln(output, pyjson.Dumps(d, 1))
		return 0
	}
	c := connector.New(conf, "", m, journal)
	var d any = connector.LocalDetection(c)
	if o.measureLocal {
		d = pyjson.Obj(d).Get("sessions")
	}
	fmt.Fprintln(output, pyjson.Dumps(d, 1))
	return 0
}

// runConnector: the service (the `main()` of agora-connecteur). Split by
// responsibility (it was a single function of 169 lines): primeConnector
// (configuration, token, lock, detection), runOnce (`--once`)
// and startConnectorService (the socket and the background loops).
func runConnector(m contract.Machine, argv []string, output io.Writer) int {
	o := readOptions(argv)
	if o.unknownOne != "" {
		fmt.Fprintf(output, "usage: agora connector [--config <file>] [--once] [--detect] [--measure-local] (got %s)\n", o.unknownOne)
		return grammar.USAGE
	}
	if o.detect || o.measureLocal {
		return runStateDetect(m, o, output)
	}
	// Before spawning anything, the children already there come from the
	// image before the restart by exec (update); nobody waits for them any
	// more: reaped one by one as they exit, otherwise zombies.
	heirs := reaper.Collect()
	c, conf, locks, ch, errConf, log, code, ok := primeConnector(m, o)
	if !ok {
		return code
	}
	heirs.Reap(log)
	if o.one {
		return runOnce(c, log)
	}
	return startConnectorService(c, conf, locks, ch, errConf, log)
}

// primeConnector: configuration, token, single-instance lock, initial
// detection — the part common to the `--une-fois` and service modes. `ok`
// false: the caller must stop and return `code`, already logged by `log`.
func primeConnector(m contract.Machine, o connectorOptions) (c *connector.Connector, conf *pyjson.Object, locks []contract.Lock, ch state.Paths, errConf error, log func(string), code int, ok bool) {
	log = func(msg string) {
		fmt.Fprintln(os.Stderr, time.Now().Format("2006-01-02T15:04:05")+" agora-connector: "+msg)
	}
	path := confPath(o.config)
	var err error
	conf, err = connector.ReadConf(path)
	if err != nil {
		log(fmt.Sprintf("unreadable configuration (%s): %T", path, err))
		return nil, nil, nil, state.Paths{}, nil, log, grammar.USAGE, false
	}
	raw, err := os.ReadFile(machine.Expand(tokenPath(conf)))
	token := ""
	if err == nil {
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		log("no machine token (token_file): enroll the machine (agora install, or agora enroll)")
		return nil, nil, nil, state.Paths{}, nil, log, grammar.USAGE, false
	}
	// A configured binary that disappeared (nvm changed version), or a tool
	// outside the service's PATH, is looked for at the known locations and
	// rewritten — before the tools read their section of the configuration.
	reparerBinaires(m, path, conf, log)
	c = connector.New(conf, token, m, log)
	if c.URL == "" {
		log("missing Agora address: set \"url\" in ~/.agora/config.json or AGORA_URL")
		return nil, nil, nil, state.Paths{}, nil, log, grammar.USAGE, false
	}
	c.TokenPath = tokenPath(conf)
	c.ConfigFile = path
	ch, _ = state.Here()
	c.HooksOnConfirm = installedBinary(ch)
	// The single-instance lock: ~/.agora/etat/connecteur.lock. Held by an
	// older connector: the takeover (Windows).
	for _, path := range lockPaths() {
		lock, err := c.Machine.Lock(path)
		switch {
		case contract.IsNotSupported(err):
			log(fmt.Sprintf("no single-instance lock: %v", err))
		case err != nil:
			log(fmt.Sprintf("single-instance lock failed (%v): stopping", err))
			return nil, nil, nil, state.Paths{}, nil, log, grammar.USAGE, false
		case lock == nil:
			if v := takeOver(c.Machine, path, ch, !o.one, log); v != nil {
				locks = append(locks, v)
				continue
			}
			return nil, nil, nil, state.Paths{}, nil, log, grammar.USAGE, false
		default:
			locks = append(locks, lock)
		}
	}
	// The startup guard (Windows) counts AFTER the lock.
	afterLock(c.Machine, ch, locks, !o.one, log)
	updateGuard(c.Machine, ch, log)
	for _, l := range connector.IgnoredSettings(conf) {
		log("local configuration: " + l)
	}
	_, errConf = c.ReadConfig()
	if errConf != nil {
		log(fmt.Sprintf("owner choices unreadable for now (%v): everything remains to be confirmed", errConf))
	}
	c.Detect()
	if errConf == nil {
		reparerHooks(c, ch, log)
	}
	var tools []string
	for _, n := range c.ServedTools() {
		tools = append(tools, n+" ("+pyjson.Str(words.Wire(words.Inventory, c.ToolState(n)))+")")
	}
	o2 := "none"
	if len(tools) > 0 {
		o2 = strings.Join(tools, ", ")
	}
	my := "disabled"
	if c.Metrics != nil {
		my = fmt.Sprintf("every %.0f s", *c.Metrics)
	}
	log(fmt.Sprintf("ready (v%s, bundle %s): machine %s; tools %s; session metrics %s; accounts every %.0f s -> %s",
		version.Version, c.Fingerprint, c.Machine.Name(), o2, my, c.QuotasS, c.URL))
	return c, conf, locks, ch, errConf, log, grammar.OK, true
}

// runOnce: `agora connecteur --une-fois`.
func runOnce(c *connector.Connector, log func(string)) int {
	err := func() error {
		c.Reread(true)
		if err := c.Declare(); err != nil {
			return err
		}
		if c.Metrics != nil {
			s, err := c.ReadSessions()
			if err != nil {
				return err
			}
			if err := c.SessionsRound(s, connector.Sent{}); err != nil {
				return err
			}
		}
		return c.PushAccounts()
	}()
	if err != nil {
		log(fmt.Sprintf("Agora: %v", err))
		return grammar.REFUSAL
	}
	log("once: done")
	return grammar.OK
}

// startConnectorService: the local socket, the reception of the hook
// shims, delivery, and the background loops — until the service stops.
func startConnectorService(c *connector.Connector, conf *pyjson.Object, locks []contract.Lock, ch state.Paths, errConf error, log func(string)) int {
	g, err := grammar.Embedded()
	if err != nil {
		log(fmt.Sprintf("grammar: %v", err))
		return grammar.USAGE
	}
	commands := &cmdusage.Collector{Send: func(totals []cmdusage.Total) error {
		list := make([]any, len(totals))
		for i, t := range totals {
			list[i] = pyjson.O("session_id", t.Session, "command", t.Command, "outcome", t.Outcome,
				"error", t.Error, "le_ms", t.LeMS, "uses", t.Uses)
		}
		_, err := c.Call("POST", "/api/v3/connector/usage", pyjson.O("totals", list), 10*time.Second, 0)
		return err
	}}
	usageFile := filepath.Join(ch.State, "command_usage.json")
	commands.Load(usageFile)
	go commands.Loop()
	service := &operations.Service{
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
		// `agora file` / `agora attachment` (300 s: 100 MB at most).
		Download: func(ch string, session int64) (*api.File, error) {
			return c.Download(ch, 300*time.Second, session, operations.MaxAttachment)
		},
		DownloadWithAlias: func(alias, ch string, session int64) (*api.File, error) {
			return c.DownloadWithAlias(alias, ch, 300*time.Second, session, operations.MaxAttachment)
		},
		// `agora write --file` / `agora doc --file` / `agora attach`, same timeout (300 s: 100 MB at most).
		Deposit: func(ch string, bytesList []byte, session int64) (any, error) {
			return c.Deposit(ch, bytesList, operations.RepositoryType, 300*time.Second, session)
		},
		DepositWithAlias: func(alias, ch string, bytesList []byte, session int64) (any, error) {
			return c.DepositWithAlias(alias, ch, bytesList, operations.RepositoryType, 300*time.Second, session)
		},
	}
	// The reception of the hook shims (`demarrer`) and the delivery
	// of messages — the sessions resumed at startup from the state (their
	// cursors are at Agora's). "livraison": false: no push (the sessions are
	// declared, they read their threads).
	deliverer, accueil, watches := serviceDelivery(c, conf, log)
	// `agora welcome` adds the connector's wake-up line for the session, like
	// the hook.
	service.Wakeup = accueil.WakeupOf
	if deliverer != nil {
		// Release (without detaching) the served session when the connector
		// has just reported its termination action — see
		// internal/connector.Connector.AfterTerminate.
		c.AfterTerminate = func(tool, key, why string) { deliverer.DropByKey(tool, key, why) }
	}
	// The trust of a folder (cursor-agent --trust) comes from the roots
	// confirmed in Agora, nothing else. And the repository must be approved
	// in Agora — ticked, or under a trusted root (claude-code,
	// cursor-agent): otherwise neither spawn nor trust.
	for _, o := range c.Tools {
		if j, ok := o.(contract.TrustByConnector); ok {
			j.WireTrust(c.UnderConfirmedRoot)
		}
		if j, ok := o.(contract.RepositoryApproval); ok {
			j.WireApproval(c.RepositoryApproved)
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
	// The tools' turns in flight, which `agora update` (another process)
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
	// request of `agora update` (another process), around the wait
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
	// The tools as the SERVICE sees them (paths, spawn and terminate
	// capabilities), for `agora state` and the final check of `agora
	// install`. And the files of the old Agora from its last detection
	// (`agora state`, without doing a new one).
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
	// `agora update`), never of an equal or older version. Elsewhere,
	// the service manager stops the instance in place itself: no signal.
	if runtime.GOOS == "windows" {
		service.Signals[stopSignal] = shutdownSignal(c, log)
	}
	longOnes := map[string]local.LongCommand{}
	if deliverer != nil {
		longOnes[contract.SignalWait] = watches.Wait(deliverer, g.Protocol)
	}
	// The permission a tool is waiting for, declared to Agora by the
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
	c.Loop()
	return grammar.OK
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

// quietOutage follows `quiet_outage_s`: AGORA_QUIET_OUTAGE_S, otherwise 300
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
// is ~/.agora/etat/livraisons.json (0600), messaging tokens included (on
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
	a.ToolState, a.Journal, a.URL = c.ToolState, log, c.URL
	a.OnDeclaration = func() { c.WakeSessions(true) }
	// The mode of the spawn, for the "Permissions" line of a session born
	// from an action whose hook shim did not see the mode.
	a.LaunchPermission = c.LaunchPermission
	// The welcome sheet served to each session goes to Agora (`agora fiche
	// --servie`).
	a.PushServed = true
	if exe, err := os.Executable(); err == nil {
		a.Binary = exe
	} else {
		a.Binary = "agora"
	}
	return l, a, watches
}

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
// (cmd/agora/handover_windows.go), read by stopPurpose: one place for each,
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

// markReady: socket open and a successful call to Agora → the trial of an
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
		return // a binary outside ~/.agora/bin (trial, compilation) is not replaced
	}
	// The first check and the following ones wait for their time — or the
	// server's wake-up. The keys are read again from ~/.agora/config.json at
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
		if m, err := update.ReadManifest(c.URL, c.Token()); err == nil {
			if target, reason := update.Pick(m, c.MachineName(), update.Read(ch.Update)); target != nil {
				// The restart waits for the end of the turns in flight (at
				// most update.MaxTurnsWait), between the trial and the
				// replacement. The drain — delivery is suspended during the
				// wait: no new turn starts, the turns in flight finish on
				// their own, the wait converges.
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
				} else {
					log(fmt.Sprintf("update: %s installed, restarting on new version", m.Version))
					shut()
					restartAfterUpdate(c.Machine, ch, m.Version, log)
				}
			} else if !strings.HasPrefix(reason, "up to date") {
				log("update: " + reason)
			}
		}
		select {
		case <-wakeup:
			log("update: served version announced by Agora: checking right away")
		case <-time.After(betweenUpdates):
		}
	}
}

// repairHooks: connector.RepairHooks, one log line per repaired tool.
// Only the binary of ~/.agora/bin sets the hooks (like updateGuard): a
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

// installedBinary: whether the running binary is the one of ~/.agora/bin.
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
