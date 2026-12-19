# Observability: Logs, Metrics and Health

What the server logs and measures, and what must never appear there.

- **Structured logging**: Use stdlib `log/slog` with JSON output in production and text output in local dev. Attach `request_id`, `actor_kind`, `actor_id`, and `thread_id` (when applicable) as structured attributes — never interpolate untrusted input into the log message string.
- **Secret redaction**: Never log tokens, hashes of short codes, bearer headers, passkey assertions, or `secret_plaintexts` content. Wrap sensitive strings in a redacted type (`RedactedString`) whose `LogValue()` returns `"[REDACTED]"`.
- **Metrics (`/metrics`)**: Expose Prometheus-compatible metrics on an internal bind address (or operator-protected endpoint):
  - HTTP request rate, latency histograms, and status classes by route pattern (never raw path with IDs, to avoid cardinality explosion).
  - `pgxpool` connection stats (`acquired`, `idle`, `wait_duration`).
  - `EventBus` publish/receive counts and subscriber lag.
  - Background worker ticks (wakeup fires, handoff timeouts, ephemeral sweeps).
- **Health endpoints**:
  - `GET /healthz`: liveness (process up).
  - `GET /readyz`: readiness (PostgreSQL ping + `EventBus`/`EphemeralStore` reachable).
