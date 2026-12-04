package codex

// The small WebSocket framing (RFC 6455) the Codex daemon speaks on its Unix
// socket: HTTP "Upgrade" handshake, masked text frames from the client, unmasked
// frames from the server. Nothing else is needed for the daemon's JSON-RPC
// protocol (one text frame per message, measured on 0.167.2: header
// `x-codex-websocket-max-unfragmented-message-bytes` at 16 MiB); fragmentation is
// still read (continuation frames), a ping gets its pong, a close ends the
// connection.

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// maxMessage: the largest accepted frame (the daemon announces 16 MiB).
const maxMessage = 32 << 20

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// The opcodes used.
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinaire      = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// errClosed: the daemon closed the connection (close frame or end of stream).
var errClosed = errors.New("Codex daemon connection closed")

// wsConn: a client WebSocket connection. Writes are serialized (mu); a single
// goroutine reads.
type wsConn struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

// wsKey: the expected Sec-WebSocket-Accept value for `cle`.
func wsKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// openWS: the handshake on an already established connection (the daemon's
// Unix socket). `delai` bounds the handshake alone.
func openWS(c net.Conn, timeout time.Duration) (*wsConn, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(b[:])
	_ = c.SetDeadline(time.Now().Add(timeout))
	defer c.SetDeadline(time.Time{})
	req := "GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(c, req); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(c, 64<<10)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		return nil, fmt.Errorf("WebSocket handshake: %v", err)
	}
	if resp.Body != nil {
		resp.Body.Close()
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return nil, fmt.Errorf("WebSocket handshake refused (HTTP %d)", resp.StatusCode)
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") || resp.Header.Get("Sec-WebSocket-Accept") != wsKey(key) {
		return nil, errors.New("WebSocket handshake: invalid response")
	}
	return &wsConn{c: c, r: r}, nil
}

// writeFrame: a final, masked frame (client → server).
func (w *wsConn) writeFrame(op byte, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	n := len(payload)
	head := make([]byte, 0, 14)
	head = append(head, 0x80|op)
	switch {
	case n < 126:
		head = append(head, 0x80|byte(n))
	case n < 1<<16:
		head = append(head, 0x80|126, byte(n>>8), byte(n))
	default:
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(n))
		head = append(append(head, 0x80|127), l[:]...)
	}
	head = append(head, mask[:]...)
	body := make([]byte, n)
	for i := 0; i < n; i++ {
		body[i] = payload[i] ^ mask[i%4]
	}
	_ = w.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	defer w.c.SetWriteDeadline(time.Time{})
	_, err := w.c.Write(append(head, body...))
	return err
}

// Send: a text message.
func (w *wsConn) Send(text []byte) error { return w.writeFrame(opText, text) }

// readFrame: a frame (fin, op, unmasked payload).
func (w *wsConn) readFrame() (bool, byte, []byte, error) {
	var t [2]byte
	if _, err := io.ReadFull(w.r, t[:]); err != nil {
		return false, 0, nil, err
	}
	end, op := t[0]&0x80 != 0, t[0]&0x0f
	mask := t[1]&0x80 != 0
	n := uint64(t[1] & 0x7f)
	switch n {
	case 126:
		var l [2]byte
		if _, err := io.ReadFull(w.r, l[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(l[:]))
	case 127:
		var l [8]byte
		if _, err := io.ReadFull(w.r, l[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(l[:])
	}
	if n > maxMessage {
		return false, 0, nil, fmt.Errorf("frame of %d bytes: exceeds limit", n)
	}
	var m [4]byte
	if mask {
		if _, err := io.ReadFull(w.r, m[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(w.r, payload); err != nil {
		return false, 0, nil, err
	}
	if mask {
		for i := range payload {
			payload[i] ^= m[i%4]
		}
	}
	return end, op, payload, nil
}

// Read: the next text (or binary) message, fragments reassembled; answers
// pings; errClosed on close.
func (w *wsConn) Read() ([]byte, error) {
	var msg []byte
	inProgress := false
	for {
		end, op, payload, err := w.readFrame()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, errClosed
			}
			return nil, err
		}
		switch op {
		case opPing:
			_ = w.writeFrame(opPong, payload)
			continue
		case opPong:
			continue
		case opClose:
			_ = w.writeFrame(opClose, nil)
			return nil, errClosed
		case opText, opBinaire:
			msg, inProgress = append([]byte(nil), payload...), !end
		case opContinuation:
			if !inProgress {
				return nil, errors.New("trame de continuation inattendue")
			}
			msg = append(msg, payload...)
			inProgress = !end
		default:
			return nil, fmt.Errorf("unknown WebSocket opcode (%d)", op)
		}
		if len(msg) > maxMessage {
			return nil, errors.New("message exceeds limit")
		}
		if !inProgress {
			return msg, nil
		}
	}
}

// Close: closes the connection (without waiting for the server's response).
func (w *wsConn) Close() error {
	_ = w.writeFrame(opClose, nil)
	return w.c.Close()
}
