package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type stubLivenessRepo struct {
	ports.MessagingRepository
	live domain.SessionLiveness
	err  error
}

func (r *stubLivenessRepo) GetSessionLiveness(_ context.Context, _ int64) (domain.SessionLiveness, error) {
	return r.live, r.err
}

type stubLivenessEphemeral struct {
	ports.EphemeralStore
	pres   *ports.SessionPresence
	err    error
	called bool
}

func (e *stubLivenessEphemeral) GetPresence(_ context.Context, _ int64) (*ports.SessionPresence, error) {
	e.called = true
	return e.pres, e.err
}

func TestSessionLivenessEnrichesFromEphemeralStore(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
	wait := now.Add(5 * time.Minute)
	pulse := now.Add(-10 * time.Second)

	repo := &stubLivenessRepo{
		live: domain.SessionLiveness{
			WakeMode:  "push",
			Deliverer: "connector-1",
		},
	}
	eph := &stubLivenessEphemeral{
		pres: &ports.SessionPresence{
			SessionID:    42,
			WaitingUntil: &wait,
			LastPulseAt:  &pulse,
		},
	}
	svc := NewMessagingService(nil, repo, nil, nil, nil)
	svc.SetEphemeralStore(eph)

	got, err := svc.sessionLiveness(ctx, 42)
	if err != nil {
		t.Fatalf("sessionLiveness error = %v, want nil", err)
	}
	if !eph.called {
		t.Fatal("expected EphemeralStore.GetPresence to be called")
	}
	if got.WaitingUntil == nil || !got.WaitingUntil.Equal(wait) {
		t.Fatalf("WaitingUntil = %v, want %v", got.WaitingUntil, wait)
	}
	if got.LastPulseAt == nil || !got.LastPulseAt.Equal(pulse) {
		t.Fatalf("LastPulseAt = %v, want %v", got.LastPulseAt, pulse)
	}
}

func TestSessionLivenessRepoErrorSkipsEphemeralStore(t *testing.T) {
	ctx := context.Background()
	repo := &stubLivenessRepo{err: errors.New("db down")}
	eph := &stubLivenessEphemeral{}
	svc := NewMessagingService(nil, repo, nil, nil, nil)
	svc.SetEphemeralStore(eph)

	if _, err := svc.sessionLiveness(ctx, 42); err == nil {
		t.Fatal("expected error from repo")
	}
	if eph.called {
		t.Fatal("expected EphemeralStore.GetPresence not to be called on repo error")
	}
}

func TestSessionLivenessWithoutEphemeralStore(t *testing.T) {
	ctx := context.Background()
	repo := &stubLivenessRepo{live: domain.SessionLiveness{WakeMode: "poll"}}
	svc := NewMessagingService(nil, repo, nil, nil, nil)

	got, err := svc.sessionLiveness(ctx, 42)
	if err != nil {
		t.Fatalf("sessionLiveness error = %v, want nil", err)
	}
	if got.WakeMode != "poll" || got.WaitingUntil != nil || got.LastPulseAt != nil {
		t.Fatalf("unexpected liveness = %+v", got)
	}
}
