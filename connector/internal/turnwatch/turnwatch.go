// Package turnwatch follows the error output of a running turn, for the tools
// that report a refusal there and then keep waiting.
package turnwatch

import (
	"bytes"
	"io"
	"os"
	"time"
)

// maxRead bounds one reading; the rest is read the next time.
const maxRead = 256 << 10

// Verdict is what an adapter makes of one line.
type Verdict int

const (
	// Ignore: nothing to do with the fate of the turn.
	Ignore Verdict = iota
	// Stop: the turn cannot succeed.
	Stop
	// Refused: a refusal the tool may get past by itself, such as a short rate
	// limit.
	Refused
)

// Patience: how long refusals may keep coming, without the turn writing
// anything, before it is given up.
const Patience = 2 * time.Minute

// Watch reads the lines appended to Path and asks the adapter about each one.
type Watch struct {
	Path string
	// Match says what a line means for the turn, and why.
	Match func(line string) (reason string, verdict Verdict)

	offset int64
	rest   []byte
	// the first refusal of the current series, and what the turn had written then.
	refusedSince time.Time
	written      int64
}

// Next reads what was logged since the last call; written is the size of the
// turn's output. It returns the reason of the line that dooms the turn.
func (w *Watch) Next(written int64, now time.Time) (string, bool) {
	if written > w.written {
		w.refusedSince = time.Time{}
	}
	f, err := os.Open(w.Path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.NewSectionReader(f, w.offset, maxRead))
	if err != nil {
		return "", false
	}
	w.offset += int64(len(data))
	lines := bytes.Split(append(w.rest, data...), []byte("\n"))
	// The last piece is not finished; a line longer than a reading is dropped.
	w.rest = lines[len(lines)-1]
	if len(w.rest) > maxRead {
		w.rest = nil
	}
	for _, l := range lines[:len(lines)-1] {
		reason, verdict := w.Match(string(l))
		switch {
		case verdict == Stop:
			return reason, true
		case verdict != Refused:
		case w.refusedSince.IsZero():
			w.refusedSince, w.written = now, written
		case now.Sub(w.refusedSince) >= Patience:
			return reason, true
		}
	}
	return "", false
}
