package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Downloading an attachment, without a server (fake transport).

type fakeFile struct {
	statut  int
	body    string
	headers http.Header
	seen    *http.Request
}

func (f *fakeFile) RoundTrip(r *http.Request) (*http.Response, error) {
	f.seen = r
	return &http.Response{StatusCode: f.statut, Body: io.NopCloser(strings.NewReader(f.body)), Header: f.headers}, nil
}

func TestDownload(t *testing.T) {
	f := &fakeFile{statut: 200, body: "\x89PNG-octets", headers: http.Header{
		"Content-Type":        {"image/png"},
		"Content-Disposition": {`inline; filename="capture _cran.png"; filename*=UTF-8''capture%20%C3%A9cran.png`},
	}}
	c := New("http://agora.invalid:7820", "jeton-de-test")
	c.Http = &http.Client{Transport: f}
	x, err := c.Download("/v2/threads/88/pieces/12", "62", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(x.Bytes) != "\x89PNG-octets" || x.Type != "image/png" || x.Name != "capture écran.png" {
		t.Errorf("%+v", x)
	}
	h := f.seen.Header
	if f.seen.Method != "GET" || h.Get("X-Agora-Token") != "jeton-de-test" || h.Get("X-Agora-Session") != "62" {
		t.Errorf("%s %v", f.seen.Method, h)
	}
}

func TestDownloadRefusalAndCap(t *testing.T) {
	f := &fakeFile{statut: 410, body: `{"error": "piece_retiree", "why": "efface", "what_to_do": "redemander"}`,
		headers: http.Header{"Content-Type": {"application/json"}}}
	c := New("http://agora.invalid:7820", "jeton-de-test")
	c.Http = &http.Client{Transport: f}
	_, err := c.Download("/v2/threads/88/pieces/12", "62", 1024)
	var r *Refusal
	if !errors.As(err, &r) || r.ErrorName != "piece_retiree" || r.WhatToDo() != "redemander" {
		t.Errorf("refus : %v", err)
	}
	f.statut, f.body = 200, strings.Repeat("x", 2000)
	_, err = c.Download("/v2/threads/88/pieces/12", "62", 1024)
	if !errors.Is(err, ErrTooLarge) || strings.Contains(err.Error(), "jeton") {
		t.Errorf("plafond : %v", err)
	}
}
