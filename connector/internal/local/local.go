// Package local is the client of the service socket: the `agora` command,
// the hook shim and the watch send a request to it and read the answer.
//
// The protocol (taken from the original Python client): an AF_UNIX socket,
// the framing of `multiprocessing.connection` (length on 4 big-endian signed
// bytes, then the body; -1 then 8 bytes beyond 2 GiB), a UTF-8 JSON body,
// without an authentication handshake. The peer is recognized by the service
// (SO_PEERCRED): nothing else to send than the request.
package local

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// Platform is the Python's `sys.platform`, for identical messages.
func Platform() string { return machine.Platform() }

// Unreachable: the socket does not answer. The reason, without secret, in
// the same words as the Python (`ConnecteurInjoignable`).
type Unreachable struct{ Reason string }

func (e *Unreachable) Error() string { return e.Reason }

// Response is the connector's response: `{v, code, output, notes, ...}`. The
// fields are decoded with UseNumber; the rest is kept as is.
type Response map[string]any

// Output is the text to print.
func (r Response) Output() string { s, _ := r["output"].(string); return s }

// Notes: the connector's notes (on error output).
func (r Response) Notes() []any { n, _ := r["notes"].([]any); return n }

// Code follows the Python's `main()`: an integer from 0 to 127, otherwise
// REFUSAL (1). A Python boolean is an integer (True → 1).
func (r Response) Code(refusal int) int {
	switch c := r["code"].(type) {
	case bool:
		if c {
			return 1
		}
		return 0
	case json.Number:
		if n, err := strconv.ParseInt(string(c), 10, 64); err == nil && n >= 0 && n < 128 {
			return int(n)
		}
	}
	return refusal
}

// Limits of the protocol (agora_commandes.py).
type Limits struct {
	MaxReply int
	Timeout  time.Duration
}

// pyErrorName returns the `type(e).__name__` of the exception Python would
// raise.
func pyErrorName(m contract.Machine, err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if n := m.SystemErrorName(uintptr(errno)); n != "" {
			return n
		}
		switch errno {
		case syscall.ECONNREFUSED:
			return "ConnectionRefusedError"
		case syscall.ENOENT:
			return "FileNotFoundError"
		case syscall.EACCES, syscall.EPERM:
			return "PermissionError"
		case syscall.ECONNRESET:
			return "ConnectionResetError"
		case syscall.EPIPE:
			return "BrokenPipeError"
		case syscall.ETIMEDOUT:
			return "TimeoutError"
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "EOFError"
	}
	return "OSError"
}

// Send sends a request to the connector and returns its response. Error:
// always *Unreachable. `m`: the machine, to name a system error as Python
// would (SystemErrorName).
func Send(m contract.Machine, address string, query any, lim Limits) (Response, error) {
	if address == "" {
		return nil, &Unreachable{"local socket not supported under " + Platform()}
	}
	if _, err := os.Stat(address); err != nil {
		return nil, &Unreachable{"no socket " + address}
	}
	conn, err := net.DialTimeout("unix", address, 10*time.Second)
	if err != nil {
		return nil, &Unreachable{pyErrorName(m, err) + " on " + address}
	}
	defer conn.Close()
	body, err := encode(query)
	if err != nil {
		return nil, &Unreachable{"exchange interrupted (TypeError)"}
	}
	if err := writeFrame(conn, body); err != nil {
		return nil, &Unreachable{"exchange interrupted (" + pyErrorName(m, err) + ")"}
	}
	_ = conn.SetReadDeadline(time.Now().Add(lim.Timeout))
	raw, err := readFrame(conn, lim.MaxReply, func() { _ = conn.SetReadDeadline(time.Time{}) })
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, &Unreachable{fmt.Sprintf("no answer in %.0f s", lim.Timeout.Seconds())}
		}
		var ec *frameError
		if errors.As(err, &ec) {
			return nil, &Unreachable{"exchange interrupted (" + ec.name + ")"}
		}
		return nil, &Unreachable{"exchange interrupted (" + pyErrorName(m, err) + ")"}
	}
	return decodeResponse(raw)
}

