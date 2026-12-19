// Package domain contains pure Odea business types, invariants, and error
// definitions. It depends only on the Go standard library and shared wire
// constants (no I/O, no context.Context, no net/http, no wall clock).
//
// Error handling follows the Single Handling Rule: domain and application
// layers return typed Refusal errors or wrap errors with context using
// fmt.Errorf("...: %w", err) without logging. Transport boundaries translate
// errors once via ToErrorResponse and emit a single structured log entry.
package domain

import (
	"errors"
	"fmt"
	"time"

	"odea/shared/apiv3"
)

// Domain sentinel errors representing abstract failure classes.
// Transport adapters map these to HTTP status codes when no explicit Refusal
// is attached.
var (
	ErrUnauthorized      = errors.New("unauthorized")
	ErrForbidden         = errors.New("forbidden")
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrPreFlightRequired = errors.New("pre-flight confirmation required")
	ErrGone              = errors.New("gone")
	ErrPayloadTooLarge   = errors.New("payload too large")
	ErrInvalidInput      = errors.New("invalid input")
	ErrRateLimited       = errors.New("rate limited")
)

// HTTP status code constants kept as plain integers so package domain never
// imports net/http.
const (
	statusUnauthorized        = 401
	statusForbidden           = 403
	statusNotFound            = 404
	statusConflict            = 409
	statusGone                = 410
	statusPayloadTooLarge     = 413
	statusUnprocessableEntity = 422
	statusTooManyRequests     = 429
	statusInternalServerError = 500
)

// Refusal is a structured domain error that carries everything a client needs
// to understand and act on a rejected operation.
type Refusal struct {
	Status      int
	Code        apiv3.RefusalCode
	Why         string
	WhatToDo    string
	Resource    string
	ID          any
	Fields      []apiv3.FieldProblem
	RetryAfterS int
	Details     map[string]any
	Kind        error
	Cause       error
}

// Error implements the error interface. It includes the canonical refusal code
// and human-readable explanation for internal diagnostics.
func (r *Refusal) Error() string {
	if r == nil {
		return "<nil refusal>"
	}
	if r.Cause != nil {
		return fmt.Sprintf("%s: %s (%v)", r.Code, r.Why, r.Cause)
	}
	return fmt.Sprintf("%s: %s", r.Code, r.Why)
}

// Unwrap exposes both the domain sentinel Kind and any wrapped internal Cause
// so errors.Is and errors.As work across wrapping layers.
func (r *Refusal) Unwrap() []error {
	if r == nil {
		return nil
	}
	var errs []error
	if r.Kind != nil {
		errs = append(errs, r.Kind)
	}
	if r.Cause != nil {
		errs = append(errs, r.Cause)
	}
	return errs
}

// HTTPStatus returns the HTTP status code associated with this refusal.
func (r *Refusal) HTTPStatus() int {
	if r == nil {
		return statusInternalServerError
	}
	if r.Status >= 400 && r.Status <= 599 {
		return r.Status
	}
	if r.Kind != nil {
		return sentinelHTTPStatus(r.Kind)
	}
	return statusInternalServerError
}

// ToResponse converts the refusal into the canonical API v3 ErrorResponse.
// Internal Cause details are intentionally excluded from wire responses.
func (r *Refusal) ToResponse() apiv3.ErrorResponse {
	if r == nil {
		return genericInternalError()
	}
	code := r.Code
	if code == "" {
		code = apiv3.CodeInternalError
	}
	resp := apiv3.NewErrorResponse(code, r.Why, r.WhatToDo)
	if r.Resource != "" || r.ID != nil {
		resp = resp.WithResource(r.Resource, r.ID)
	}
	if len(r.Fields) > 0 {
		resp = resp.WithFields(r.Fields...)
	}
	if r.RetryAfterS > 0 {
		resp.RetryAfterS = r.RetryAfterS
	}
	if len(r.Details) > 0 {
		resp = resp.WithDetails(r.Details)
	}
	return resp
}

