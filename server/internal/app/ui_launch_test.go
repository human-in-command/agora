package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type stubUILaunchRepo struct {
	ports.UIRepository
	choices       []ports.LaunchInventoryChoice
	choicesErr    error
	suspended     map[string]bool
	suspendedErr  error
	installations []ports.LaunchInstallationRow
	installErr    error
}

var _ ports.UILaunchRepository = (*stubUILaunchRepo)(nil)

func (s *stubUILaunchRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return s.choices, s.choicesErr
}

func (s *stubUILaunchRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return s.suspended, s.suspendedErr
}

func (s *stubUILaunchRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return s.installations, s.installErr
}
func (s *stubUILaunchRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (s *stubUILaunchRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}



func TestGetLaunchOffersSnapshotEmptyInstallations(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	svc := NewUIService(&stubUILaunchRepo{}, ports.NewFakeClock(now), "test")

	snap, err := svc.GetLaunchOffersSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Offers) != 0 {
		t.Fatalf("expected 0 offers, got %d", len(snap.Offers))
	}
}

func TestGetLaunchOffersSnapshotFiltersSuspendedProviders(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	v1 := "1.0.0"
	v2 := "2.0.0"
	v3 := "3.0.0"
	repo := &stubUILaunchRepo{
		suspended: map[string]bool{
			"anthropic": true,
			"custom":    true,
		},
		installations: []ports.LaunchInstallationRow{
			{
				Installation: domain.Installation{ID: 1, MachineID: 10, MachineName: "host-a", Tool: "claude"},
				Version:      &v1,
			},
			{
				Installation:    domain.Installation{ID: 2, MachineID: 10, MachineName: "host-a", Tool: "codex"},
				Version:         &v2,
				AccountProvider: "custom",
			},
			{
				Installation:    domain.Installation{ID: 3, MachineID: 11, MachineName: "host-b", Tool: "codex"},
				Version:         &v3,
				AccountProvider: "openai",
			},
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	snap, err := svc.GetLaunchOffersSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Offers) != 1 {
		t.Fatalf("expected 1 offer after filtering suspended providers, got %d", len(snap.Offers))
	}
	if snap.Offers[0].Installation.ID != 3 || snap.Offers[0].AccountProvider != "openai" {
		t.Fatalf("unexpected surviving offer: %+v", snap.Offers[0])
	}
	if snap.Offers[0].Version == nil || *snap.Offers[0].Version != v3 {
		t.Fatalf("expected version %q, got %v", v3, snap.Offers[0].Version)
	}
}

func TestGetLaunchOffersSnapshotBestEffortChoicesAndErrorPropagation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)

	t.Run("choices error is best-effort", func(t *testing.T) {
		t.Parallel()
		repo := &stubUILaunchRepo{
			choicesErr: errors.New("choices unavailable"),
			installations: []ports.LaunchInstallationRow{
				{Installation: domain.Installation{ID: 42, MachineID: 2, MachineName: "node-1", Tool: "codex"}},
			},
		}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		snap, err := svc.GetLaunchOffersSnapshot(context.Background(), 2)
		if err != nil {
			t.Fatalf("expected nil error on choices failure, got %v", err)
		}
		if len(snap.Choices) != 0 || len(snap.Offers) != 1 {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
	})

	t.Run("suspended error propagates", func(t *testing.T) {
		t.Parallel()
		repo := &stubUILaunchRepo{suspendedErr: errors.New("db down")}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		if _, err := svc.GetLaunchOffersSnapshot(context.Background(), 2); err == nil {
			t.Fatal("expected error when suspended providers query fails")
		}
	})

	t.Run("installations error propagates", func(t *testing.T) {
		t.Parallel()
		repo := &stubUILaunchRepo{installErr: errors.New("db down")}
		svc := NewUIService(repo, ports.NewFakeClock(now), "test")
		if _, err := svc.GetLaunchOffersSnapshot(context.Background(), 2); err == nil {
			t.Fatal("expected error when installations query fails")
		}
	})
}
