package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

// File: the bytes of an attachment and what the response headers say
// about it — the type set by Agora and the original name
// (`Content-Disposition`, `filename*` decoded). The name is never a path:
// the caller cleans it before using it.
type File struct {
	Bytes []byte
	Type  string
	Name  string
}

// ErrTooLarge: the response exceeds the cap given to Download.
var ErrTooLarge = errors.New("attachment exceeds connector size limit")

// Download: a binary GET on behalf of the session (empty `session`: no
// session header). The body is read up to `max` bytes; beyond that,
// ErrTooLarge. Errors: *Refusal (Agora's error body), *Unreachable. `Request`
// reads the whole body without a cap: a file goes through here.
func (c *Client) Download(path, session string, max int64) (*File, error) {
	req, err := http.NewRequest("GET", strings.TrimRight(c.URL, "/")+path, nil)
	if err != nil {
		return nil, &Unreachable{Reason: "unreadable Agora URL"}
	}
	req.Header.Set("X-Agora-Token", c.Token)
	if session != "" {
		req.Header.Set("X-Agora-Session", session)
	}
	if c.Alias != "" {
		req.Header.Set("X-Agora-Alias", c.Alias)
	}
	agent := c.Agent
	if agent == "" {
		agent = DefaultAgent
	}
	req.Header.Set("User-Agent", agent)
	cl := http.Client{Transport: Transport, CheckRedirect: CheckRedirect}
	if c.Http != nil {
		cl = *c.Http
	}
	cl.Timeout = c.Timeout
	if cl.Timeout == 0 {
		cl.Timeout = 60 * time.Second
	}
	rep, err := cl.Do(req)
	if err != nil {
		return nil, unreachable(requestError(err))
	}
	defer rep.Body.Close()
	if rep.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(rep.Body, 64*1024))
		_, err := Interpret(rep.StatusCode, raw)
		return nil, err
	}
	bytesRead, err := io.ReadAll(io.LimitReader(rep.Body, max+1))
	if err != nil {
		return nil, unreachable(requestError(err))
	}
	if int64(len(bytesRead)) > max {
		return nil, fmt.Errorf("%w (%d octets au plus)", ErrTooLarge, max)
	}
	typ, _, _ := mime.ParseMediaType(rep.Header.Get("Content-Type"))
	name := ""
	if _, p, err := mime.ParseMediaType(rep.Header.Get("Content-Disposition")); err == nil {
		name = p["filename"] // decoded `filename*` wins, Go files it under this name
	}
	return &File{Bytes: bytesRead, Type: typ, Name: name}, nil
}

// Deposit: a binary POST on behalf of the session (`agora joindre`) — the
// bytes of a file as a raw body, `typ` as Content-Type, the length announced
// (Agora refuses a file that is too big before reading it). Returns the JSON
// response like Do; errors: *Refusal, *Unreachable.
func (c *Client) Deposit(path, session string, bytesRead []byte, typ string) (any, error) {
	headers := map[string]string{"X-Agora-Token": c.Token, "Content-Type": typ}
	if session != "" {
		headers["X-Agora-Session"] = session
	}
	if c.Alias != "" {
		headers["X-Agora-Alias"] = c.Alias
	}
	agent := c.Agent
	if agent == "" {
		agent = DefaultAgent
	}
	headers["User-Agent"] = agent
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	statut, raw, err := Request("POST", strings.TrimRight(c.URL, "/")+path, bytes.NewReader(bytesRead), headers, timeout, c.Http)
	if err != nil {
		if errors.Is(err, ErrUnreadableAddress) {
			return nil, &Unreachable{Reason: "unreadable Agora URL"}
		}
		return nil, unreachable(err)
	}
	if c.Ordered {
		return InterpretOrdered(statut, raw)
	}
	return Interpret(statut, raw)
}
