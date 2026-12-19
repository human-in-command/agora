package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

type fixedAuthClock struct{ now time.Time }

func (c fixedAuthClock) Now() time.Time { return c.now }

func TestResolveActorCookieWithoutInterfaceHeaderTellsToReload(t *testing.T) {
	t.Parallel()

	svc := NewAuthService(nil, nil, nil, nil, nil, fixedAuthClock{now: time.Unix(1_700_000_000, 0)})
	creds := NewAuthCredentials("", "", "cookie-value", false, "", "", "")

	_, err := svc.ResolveActor(context.Background(), creds)

	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if ref.Status != http.StatusForbidden || ref.Code != apiv3.CodeInterfaceHeaderMiss {
		t.Fatalf("status/code changed: %d %s", ref.Status, ref.Code)
	}
	if strings.Contains(ref.Why, "X-Odea-Interface") || strings.Contains(ref.WhatToDo, "X-Odea-Interface") {
		t.Fatalf("the header name must stay out of the visible text: %q / %q", ref.Why, ref.WhatToDo)
	}
	if !strings.Contains(ref.Why, "older than the server") || !strings.Contains(strings.ToLower(ref.WhatToDo), "reload") {
		t.Fatalf("want an older-page reason and a reload hint: %q / %q", ref.Why, ref.WhatToDo)
	}
	if ref.Details["required_header"] != "X-Odea-Interface: 1" {
		t.Fatalf("header name missing from details: %v", ref.Details)
	}
}
