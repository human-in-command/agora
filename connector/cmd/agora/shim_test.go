package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/grammar"
	"agora/connector/internal/incidents"
	"agora/connector/internal/machine"
)

type shimRoundTripFunc func(*http.Request) (*http.Response, error)

func (f shimRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A hook runner reads exit code 2 as "block the tool". An event or a shape this
// binary does not know must warn on the error output and exit 0.
func TestRunShimUnknownEventNeverBlocks(t *testing.T) {
	cases := [][]string{
		{"claude", "no-such-event"},
		{"no-such-tool", "pre-tool"},
		{"claude"},
		{"claude", "pre-tool", "extra"},
		{},
	}
	for _, argv := range cases {
		var out, errs bytes.Buffer
		code := runShim(machine.LocalePath(), argv, strings.NewReader("{}"), &out, &errs)
		if code != grammar.OK {
			t.Errorf("%v: exit %d, want %d", argv, code, grammar.OK)
		}
		if !strings.Contains(errs.String(), "hook not blocked") {
			t.Errorf("%v: no warning on stderr: %q", argv, errs.String())
		}
		if out.Len() != 0 {
			t.Errorf("%v: unexpected stdout %q", argv, out.String())
		}
	}
}

func TestRunShimReportsIncidentOnUnknownEvent(t *testing.T) {
	prev := incidents.Default()
	defer incidents.SetDefault(prev)

	gotCh := make(chan incidents.Incident, 2)
	rep := incidents.New("https://agora.example.test", func() string { return "tok" }, "box-1")
	rep.HTTP = &http.Client{
		Transport: shimRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(req.Body)
			var inc incidents.Incident
			_ = json.Unmarshal(raw, &inc)
			gotCh <- inc
			return &http.Response{
				StatusCode: http.StatusCreated,
				Body:       io.NopCloser(strings.NewReader(`{"accepted":1}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	incidents.SetDefault(rep)

	var out, errs bytes.Buffer
	code := runShim(machine.LocalePath(), []string{"claude", "no-such-event"}, strings.NewReader("{}"), &out, &errs)
	if code != grammar.OK {
		t.Fatalf("exit = %d, want 0 (never 2)", code)
	}
	select {
	case inc := <-gotCh:
		if inc.Kind != incidents.KindShimError {
			t.Errorf("incident kind = %q, want %q", inc.Kind, incidents.KindShimError)
		}
		if inc.Tool != "claude" {
			t.Errorf("incident tool = %q, want claude", inc.Tool)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected shim_error incident to be reported")
	}
}