// WithResource returns a shallow copy of the refusal annotated with a resource
// kind and identifier.
func (r *Refusal) WithResource(resource string, id any) *Refusal {
	cp := *r
	cp.Resource = resource
	cp.ID = id
	return &cp
}

// WithFields returns a shallow copy of the refusal with field validation
// problems attached.
func (r *Refusal) WithFields(fields ...apiv3.FieldProblem) *Refusal {
	cp := *r
	if len(fields) > 0 {
		cp.Fields = make([]apiv3.FieldProblem, len(fields))
		copy(cp.Fields, fields)
	}
	return &cp
}

// WithCause returns a shallow copy of the refusal wrapping an underlying cause
// for internal logging while keeping wire responses clean.
func (r *Refusal) WithCause(cause error) *Refusal {
	cp := *r
	cp.Cause = cause
	return &cp
}

// WithRetryAfter returns a shallow copy of the refusal annotated with a retry
// delay in seconds (used for 429 rate-limit responses).
func (r *Refusal) WithRetryAfter(seconds int) *Refusal {
	cp := *r
	cp.RetryAfterS = seconds
	return &cp
}

// WithDetails returns a shallow copy of the refusal annotated with structured
// key-value details for wire error responses.
func (r *Refusal) WithDetails(details map[string]any) *Refusal {
	cp := *r
	if len(details) > 0 {
		cp.Details = make(map[string]any, len(details))
		for k, v := range details {
			cp.Details[k] = v
		}
	}
	return &cp
}

// WithDetail returns a shallow copy of the refusal with one structured detail entry.
func (r *Refusal) WithDetail(key string, value any) *Refusal {
	cp := *r
	cp.Details = make(map[string]any, len(r.Details)+1)
	for k, v := range r.Details {
		cp.Details[k] = v
	}
	cp.Details[key] = value
	return &cp
}

// NewRefusal constructs a typed Refusal with an explicit HTTP status code.
func NewRefusal(status int, code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   status,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
	}
}

// Unauthorized builds a 401 Refusal linked to ErrUnauthorized.
func Unauthorized(code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   statusUnauthorized,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrUnauthorized,
	}
}

// Forbidden builds a 403 Refusal linked to ErrForbidden.
func Forbidden(code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   statusForbidden,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrForbidden,
	}
}

// NotFound builds a 404 Refusal linked to ErrNotFound.
func NotFound(code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	if code == "" {
		code = apiv3.CodeNotFound
	}
	return &Refusal{
		Status:   statusNotFound,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrNotFound,
	}
}

// Conflict builds a 409 Refusal linked to ErrConflict.
func Conflict(code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   statusConflict,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrConflict,
	}
}

// PreFlightRequired builds a 409 Refusal linked to ErrPreFlightRequired.
func PreFlightRequired(code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   statusConflict,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrPreFlightRequired,
	}
}

// InvalidInput builds a 422 Refusal linked to ErrInvalidInput.
func InvalidInput(code apiv3.RefusalCode, why, whatToDo string, fields ...apiv3.FieldProblem) *Refusal {
	if code == "" {
		code = apiv3.CodeInvalidField
	}
	r := &Refusal{
		Status:   statusUnprocessableEntity,
		Code:     code,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrInvalidInput,
	}
	if len(fields) > 0 {
		r = r.WithFields(fields...)
	}
	return r
}

// RateLimited builds a 429 Refusal linked to ErrRateLimited.
func RateLimited(why, whatToDo string) *Refusal {
	return &Refusal{
		Status:   statusTooManyRequests,
		Code:     apiv3.CodeTooManyRequests,
		Why:      why,
		WhatToDo: whatToDo,
		Kind:     ErrRateLimited,
	}
}

// HTTPStatusOf maps any error to its HTTP status code by inspecting Refusal
// values first and falling back to domain sentinel errors. Unknown errors map
// to 500.
func HTTPStatusOf(err error) int {
	if err == nil {
		return 200
	}
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.HTTPStatus()
	}
	return sentinelHTTPStatus(err)
}

