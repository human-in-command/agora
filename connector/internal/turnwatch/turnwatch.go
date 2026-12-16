// Package turnwatch follows the error output of a running turn, for the tools
// that report a refusal there and then keep waiting.
package turnwatch

import (
	"bytes"
	"io"
	"os"
)

// maxRead bounds one reading; the rest is read the next time.
const maxRead = 256 << 10

// Watch reads the lines appended to Path and asks the adapter about each one.
type Watch struct {
	Path string
	// Match says whether a line means the turn cannot succeed, and why.
	Match func(line string) (reason string, stop bool)

	offset int64
	rest   []byte
}

// Next reads what was written since the last call. It returns the reason of
// the first line that matches.
func (w *Watch) Next() (string, bool) {
	f, err := os.Open(w.Path)
	if err != nil {
		return "", false
	}
	defer f.Close()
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
		if reason, stop := w.Match(string(l)); stop {
			return reason, true
		}
	}
	return "", false
}
