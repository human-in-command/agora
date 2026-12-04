// Package api is Agora's HTTP client (formerly `agora_http.py`): a single
// way to call Agora, with the machine's token in a header (`X-Agora-Token`)
// and, if needed, the session on whose behalf we act (`X-Agora-Session`).
// The token never appears in an error, a log or a returned value.
//
// The client only; it serves the connector. The `agora` command never calls
// it: it goes through the connector's socket.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/pyjson"
)

// DefaultAgent: the default User-Agent.
const DefaultAgent = "agora-connecteur/1"

// Call: what the operations need. In tests, a fake Call, never a server.
type Call interface {
	Do(method, path string, body any, session string) (any, error)
}

// Unreachable: Agora does not answer (or not readably). No secret. `cause`:
// the original network error when there is one, so that `errors.Is(err,
// ErrTimeout)` recognizes it through Unreachable.
type Unreachable struct {
	Reason string
	cause  error
}

func (e *Unreachable) Error() string { return e.Reason }
func (e *Unreachable) Unwrap() error { return e.cause }

// unreachable: the network error of a call → *Unreachable, same text, cause
// kept.
func unreachable(err error) *Unreachable { return &Unreachable{Reason: err.Error(), cause: err} }

// Refusal: Agora answered with an HTTP error (Agora's error body: `error`,
// `why`, `what_to_do`; never the headers).
type Refusal struct {
	Code      int
	Body      map[string]any
	ErrorName string
	// PyBody: the same body, keys in the order received (for `--json`); an
	// empty object if the body is not one.
	PyBody *pyjson.Object
}

// NewRefusal follows `RefusAgora.__init__`.
func NewRefusal(code int, body map[string]any) *Refusal {
	if body == nil {
		body = map[string]any{}
	}
	r := &Refusal{Code: code, Body: body, PyBody: pyjson.New()}
	if e, ok := body["error"]; ok && pyjson.Truthy(e) {
		r.ErrorName = pyjson.Str(e)
	} else {
		r.ErrorName = "http_" + strconv.Itoa(code)
	}
	return r
}

func (r *Refusal) Error() string {
	why, _ := r.Body["why"].(string)
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s : %s", r.Code, r.ErrorName, why))
}

// Why and WhatToDo: the fields of the error body.
func (r *Refusal) Why() string      { s, _ := r.Body["why"].(string); return s }
func (r *Refusal) WhatToDo() string { s, _ := r.Body["what_to_do"].(string); return s }

// Client calls Agora.
type Client struct {
	URL     string
	Token   string
	Agent   string
	Timeout time.Duration
	Http    *http.Client
	// Ordered: responses as pyjson values (ordered objects), as the Python
	// reads them; otherwise maps.
	Ordered bool
	// Alias: when non-empty, sent in the X-Agora-Alias header to track
	// retired command aliases.
	Alias string
}

// New: a client with the Python's default values (15 s).
func New(agoraURL, token string) *Client {
	return &Client{URL: agoraURL, Token: token, Agent: DefaultAgent, Timeout: 15 * time.Second,
		Http: &http.Client{Transport: Transport, CheckRedirect: CheckRedirect}}
}

// Transport: the HTTP transport of all the machine's calls. Go's default one
// speaks HTTP/2 to Agora (behind Caddy) without ever checking that a
// connection is still alive: after a network change (Wi-Fi → tethering), the
// previous connection, dead without having been closed, was reused for every
// call, which timed out — for 19 h on one laptop, until the connector
// restarted. Here, a connection silent for SendPingTimeout gets a PING;
// without an answer within PingTimeout, it is closed and the next call opens
// a new one, with a new resolution. WriteByteTimeout: a write blocked for 15
// s also closes the connection.
var Transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second,
		WriteByteTimeout: 15 * time.Second}
	return t
}()

// CheckRedirect: the redirect guard of the machine's calls. When the
// host changes, Go only removes `Authorization` and `Cookie`: our own
// headers (`X-Agora-Token`, `X-Agora-Session`) would follow the redirect — a
// hostile server or a man in the middle on a clear-text LAN would only need
// a 302 to take the token. Agora never redirects legitimately: any change of
// host is refused; same host, the redirect is followed as before. A caller
// that passes its own client keeps its rule (providers: `cursorUsageClient`
// has its own, even stricter).
func CheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 0 && req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("redirect refused: %s does not redirect to %s",
			via[0].URL.Host, req.URL.Host)
	}
	return nil
}

// Do: a JSON call; returns the decoded body (nil if empty). Errors:
// *Refusal or *Unreachable. Empty `session`: no session header.
func (c *Client) Do(method, path string, body any, session string) (any, error) {
	var data io.Reader
	if body != nil {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if err := e.Encode(body); err != nil {
			return nil, &Unreachable{Reason: "unreadable body (" + fmt.Sprintf("%T", err) + ")"}
		}
		data = &b
	}
	headers := map[string]string{"X-Agora-Token": c.Token}
	if body != nil {
		headers["Content-Type"] = "application/json"
	}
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
		timeout = 15 * time.Second
	}
	statut, raw, err := Request(method, strings.TrimRight(c.URL, "/")+path, data, headers, timeout, c.Http)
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

