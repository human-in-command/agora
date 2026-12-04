// Package httpapi implements the Agora HTTP /api/v3/ transport layer using
// Go's standard library net/http router and middleware chain.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const defaultMaxJSONBytes int64 = 1 << 20 // 1 MiB

// WriteJSON encodes payload as UTF-8 JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	// Best-effort write on the HTTP response stream; connection aborts cannot
	// be recovered after headers are sent.
	_ = enc.Encode(payload)
}

// WriteError translates err into the canonical API v3 JSON error envelope and
// emits a single structured log entry (Warn for 4xx, Error for 5xx).
func WriteError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	status, envelope := domain.ToErrorResponse(err)
	if logger != nil {
		attrs := []any{
			slog.String("request_id", RequestIDFromContext(r.Context())),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", status),
			slog.String("error_code", string(envelope.Error)),
		}
		if actor, ok := ActorFromContext(r.Context()); ok && actor.IsAuthenticated() {
			attrs = append(attrs, slog.String("actor_kind", string(actor.Kind)))
		}
		if status >= http.StatusInternalServerError {
			attrs = append(attrs, slog.String("cause", err.Error()))
			logger.Error("request failed", attrs...)
		} else {
			logger.Warn("request refused", attrs...)
		}
	}
	WriteJSON(w, status, envelope)
}

// DecodeJSON reads and decodes a strict single JSON value from r.Body,
// enforcing maxBytes and rejecting trailing tokens.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = defaultMaxJSONBytes
	}
	if r.Body == nil {
		return nil
	}
	limited := http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return domain.NewRefusal(
				http.StatusRequestEntityTooLarge,
				apiv3.CodeAttachmentTooLarge,
				"Request body exceeds the maximum allowed size.",
				"Send a smaller JSON payload.",
			)
		}
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Request body is not valid JSON.",
			"Send a valid JSON object matching the API contract.",
		).WithCause(err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Request body contains unexpected trailing data.",
			"Send a single valid JSON object.",
		)
	}
	return nil
}

// DisableWriteDeadline clears the per-request HTTP write deadline using
// http.ResponseController so long-poll and SSE handlers can stream indefinitely.
func DisableWriteDeadline(w http.ResponseWriter) error {
	return http.NewResponseController(w).SetWriteDeadline(time.Time{})
}
