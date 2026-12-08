package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReporterSyncSuccessAndTruncation(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		gotToken  string
		gotBody   Incident
	)
	r := New("https://agora.example.test/", func() string { return "agora2-secret" }, "box-1")
	r.HTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			gotMethod = req.Method
			gotPath = req.URL.Path
			gotToken = req.Header.Get("X-Agora-Token")
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &gotBody)
			return &http.Response{
				StatusCode: http.StatusCreated,
				Status:     "201 Created",
				Body:       io.NopCloser(strings.NewReader(`{"accepted":1}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	err := r.ReportSync(context.Background(), Incident{
		Kind:        KindShimError,
		Severity:    SeverityError,
		SessionCode: "rem99",
		Tool:        "claude",
		Message:     strings.Repeat("é", 600),
		Details:     map[string]any{"event": "unknown"},
	})
	if err != nil {
		t.Fatalf("ReportSync() error = %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v3/connector/incidents" {
		t.Errorf("request = %s %s, want POST /api/v3/connector/incidents", gotMethod, gotPath)
	}
	if gotToken != "agora2-secret" {
		t.Errorf("X-Agora-Token = %q, want agora2-secret", gotToken)
	}
	if gotBody.Kind != KindShimError || gotBody.Severity != SeverityError || gotBody.Machine != "box-1" {
		t.Errorf("unexpected body: %+v", gotBody)
	}
	if utf8.RuneCountInString(gotBody.Message) != maxMsgRunes {
		t.Errorf("message rune count = %d, want %d", utf8.RuneCountInString(gotBody.Message), maxMsgRunes)
	}
}

func TestReporterBestEffortNeverBlocksOrPanicsOnFailure(t *testing.T) {
	done := make(chan struct{}, 2)
	r := New("https://agora.example.test", func() string { return "tok" }, "box-1")
	r.Timeout = 100 * time.Millisecond
	r.HTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			defer func() { done <- struct{}{} }()
			return nil, errors.New("network unreachable")
		}),
	}

	// ReportSync surfaces the transport error to direct callers.
	if err := r.ReportSync(context.Background(), Incident{Kind: KindWakeFailure, Message: "failed"}); err == nil {
		t.Fatal("expected ReportSync to return network error")
	}
	<-done

	// Report (async best-effort) returns immediately and swallows the network error.
	r.Report(Incident{Kind: KindWakeFailure, Message: "failed async"})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("async Report did not attempt HTTP call in time")
	}
}

func TestReporterDropsWhenConcurrencyFull(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	r := New("https://agora.example.test", func() string { return "tok" }, "box-1")
	r.sem = make(chan struct{}, 1)
	r.HTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			started <- struct{}{}
			<-gate
			return &http.Response{
				StatusCode: http.StatusCreated,
				Body:       io.NopCloser(strings.NewReader(`{}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	r.Report(Incident{Kind: KindOther, Message: "first"})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first report did not start")
	}
	// Second report must return immediately without blocking while slot is busy.
	r.Report(Incident{Kind: KindOther, Message: "dropped"})
	close(gate)
}