// InterpretOrdered: like Interpret, as pyjson values (ordered objects,
// the Python's `json.loads`).
func InterpretOrdered(statut int, raw []byte) (any, error) {
	text := strings.ToValidUTF8(string(raw), "\uFFFD")
	if statut >= 400 {
		r, err := Interpret(statut, raw)
		var refusal *Refusal
		if errors.As(err, &refusal) {
			if v, e := pyjson.Load([]byte(text)); e == nil {
				if o := pyjson.Obj(v); o != nil {
					refusal.PyBody = o
				}
			}
		}
		return r, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	v, err := pyjson.Load([]byte(text))
	if err != nil {
		return nil, &Unreachable{Reason: "unreadable response from Agora (expected JSON)"}
	}
	return v, nil
}

// Interpret: the HTTP code and the body → the value, *Refusal or
// *Unreachable.
func Interpret(statut int, raw []byte) (any, error) {
	text := strings.ToValidUTF8(string(raw), "�")
	if statut >= 400 {
		var err map[string]any
		if json.Unmarshal([]byte(text), &err) != nil {
			err = nil
		}
		return nil, NewRefusal(statut, err)
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil, &Unreachable{Reason: "unreadable response from Agora (expected JSON)"}
	}
	return v, nil
}

// Request: the machine's single point of HTTP execution — a request, without
// token or Agora header: `Client.Do` uses it to talk to Agora, and
// `installation.poster`, `fournisseurs.getJSON` and `update.ReadManifest` for
// their own calls (installation code, third-party providers, update
// manifest), each with its own headers and its own reading of the body; a
// single place builds the request, runs it and classifies a network error
// (networkReason). It is not made for downloading a binary (`maj.telecharger`
// writes in streaming, with its own long timeout): outside this scope.
// ErrUnreadableAddress: the address given to Request is not a valid HTTP
// request (never a network error: errors.Is tells it apart without comparing
// text).
var ErrUnreadableAddress = errors.New("unreadable URL")

// `h`: nil for a fresh client on Transport (the usual case); a caller that
// has its own client (`Client.Http`, for example a test transport) passes
// it.
func Request(method, address string, body io.Reader, headers map[string]string, timeout time.Duration, h *http.Client) (statut int, raw []byte, err error) {
	statut, raw, _, err = RequestHeaders(method, address, body, headers, timeout, h)
	return statut, raw, err
}

// RequestHeaders: Request, which also returns the response headers
// (`Retry-After` of a 429). Same point of execution, nothing more: Request
// is its wrapper.
func RequestHeaders(method, address string, body io.Reader, headers map[string]string, timeout time.Duration, h *http.Client) (statut int, raw []byte, respHeaders http.Header, err error) {
	req, err := http.NewRequest(method, address, body)
	if err != nil {
		return 0, nil, nil, ErrUnreadableAddress
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	cl := http.Client{Transport: Transport, CheckRedirect: CheckRedirect}
	if h != nil {
		cl = *h
	}
	cl.Timeout = timeout
	rep, err := cl.Do(req)
	if err != nil {
		return 0, nil, nil, requestError(err)
	}
	defer rep.Body.Close()
	raw, err = io.ReadAll(rep.Body)
	if err != nil {
		return rep.StatusCode, nil, rep.Header, requestError(err)
	}
	return rep.StatusCode, raw, rep.Header, nil
}

// ErrTimeout: sentinel for a network timeout error — same idea as
// ErrUnreadableAddress (before, callers compared the text "TimeoutError" of
// the message). `errors.Is(err, api.ErrTimeout)` spots it, the text of the
// message does not change.
var ErrTimeout = errors.New("network timeout")

// timeoutError: carries the same text as before ("TimeoutError : timed out"),
// recognized by ErrTimeout via Is (errors.Is).
type timeoutError struct{ text string }

func (e *timeoutError) Error() string        { return e.text }
func (e *timeoutError) Is(target error) bool { return target == ErrTimeout }

// requestError: the network error of a failed call, built only once for
// both returns of Request (reading the body included).
func requestError(err error) error {
	text, timeout := networkReason(err)
	if timeout {
		return &timeoutError{text}
	}
	return errors.New(text)
}

// networkReason: the type of the error and its cause, without the URL (which
// could carry a path) or any header. `delai`: a timeout error.
func networkReason(err error) (reason string, timeout bool) {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "TimeoutError : timed out", true
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		return "URLError : " + oe.Err.Error(), false
	}
	return "URLError : " + err.Error(), false
}
