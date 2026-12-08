package app

import (
	"context"
	"testing"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type sessionRefStubRepo struct {
	ports.SessionRepository
	byCode map[string]domain.SessionDetail
	byID   map[int64]domain.SessionDetail
}

func (r *sessionRefStubRepo) GetSessionByCode(_ context.Context, code string) (domain.SessionDetail, error) {
	if s, ok := r.byCode[code]; ok {
		return s, nil
	}
	return domain.SessionDetail{}, domain.ErrNotFound
}

func (r *sessionRefStubRepo) GetSessionByID(_ context.Context, id int64) (domain.SessionDetail, error) {
	if s, ok := r.byID[id]; ok {
		return s, nil
	}
	return domain.SessionDetail{}, domain.ErrNotFound
}

func TestResolveSessionRefCodeBeforeID(t *testing.T) {
	t.Parallel()

	sNumericCode := domain.SessionDetail{Session: domain.Session{ID: 7, Code: "23456"}}
	sCollisionID := domain.SessionDetail{Session: domain.Session{ID: 23456, Code: "ab9cd"}}
	sOther := domain.SessionDetail{Session: domain.Session{ID: 42, Code: "xy34z"}}

	svc := NewAuthService(nil, nil, nil, &sessionRefStubRepo{
		byCode: map[string]domain.SessionDetail{
			"23456": sNumericCode,
			"ab9cd": sCollisionID,
			"xy34z": sOther,
		},
		byID: map[int64]domain.SessionDetail{
			7:     sNumericCode,
			23456: sCollisionID,
			42:    sOther,
		},
	}, nil, nil)

	ctx := context.Background()

	// All-digit 5-character code must resolve by code even when a session with that numeric ID also exists.
	got, err := svc.resolveSessionRef(ctx, "23456")
	if err != nil {
		t.Fatalf("resolveSessionRef(23456): %v", err)
	}
	if got.ID != 7 || got.Code != "23456" {
		t.Fatalf("resolveSessionRef(23456) = (%d, %q), want (7, 23456)", got.ID, got.Code)
	}

	// Plain numeric session ID without a matching code falls back to GetSessionByID.
	got, err = svc.resolveSessionRef(ctx, "42")
	if err != nil {
		t.Fatalf("resolveSessionRef(42): %v", err)
	}
	if got.ID != 42 || got.Code != "xy34z" {
		t.Fatalf("resolveSessionRef(42) = (%d, %q), want (42, xy34z)", got.ID, got.Code)
	}

	// Unknown numeric ref returns 401 unknown_session.
	if _, err := svc.resolveSessionRef(ctx, "99999"); err == nil {
		t.Fatal("expected error for unknown numeric ref")
	} else if status, env := domain.ToErrorResponse(err); status != 401 || env.Error != apiv3.CodeUnknownSession {
		t.Fatalf("unknown numeric ref: status=%d code=%s, want 401/unknown_session", status, env.Error)
	}

	// Unknown non-numeric code returns 401 unknown_session.
	if _, err := svc.resolveSessionRef(ctx, "zzzzz"); err == nil {
		t.Fatal("expected error for unknown code")
	} else if status, env := domain.ToErrorResponse(err); status != 401 || env.Error != apiv3.CodeUnknownSession {
		t.Fatalf("unknown code: status=%d code=%s, want 401/unknown_session", status, env.Error)
	}
}
