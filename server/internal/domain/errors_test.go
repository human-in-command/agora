package domain

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"agora/shared/apiv3"
)

func TestRefusalWrappingAndResponse(t *testing.T) {
	t.Parallel()

	cause := errors.New("pg: unique constraint violation on threads_pkey")
	base := Conflict(apiv3.CodeThreadClosed, "thread is closed", "Reopen the thread first.").
		WithResource("thread", 42).
		WithCause(cause)

	wrapped := fmt.Errorf("post message in thread 42: %w", base)

	if !errors.Is(wrapped, ErrConflict) {
		t.Fatal("expected wrapped refusal to match ErrConflict")
	}
	if !errors.Is(wrapped, cause) {
		t.Fatal("expected wrapped refusal to match underlying cause")
	}
	if got := HTTPStatusOf(wrapped); got != 409 {
		t.Fatalf("HTTPStatusOf(wrapped) = %d, want 409", got)
	}

	status, resp := ToErrorResponse(wrapped)
	if status != 409 {
		t.Fatalf("status = %d, want 409", status)
	}
	if resp.Error != apiv3.CodeThreadClosed {
		t.Fatalf("resp.Error = %q, want %q", resp.Error, apiv3.CodeThreadClosed)
	}
	if resp.Resource != "thread" || resp.ID != 42 {
		t.Fatalf("unexpected resource/id: %+v", resp)
	}
	if strings.Contains(resp.Why, "unique constraint") || strings.Contains(resp.WhatToDo, "unique constraint") {
		t.Fatalf("internal cause leaked into wire response: %+v", resp)
	}
}

func TestInvalidInputFields(t *testing.T) {
	t.Parallel()

	err := InvalidInput("", "subject too short", "Use at least 3 characters.",
		apiv3.FieldProblem{Name: "subject", Problem: "3 to 200 characters"},
	)

	if !errors.Is(err, ErrInvalidInput) {
		t.Fatal("expected InvalidInput to match ErrInvalidInput")
	}
	status, resp := ToErrorResponse(err)
	if status != 422 {
		t.Fatalf("status = %d, want 422", status)
	}
	if resp.Error != apiv3.CodeInvalidField {
		t.Fatalf("resp.Error = %q, want %q", resp.Error, apiv3.CodeInvalidField)
	}
	if len(resp.Fields) != 1 || resp.Fields[0].Name != "subject" {
		t.Fatalf("unexpected fields: %+v", resp.Fields)
	}
}

func TestSentinelMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   apiv3.RefusalCode
	}{
		{name: "unauthorized", err: fmt.Errorf("auth: %w", ErrUnauthorized), wantStatus: 401, wantCode: apiv3.CodeAccessDenied},
		{name: "forbidden", err: fmt.Errorf("acl: %w", ErrForbidden), wantStatus: 403, wantCode: apiv3.CodeAccessDenied},
		{name: "not found", err: fmt.Errorf("load: %w", ErrNotFound), wantStatus: 404, wantCode: apiv3.CodeNotFound},
		{name: "preflight", err: fmt.Errorf("close: %w", ErrPreFlightRequired), wantStatus: 409, wantCode: apiv3.CodeConfirmationRequired},
		{name: "conflict", err: fmt.Errorf("update: %w", ErrConflict), wantStatus: 409, wantCode: apiv3.CodeStaleVersion},
		{name: "gone", err: fmt.Errorf("blob: %w", ErrGone), wantStatus: 410, wantCode: apiv3.CodeExpired},
		{name: "payload too large", err: fmt.Errorf("upload: %w", ErrPayloadTooLarge), wantStatus: 413, wantCode: apiv3.CodeAttachmentTooLarge},
		{name: "invalid input", err: fmt.Errorf("validate: %w", ErrInvalidInput), wantStatus: 422, wantCode: apiv3.CodeInvalidField},
		{name: "rate limited", err: fmt.Errorf("login: %w", ErrRateLimited), wantStatus: 429, wantCode: apiv3.CodeTooManyRequests},
		{name: "unexpected", err: errors.New("dial tcp: connection refused"), wantStatus: 500, wantCode: apiv3.CodeInternalError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HTTPStatusOf(tc.err); got != tc.wantStatus {
				t.Fatalf("HTTPStatusOf() = %d, want %d", got, tc.wantStatus)
			}
			status, resp := ToErrorResponse(tc.err)
			if status != tc.wantStatus {
				t.Fatalf("ToErrorResponse status = %d, want %d", status, tc.wantStatus)
			}
			if resp.Error != tc.wantCode {
				t.Fatalf("ToErrorResponse code = %q, want %q", resp.Error, tc.wantCode)
			}
			if strings.Contains(resp.Why, "connection refused") {
				t.Fatalf("unexpected error text leaked into wire response: %q", resp.Why)
			}
		})
	}
}
