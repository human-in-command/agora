package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestInterpret(t *testing.T) {
	v, err := Interpret(200, []byte(`{"id": 35}`))
	if err != nil || v.(map[string]any)["id"].(interface{ String() string }).String() != "35" {
		t.Fatalf("%v %v", v, err)
	}
	if v, err := Interpret(204, nil); v != nil || err != nil {
		t.Errorf("vide : %v %v", v, err)
	}
	var inj *Unreachable
	if _, err := Interpret(200, []byte("<html>")); !errors.As(err, &inj) {
		t.Errorf("html : %v", err)
	}
	var r *Refusal
	_, err = Interpret(409, []byte(`{"error": "non_recus", "why": "des messages", "what_to_do": "lire"}`))
	if !errors.As(err, &r) || r.ErrorName != "non_recus" || r.Error() != "HTTP 409 non_recus : des messages" || r.WhatToDo() != "lire" {
		t.Errorf("%#v", err)
	}
	_, err = Interpret(502, []byte("passerelle"))
	if !errors.As(err, &r) || r.ErrorName != "http_502" || r.Error() != "HTTP 502 http_502 :" {
		t.Errorf("%#v / %q", err, err)
	}
}

type fake struct{ seen *http.Request }

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.seen = r
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok": true}`)), Header: http.Header{}}, nil
}

func TestHeadersWithoutServer(t *testing.T) {
	f := &fake{}
	c := New("http://agora.invalid:7820/", "jeton-de-test")
	c.Http = &http.Client{Transport: f}
	if _, err := c.Do("POST", "/v2/x", map[string]any{"a": "<b>"}, "62"); err != nil {
		t.Fatal(err)
	}
	h := f.seen.Header
	if f.seen.URL.String() != "http://agora.invalid:7820/v2/x" || h.Get("X-Agora-Token") != "jeton-de-test" ||
		h.Get("X-Agora-Session") != "62" || h.Get("Content-Type") != "application/json" || h.Get("User-Agent") != DefaultAgent {
		t.Errorf("%s %v", f.seen.URL, h)
	}
	f.seen = nil
	if _, err := c.Do("GET", "/v2/y", nil, ""); err != nil || f.seen.Header.Get("X-Agora-Session") != "" || f.seen.Header.Get("Content-Type") != "" {
		t.Errorf("%v %v", err, f.seen.Header)
	}
}
