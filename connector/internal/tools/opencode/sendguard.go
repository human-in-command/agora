package opencode

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A send in flight and the closing of the turn meet without a lock: before a POST the
// connector writes `<turn>.sending.<id>`, THEN looks whether the turn is closed; the
// helper writes `.closed`, THEN waits for every such file to go. Whichever comes second
// sees the other: a message is either refused (back to the queue) or waited for — never
// posted after the helper's final reading.
const (
	sendFileTTL  = 15 * time.Second // a file older than this is a dead connector's
	sendWaitMax  = 12 * time.Second // longer than a POST (5 s) and its check (5 s)
	sendWaitStep = 100 * time.Millisecond
)

func sendingPath(errs, id string) string {
	serverPath, _ := turnFiles(errs)
	return strings.TrimSuffix(serverPath, ".server") + ".sending." + id
}

func sentPath(errs, id string) string {
	serverPath, _ := turnFiles(errs)
	return strings.TrimSuffix(serverPath, ".server") + ".sent." + id
}

// anySend (after the closing marker): whether a message was posted, or is being posted, to the turn.
func anySend(serverPath string) bool {
	base := strings.TrimSuffix(serverPath, ".server")
	for _, kind := range []string{".sending.*", ".sent.*"} {
		if files, _ := filepath.Glob(base + kind); len(files) > 0 {
			return true
		}
	}
	return false
}

// beginSend: false when the turn is closed (nothing was posted); else the returned
// function ends the send.
func beginSend(errs, id string) (func(), bool) {
	if errs == "" {
		return func() {}, true
	}
	p := sendingPath(errs, id)
	if os.WriteFile(p, []byte("1"), 0o600) != nil {
		return nil, false
	}
	if turnIsClosed(errs) {
		_ = os.Remove(p)
		return nil, false
	}
	// The marker becomes `.sent.<id>`: this turn had a message posted (the helper reads the
	// session at its end only then).
	return func() { _ = os.Rename(p, sentPath(errs, id)) }, true
}

// sendsInFlight: live `.sending.*` files of the turn whose server file is `serverPath`.
func sendsInFlight(serverPath string, now time.Time) bool {
	files, _ := filepath.Glob(strings.TrimSuffix(serverPath, ".server") + ".sending.*")
	live := false
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		if now.Sub(st.ModTime()) > sendFileTTL {
			_ = os.Remove(f)
			continue
		}
		live = true
	}
	return live
}

// waitSendsLanded: after the closing marker — a short pause, then every send in flight.
func waitSendsLanded(serverPath string, quiet time.Duration, stop <-chan struct{}) {
	if serverPath == "" {
		return
	}
	if quiet == 0 {
		quiet = drainQuiet
	}
	end := time.Now().Add(sendWaitMax)
	select {
	case <-stop:
		return
	case <-time.After(quiet):
	}
	for sendsInFlight(serverPath, time.Now()) && time.Now().Before(end) {
		select {
		case <-stop:
			return
		case <-time.After(sendWaitStep):
		}
	}
}

// removeSendMarkers: the markers of the sends of a turn, once it is over (a connector that
// died mid-send leaves one).
func removeSendMarkers(serverPath string) {
	for _, kind := range []string{".sending.*", ".sent.*"} {
		files, _ := filepath.Glob(strings.TrimSuffix(serverPath, ".server") + kind)
		for _, f := range files {
			_ = os.Remove(f)
		}
	}
}

// firstSent: the smallest message id of the turn's sends ("" when none) — the final
// reading goes back at least that far.
func firstSent(serverPath string) string {
	base := strings.TrimSuffix(serverPath, ".server")
	first := ""
	for _, kind := range []string{".sending.", ".sent."} {
		files, _ := filepath.Glob(base + kind + "*")
		for _, f := range files {
			id := strings.TrimPrefix(f, base+kind)
			if !strings.HasPrefix(id, "msg_") {
				continue // a badly named file must not leave the floor empty
			}
			if first == "" || id < first {
				first = id
			}
		}
	}
	return first
}
