package local

// The server of the local socket (formerly `agora_local.ServeurLocal`,
// ported as is): a Unix socket (folder 0700, socket 0600), the peer's uid
// checked (SO_PEERCRED), at most Concurrency commands served at once, one
// thread (goroutine) per command. The handling of a request is injected
// (`Handler`): the operations live in their package.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// Server settings (agora_local.py).
const (
	Concurrency  = 8
	RequestWaitS = 10 * time.Second
)

// Handler: a decoded request (nil if unreadable), the peer's pid (aPID
// false: unknown) → the response `{v, code, output, notes, …}`. Does not
// panic.
type Handler func(req any, pid int, aPID bool) *pyjson.Object

// LongCommand: a request that holds its connection (the `attendre` watch): it is
// served outside the Concurrency limit, and returns the response to write
// (nil: nothing, the connection is closed). `c`: the connection, to know
// when the caller leaves.
type LongCommand func(req map[string]any, pid int, aPID bool, c net.Conn) *pyjson.Object

// Server: the connector's local socket.
type Server struct {
	Address    string
	Machine    contract.Machine
	Handle     Handler
	Journal    func(string)
	MaxRequest int
	Protocol   int
	// LongSlots: by command name, the requests that hold their connection.
	LongSlots map[string]LongCommand

	listener net.Listener
	places   chan struct{}
	mu       sync.Mutex
}

// PrepareDir follows `preparer_dossier`: the socket's folder, created
// as 0700 if missing; refused if it belongs to another user, or is open and
// cannot be fixed. "": ready.
func PrepareDir(address string, m contract.Machine) string {
	d := filepath.Dir(address)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return fmt.Sprintf("cannot create directory %s (%s)", d, pyErrorName(m, err))
	}
	st, err := os.Stat(d)
	if err != nil {
		return fmt.Sprintf("cannot access directory %s (%s)", d, pyErrorName(m, err))
	}
	if ownerOf(st) != os.Getuid() {
		return "directory " + d + " is owned by another user"
	}
	if m.ACLProtection() {
		// No POSIX permissions: the "user only" ACL.
		if machine.ProtectedFolder(d) != "" {
			if err := machine.ProtectDir(d); err != nil {
				return "directory " + d + ": cannot set user-only ACL (" + err.Error() + ")"
			}
		}
		return ""
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(d, 0o700); err != nil {
			return "directory " + d + " is accessible to group or others and cannot be fixed"
		}
	}
	return ""
}

// Start: prepares the folder, removes a socket left by a stopped
// connector, listens, sets 0600, and serves in a goroutine.
func (s *Server) Start() error {
	if s.Address == "" {
		return errors.New("local socket not supported on " + Platform())
	}
	if p := PrepareDir(s.Address, s.Machine); p != "" {
		return errors.New(p)
	}
	if st, err := os.Lstat(s.Address); err == nil && st.Mode()&fs.ModeSocket != 0 {
		_ = os.Remove(s.Address)
	}
	l, err := s.Machine.ListenLocal(s.Address)
	if err != nil {
		return err
	}
	if !s.Machine.ACLProtection() { // on Windows, the ACL inherited from the folder
		if err := os.Chmod(s.Address, 0o600); err != nil {
			l.Close()
			return err
		}
	}
	s.listener = l
	s.places = make(chan struct{}, Concurrency)
	go s.loop()
	s.journal(fmt.Sprintf("socket locale : %s (commande agora, protocole %d)", s.Address, s.Protocol))
	return nil
}

// Stop: closes the listener.
func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		_ = s.listener.Close()
		s.listener = nil
	}
}

func (s *Server) journal(m string) {
	if s.Journal != nil {
		s.Journal(m)
	}
}

func (s *Server) loop() {
	for {
		s.mu.Lock()
		l := s.listener
		s.mu.Unlock()
		if l == nil {
			return
		}
		c, err := l.Accept()
		if err != nil {
			s.mu.Lock()
			done := s.listener == nil
			s.mu.Unlock()
			if done {
				return
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		select {
		case s.places <- struct{}{}:
			go s.serve(c)
		default:
			go s.busy(c)
		}
	}
}

func (s *Server) busy(c net.Conn) {
	defer c.Close()
	rep := pyjson.O("v", s.Protocol, "code", 1, "notes", []any{},
		"output", fmt.Sprintf("refusal busy: %d commands in progress → retry in a few seconds", Concurrency))
	// The request is not read yet: an older caller must be able to read this too.
	rep.Set("sortie", rep.Get("output"))
	_ = writeFrame(c, []byte(pyjson.Dumps(rep, -1)))
}

func (s *Server) serve(c net.Conn) {
	place := true
	defer func() {
		c.Close()
		if place {
			<-s.places
		}
	}()
	pid, uid, err := s.Machine.Peer(c)
	aPID := err == nil && pid > 0
	if err == nil && uid != os.Getuid() {
		s.journal(fmt.Sprintf("local socket: peer from another user (uid %d), refused", uid))
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(RequestWaitS))
	raw, err := readFrame(c, s.MaxRequest, func() { _ = c.SetReadDeadline(time.Time{}) })
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return // `conn.poll(ATTENTE_REQUETE_S)` false: nothing
		}
		var ec *frameError
		name := pyErrorName(s.Machine, err)
		if errors.As(err, &ec) {
			name = ec.name
		}
		s.journal("local socket: exchange interrupted (" + name + ")")
		return
	}
	var req any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !validUTF8(raw) || d.Decode(&req) != nil || d.More() {
		req = nil
	}
	if !aPID {
		pid = 0
	}
	older := false
	if m, ok := req.(map[string]any); ok {
		req, older = newerRequest(m, s.Protocol)
	}
	answer := func(rep *pyjson.Object) error {
		if older {
			rep = toOlderResponse(rep)
		}
		return writeFrame(c, []byte(pyjson.Dumps(rep, -1)))
	}
	if m, ok := req.(map[string]any); ok && s.LongSlots != nil {
		name, _ := m["command"].(string)
		if f, ok := s.LongSlots[name]; ok && pyjson.Equal(m["v"], int64(s.Protocol)) {
			// Outside the limit: a watch holds its connection for hours.
			place = false
			<-s.places
			_ = c.SetReadDeadline(time.Time{})
			if rep := f(m, pid, aPID, c); rep != nil {
				_ = answer(rep)
			}
			return
		}
	}
	if err := answer(s.Handle(req, pid, aPID)); err != nil {
		s.journal("local socket: exchange interrupted (" + pyErrorName(s.Machine, err) + ")")
	}
}

// StripPy follows `str.strip()`.
func StripPy(s string) string { return stripPy(s) }

// stripPy follows `str.strip()`.
func stripPy(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
}
