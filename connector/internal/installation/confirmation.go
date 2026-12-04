// The confirmation: the local page, or the text on the command line.
package installation

import (
	"bufio"
	"io"
	"os"
	"strings"
)

// isTerminal: is this reader a real terminal? Neither a pipe, nor a file,
// nor the null device (which is a "character device" too): the terminal
// system call, portable (Linux, macOS, Windows).
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && f != nil && fileIsTerminal(f)
}

// keyboard: input in text mode is made by the human, at a terminal: standard
// input, if and only if it is one. Never a fallback on the console
// (/dev/tty, CONIN$): under Git Bash standard input is a pipe but a console
// exists, and the command waited for the prompt endlessly. Otherwise, no
// keyboard: standard input is never read for ticking (the human ticks, never
// an agent in a pipe).
func keyboard(e io.Reader) (io.Reader, bool) {
	if isTerminal(e) {
		return e, true
	}
	return nil, false
}

// Message of the refusal outside a terminal.
const outsideTerminalRefusal = "No terminal: cleanup must be confirmed by a human. Run `agora install --review` in a terminal, or open the page; nothing was changed."

// refuseOutsideTerminal: the list, the refusal, a non-zero code; `suite`
// replays the steps that destroy nothing (verification, v1 instructions).
func (in *installation) refuseOutsideTerminal(d *Detection, dc Decisions, tail func()) int {
	in.say("\n%s", List(d, dc))
	if tail != nil {
		tail()
	}
	in.say("%s", outsideTerminalRefusal)
	return Refusal
}

func (in *installation) text(d *Detection, keyboard io.Reader) (Decisions, bool) {
	dc := DefaultDecisions(d)
	reader := bufio.NewReader(keyboard)
	for {
		in.say("\n%s", List(d, dc))
		in.say("Numbers to toggle, \"name <x>\" for the machine name; Enter to confirm, \"q\" to cancel:")
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			return dc, false // end of input without validation
		}
		if strings.TrimSpace(line) == "q" {
			return dc, false
		}
		fresh, done, err := Prompt(d, dc, line)
		if err != nil {
			in.say("  %v", err)
			continue
		}
		if fresh.MachineName != dc.MachineName && d.verify != nil {
			d.Verification = d.verify(fresh.MachineName) // the name checked again
		}
		dc = fresh
		if done {
			return dc, true
		}
	}
}

func (in *installation) page(d *Detection, av *Progress) int {
	p := &Page{Detection: d, Progress: av, Apply: func(dc Decisions, a *Progress) { in.apply(d, dc, a) }}
	l, address, err := p.Listen()
	if err != nil {
		in.say("local page unavailable (%v): rerun with --text", err)
		return Refusal
	}
	in.say("Page d'installation : %s", address)
	in.say("(single-use, valid for at most %s or %s idle; if the browser does not open, paste this URL on this machine)",
		p.Duration, p.Inactivity)
	if err := OpenBrowser(address); err != nil {
		in.say("  %v", err)
	}
	switch p.Serve(l) {
	case OutcomeValidated:
		return av.View().Code
	case OutcomeExpired:
		in.say("Page expired (%s) without confirmation: nothing was changed. Rerun agora install.", p.Duration)
	case OutcomeInactive:
		in.say("Page closed after %s of inactivity: nothing was changed. Rerun agora install.", p.Inactivity)
	default:
		in.say("Local page stopped with an error: nothing was changed. Rerun with --text.")
	}
	return Refusal
}