// decodeResponse checks the response as the Python does: a JSON object whose
// `output` is a text.
func decodeResponse(raw []byte) (Response, error) {
	if !validUTF8(raw) {
		return nil, &Unreachable{"exchange interrupted (UnicodeDecodeError)"}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil || d.More() {
		return nil, &Unreachable{"exchange interrupted (JSONDecodeError)"}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, &Unreachable{"unreadable answer of the connector"}
	}
	m = fromOlderResponse(m)
	if _, ok := m["output"].(string); !ok {
		return nil, &Unreachable{"unreadable answer of the connector"}
	}
	return Response(m), nil
}

// encode: UTF-8 JSON, without HTML escaping (the Python:
// ensure_ascii=False).
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// writeFrame: `Connection.send_bytes`.
func writeFrame(w io.Writer, body []byte) error {
	var head []byte
	if len(body) > 0x7fffffff {
		head = make([]byte, 12)
		binary.BigEndian.PutUint32(head, 0xffffffff) // -1
		binary.BigEndian.PutUint64(head[4:], uint64(len(body)))
	} else {
		head = make([]byte, 4)
		binary.BigEndian.PutUint32(head, uint32(len(body)))
	}
	_, err := w.Write(append(head, body...))
	return err
}

type frameError struct{ name string }

func (e *frameError) Error() string { return e.name }

// readFrame: `Connection.recv_bytes(max)`. `afterHead` is called once the
// length is read (the Python only waits for the answer with `poll`, then
// reads the body without a timeout).
func readFrame(r io.Reader, max int, afterHead func()) ([]byte, error) {
	head := make([]byte, 4)
	if err := readAll(r, head); err != nil {
		return nil, err
	}
	size := int64(int32(binary.BigEndian.Uint32(head)))
	if size == -1 {
		large := make([]byte, 8)
		if err := readAll(r, large); err != nil {
			return nil, err
		}
		size = int64(binary.BigEndian.Uint64(large))
	}
	if afterHead != nil {
		afterHead()
	}
	if size < 0 || (max > 0 && size > int64(max)) {
		return nil, &frameError{"OSError"} // "bad message length"
	}
	body := make([]byte, size)
	if err := readAll(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

// readAll follows `_recv`: nothing read at all → EOFError; end in the
// middle → OSError ("got end of file during message").
func readAll(r io.Reader, b []byte) error {
	n, err := io.ReadFull(r, b)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, io.EOF) && n == 0:
		return &frameError{"EOFError"}
	case errors.Is(err, io.ErrUnexpectedEOF):
		return &frameError{"OSError"}
	}
	return err
}

func validUTF8(b []byte) bool { return utf8.Valid(b) }

// PyErrorName: the `type(e).__name__` of the exception Python would raise
// for this system error.
func PyErrorName(m contract.Machine, err error) string { return pyErrorName(m, err) }

// Hold: sends a long request (the `wait` watch) and returns the
// connection, held open. The service only answers to refuse; otherwise the
// connection stays silent until one of the two closes it. Error:
// *Unreachable.
func Hold(m contract.Machine, address string, query any) (net.Conn, error) {
	if address == "" {
		return nil, &Unreachable{"local socket not supported under " + Platform()}
	}
	if _, err := os.Stat(address); err != nil {
		return nil, &Unreachable{"no socket " + address}
	}
	conn, err := net.DialTimeout("unix", address, 10*time.Second)
	if err != nil {
		return nil, &Unreachable{pyErrorName(m, err) + " on " + address}
	}
	body, err := encode(query)
	if err == nil {
		err = writeFrame(conn, body)
	}
	if err != nil {
		conn.Close()
		return nil, &Unreachable{"exchange interrupted (" + pyErrorName(m, err) + ")"}
	}
	return conn, nil
}

// ReadResponse: the response of a held request (blocking). Error: the
// connection closed or unreadable (*Unreachable).
func ReadResponse(m contract.Machine, conn net.Conn, max int) (Response, error) {
	raw, err := readFrame(conn, max, nil)
	if err != nil {
		var ec *frameError
		if errors.As(err, &ec) {
			return nil, &Unreachable{"exchange interrupted (" + ec.name + ")"}
		}
		return nil, &Unreachable{"exchange interrupted (" + pyErrorName(m, err) + ")"}
	}
	return decodeResponse(raw)
}

// ServiceAddress: the socket of the Go service, `~/.agora/run/agora.sock`
// (the path comes from `etat`, it is not built here). `home`: the home
// directory.
func ServiceAddress(m contract.Machine, home string) string { return state.For(home, m.Name()).Socket }

// CommandAddress: the socket targeted by the `agora` command, the hook shim
// and the watch: `socket` (AGORA_SOCKET, read by the caller through
// `config.Read()`, with no `os.Getenv` here), otherwise that of the Go
// service. `home`: the caller's HOME (a documented exception: read nowhere
// else than by the caller itself).
func CommandAddress(m contract.Machine, socket, home string) string {
	if socket != "" {
		return socket
	}
	if home == "" || !m.ReliableHomeVariable() { // Windows: %USERPROFILE%, never a Git Bash HOME
		home, _ = os.UserHomeDir()
	}
	return ServiceAddress(m, home)
}

// Exists: os.path.exists.
func Exists(p string) bool { _, err := os.Stat(p); return err == nil }