// ToErrorResponse translates any error at a transport boundary into an HTTP
// status code and canonical API v3 ErrorResponse without leaking internal
// details for unexpected 5xx failures.
func ToErrorResponse(err error) (int, apiv3.ErrorResponse) {
	if err == nil {
		return statusInternalServerError, genericInternalError()
	}
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.HTTPStatus(), refusal.ToResponse()
	}

	switch {
	case errors.Is(err, ErrUnauthorized):
		return statusUnauthorized, apiv3.NewErrorResponse(
			apiv3.CodeAccessDenied,
			"Authentication is required.",
			"Provide a valid credential and retry.",
		)
	case errors.Is(err, ErrForbidden):
		return statusForbidden, apiv3.NewErrorResponse(
			apiv3.CodeAccessDenied,
			"This action is not permitted.",
			"Check your permissions for this resource.",
		)
	case errors.Is(err, ErrNotFound):
		return statusNotFound, apiv3.NewErrorResponse(
			apiv3.CodeNotFound,
			"The requested resource was not found.",
			"Verify the identifier and retry.",
		)
	case errors.Is(err, ErrPreFlightRequired):
		return statusConflict, apiv3.NewErrorResponse(
			apiv3.CodeConfirmationRequired,
			"This action requires explicit confirmation.",
			"Review the pre-flight details and confirm the request.",
		)
	case errors.Is(err, ErrConflict):
		return statusConflict, apiv3.NewErrorResponse(
			apiv3.CodeStaleVersion,
			"The resource state conflicts with this operation.",
			"Reload the current state and retry.",
		)
	case errors.Is(err, ErrGone):
		return statusGone, apiv3.NewErrorResponse(
			apiv3.CodeExpired,
			"The requested resource is no longer available.",
			"Refresh your state; this resource has been removed or expired.",
		)
	case errors.Is(err, ErrPayloadTooLarge):
		return statusPayloadTooLarge, apiv3.NewErrorResponse(
			apiv3.CodeAttachmentTooLarge,
			"The payload exceeds the maximum allowed size.",
			"Reduce the payload size and retry.",
		)
	case errors.Is(err, ErrInvalidInput):
		return statusUnprocessableEntity, apiv3.NewErrorResponse(
			apiv3.CodeInvalidField,
			"One or more input fields are invalid.",
			"Fix the invalid fields and retry.",
		)
	case errors.Is(err, ErrRateLimited):
		return statusTooManyRequests, apiv3.NewErrorResponse(
			apiv3.CodeTooManyRequests,
			"Too many requests in a short period.",
			"Wait briefly before retrying.",
		)
	default:
		return statusInternalServerError, genericInternalError()
	}
}

func sentinelHTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrUnauthorized):
		return statusUnauthorized
	case errors.Is(err, ErrForbidden):
		return statusForbidden
	case errors.Is(err, ErrNotFound):
		return statusNotFound
	case errors.Is(err, ErrPreFlightRequired), errors.Is(err, ErrConflict):
		return statusConflict
	case errors.Is(err, ErrGone):
		return statusGone
	case errors.Is(err, ErrPayloadTooLarge):
		return statusPayloadTooLarge
	case errors.Is(err, ErrInvalidInput):
		return statusUnprocessableEntity
	case errors.Is(err, ErrRateLimited):
		return statusTooManyRequests
	default:
		return statusInternalServerError
	}
}

func genericInternalError() apiv3.ErrorResponse {
	return apiv3.NewErrorResponse(
		apiv3.CodeInternalError,
		"An unexpected internal error occurred.",
		"Retry later or contact an operator if the problem persists.",
	)
}

// StaleBlockVersion returns the 409 Conflict refusal for an optimistic-lock
// version mismatch on a block edit, with the current version metadata.
func StaleBlockVersion(currentVersion int, currentBy string, updatedAt time.Time) *Refusal {
	return Conflict(
		apiv3.CodeStaleVersion,
		"Block version mismatch.",
		"Reload the block and retry with its current version.",
	).WithDetails(map[string]any{
		"current_version": currentVersion,
		"current_by":      currentBy,
		"current_at":      updatedAt.UTC().Format(time.RFC3339Nano),
	})
}
