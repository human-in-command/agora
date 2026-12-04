package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// Uploading an attachment (`agora joindre`), without a server (fake
// transport, the one used for downloading).

func TestDeposit(t *testing.T) {
	f := &fakeFile{statut: 201, body: `{"message": {"id": 7740}, "piece": {"id": 13, "nom": "a.png"}}`,
		headers: http.Header{"Content-Type": {"application/json"}}}
	c := New("http://agora.invalid:7820", "jeton-de-test")
	c.Http = &http.Client{Transport: f}
	c.Ordered = true
	r, err := c.Deposit("/v2/threads/88/pieces?nom=a.png", "61", []byte("\x89PNG-octets"), "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	if p := pyjson.Obj(pyjson.Obj(r).Get("piece")); p == nil || pyjson.Str(p.Get("id")) != "13" {
		t.Errorf("%v", r)
	}
	v := f.seen
	body, _ := io.ReadAll(v.Body)
	if v.Method != "POST" || v.URL.String() != "http://agora.invalid:7820/v2/threads/88/pieces?nom=a.png" ||
		string(body) != "\x89PNG-octets" || v.ContentLength != int64(len("\x89PNG-octets")) {
		t.Errorf("%s %s %q %d", v.Method, v.URL, body, v.ContentLength)
	}
	h := v.Header
	if h.Get("X-Agora-Token") != "jeton-de-test" || h.Get("X-Agora-Session") != "61" ||
		h.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("%v", h)
	}
}

func TestDepositRefusal(t *testing.T) {
	f := &fakeFile{statut: 413, body: `{"error": "piece_trop_grosse", "why": "10 Mo", "what_to_do": "réduire"}`,
		headers: http.Header{"Content-Type": {"application/json"}}}
	c := New("http://agora.invalid:7820", "jeton-de-test")
	c.Http = &http.Client{Transport: f}
	c.Ordered = true
	_, err := c.Deposit("/v2/threads/88/pieces", "61", []byte("x"), "application/octet-stream")
	var r *Refusal
	if !errors.As(err, &r) || r.ErrorName != "piece_trop_grosse" || strings.Contains(err.Error(), "jeton") {
		t.Errorf("%v", err)
	}
}
