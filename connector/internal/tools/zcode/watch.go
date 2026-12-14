package zcode

// `odea attendre`: the watch of a ZCode session AT REST (formerly `agora-attendre`),
// now local (design §6.2). The service drops the messages into ZCode's native box;
// ZCode collects it on its own during a turn, not at rest. This watch, started BY THE
// SESSION in the background, fills that gap: a message pending for more than
// `--grace` seconds, it takes it (atomic rename to `read/`, like ZCode: only one path
// delivers it), displays it and ends — the end of a background task wakes the
// session.
//
// It holds a connection open on the service socket: as long as it holds it, the
// service says the session is "listening" (no more polling to Odea with the token).
// Service absent: it delivers anyway, and reconnects as soon as it comes back. Only
// one watch per session (lock).
//
// Moved from `cmd/agora/attendre.go`: the idle watch is specific to ZCode;
// `cmd/odea` only keeps the generic dispatch (contract.Watch).

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

const (
	scanWatch  = 2 * time.Second
	watchGrace = 10.0
)

var zcodeSessRe = regexp.MustCompile(`^sess_[A-Za-z0-9._-]+$`)

type watchOptions struct {
	session, mailboxes string
	grace              float64
	sid                int64
}

// restartCommand follows `commande_relance` (V15): the exact command that restarts
// THIS watch.
func restartCommand(binary string, o watchOptions) string {
	cmd := []string{binary, "attendre", "--session", o.session}
	if o.sid != 0 {
		cmd = append(cmd, "--odea-session", strconv.FormatInt(o.sid, 10))
	}
	if o.grace != watchGrace {
		cmd = append(cmd, "--grace", strconv.FormatFloat(o.grace, 'g', 6, 64))
	}
	if o.mailboxes != Mailboxes {
		cmd = append(cmd, "--boites", o.mailboxes)
	}
	return joinPath(cmd)
}

func readWatchOptions(argv []string) (watchOptions, string) {
	o := watchOptions{session: os.Getenv("ZCODE_SESSION_ID"), mailboxes: mailboxesRoot(), grace: watchGrace}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		name, val, with := strings.Cut(a, "=")
		take := func() (string, bool) {
			if with {
				return val, true
			}
			if i+1 < len(argv) {
				i++
				return argv[i], true
			}
			return "", false
		}
		switch name {
		case "--session", "--grace", "--boites", "--odea-session":
			v, ok := take()
			if !ok {
				return o, "argument expected after " + name
			}
			switch name {
			case "--session":
				o.session = v
			case "--boites":
				o.mailboxes = v
			case "--grace":
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return o, "--grace: number expected"
				}
				o.grace = f
			case "--odea-session":
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					return o, "--odea-session: integer expected"
				}
				o.sid = n
			}
		default:
			return o, "unknown option: " + a
		}
	}
	return o, ""
}

// Wait: contract.Watch.
func (z *ZCode) Wait(argv []string, output io.Writer) int {
	for _, a := range argv {
		if a == "-h" || a == "--help" {
			_, _ = fmt.Fprintln(output, "usage: odea attendre --session sess_… [--odea-session N] [--grace 10] [--boites ~/.zcode/mailbox]")
			return 0
		}
	}
	o, err := readWatchOptions(argv)
	if err != "" {
		_, _ = fmt.Fprintf(output, "odea attendre: %s.\n", err)
		return 2
	}
	if !zcodeSessRe.MatchString(o.session) {
		_, _ = fmt.Fprintln(output, "odea attendre: --session sess_… required.")
		return 2
	}
	box := filepath.Join(machine.Expand(o.mailboxes), o.session)
	unread, read := filepath.Join(box, "unread"), filepath.Join(box, "read")
	for _, d := range []string{unread, read} {
		_ = os.MkdirAll(d, 0o700)
	}
	binary, e := os.Executable()
	if e != nil {
		binary = "odea"
	}
	restart := restartCommand(binary, o)
	restartLine := "restart it in the background (run_in_background: true):\n  " + restart
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	go func() {
		s := <-shutdown
		name := map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGHUP: "SIGHUP", os.Interrupt: "SIGINT"}[s]
		_, _ = fmt.Fprintf(output, "odea attendre: watch stopped by signal (%s) — you are no longer reachable while idle: %s\n", name, restartLine)
		os.Exit(0)
	}()
	m := z.machine
	v, errV := m.Lock(filepath.Join(box, ".attendre.lock"))
	if errV != nil {
		_, _ = fmt.Fprintf(output, "odea attendre: lock failed (%v) — %s\n", errV, restartLine)
		return 2
	}
	if v == nil {
		_, _ = fmt.Fprintln(output, "odea attendre: a watch is already running for this session — nothing to do.")
		return 0
	}
	defer v.Release()
	go plug(z.machine, o)
	seenSet := map[string]time.Time{}
	for {
		now := time.Now()
		names := jsonOf(unread)
		nv := map[string]time.Time{}
		ready := false
		for _, n := range names {
			t, ok := seenSet[n]
			if !ok {
				t = now
			}
			nv[n] = t
			if now.Sub(t).Seconds() >= o.grace {
				ready = true
			}
		}
		seenSet = nv
		if ready {
			var taken []map[string]any
			for _, n := range names {
				src := filepath.Join(unread, n)
				d := readEnvelope(src)
				if os.Rename(src, filepath.Join(read, n)) != nil {
					continue // collected by ZCode in the meantime: it is delivered
				}
				if d != nil {
					taken = append(taken, d)
				}
			}
			if len(taken) > 0 {
				_, _ = fmt.Fprintf(output, "Odea — %d message(s) received while the session was idle:\n\n", len(taken))
				for _, d := range taken {
					c, _ := d["content"].(string)
					fmt.Fprintln(output, strings.TrimRightFunc(c, pyjson.PySpace))
					fmt.Fprintln(output)
				}
				fmt.Fprintf(output, "Reply in the relevant thread, then RESTART this watch in the background "+
					"(Bash tool, run_in_background: true) to stay reachable:\n  %s\n", restart)
				return 0
			}
			seenSet = map[string]time.Time{}
		}
		time.Sleep(scanWatch)
	}
}

func jsonOf(d string) []string {
	e, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, x := range e {
		if filepath.Ext(x.Name()) == ".json" {
			out = append(out, x.Name())
		}
	}
	sort.Strings(out)
	return out
}

func readEnvelope(p string) map[string]any {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var d map[string]any
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	return d
}

// plug: hold the connection to the service ("listening"), and reconnect if it
// restarts. Silent: the output of the watch is all the session will see, at its end.
func plug(m contract.Machine, o watchOptions) {
	sig := map[string]any{"key": o.session, "tool": "zcode"}
	if o.sid != 0 {
		sig["session_id"] = o.sid
	}
	for {
		conn, err := local.Hold(m, shim.LocalAddress(m), map[string]any{"v": shim.Protocol(), "command": contract.SignalWait, "signal": sig})
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		_, err = local.ReadResponse(m, conn, 1<<20)
		conn.Close()
		if err == nil {
			time.Sleep(30 * time.Second) // refused (not served yet…): ask again later
		} else {
			time.Sleep(2 * time.Second) // the service has gone: reconnect
		}
	}
}
