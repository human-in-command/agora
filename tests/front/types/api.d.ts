/*
 * Odea — api.d.ts: TypeScript contracts of the v3 UI JSON API, for the zero-bundler JSDoc
 * typecheck (tsconfig.check.json). Types live here, outside web/, so the shipped front
 * stays plain ES modules with no build step. Field names and nullability follow
 * server/api/openapi.v3.yaml and the handlers_ui*.go JSON encoders; when the server
 * contract changes, these types change in the same commit.
 */

declare global {
  // Minimal WHATWG/Node.js URLSearchParams surface used by pure query builders — declared
  // here so tsconfig stays ES2022-only and `document`/`window` never type-check in web/.
  class URLSearchParams {
    constructor(init?: Record<string, string> | string);
    set(name: string, value: string): void;
    toString(): string;
  }
}

/** How an account is billed, as reported by the server for accounts and sessions. */
export type BillingTier = 'free' | 'paid' | 'local';

/** Canonical reasons a quota measure cannot be read (mirrors shared/apiv3/quota_read.go). */
export type QuotaReadCode =
  | 'unmeasured'
  | 'no_endpoint'
  | 'no_recent_rate_limit'
  | 'no_machine'
  | 'rate_limited'
  | 'auth_failed'
  | 'read_failed';

/** Whether and why an account's quota is unreadable (`quota_readable` of /ui/quotas). */
export interface QuotaReadable {
  state: 'yes' | 'no';
  code?: QuotaReadCode | null;
  reason?: string | null;
}

/** One machine reading an account's quotas, as listed under `machines` in /ui/quotas. */
export interface QuotaMachine {
  id?: number | null;
  name?: string | null;
  seen_at?: string | null;
  error_code?: string | null;
  error?: string | null;
}

/** One quota window measure of an account (`quotas` rows of /ui/quotas). */
export interface QuotaWindow {
  scope: string;
  window: string;
  utilization: number | null;
  used: number | null;
  limit: number | null;
  unit: string;
  measured_at: string | null;
  resets_at: string | null;
}

/** One tool account of GET /api/v3/ui/quotas (`tool_accounts` rows). */
export interface QuotaAccount {
  id: number;
  provider: string;
  label: string | null;
  billing_tier: BillingTier;
  primary_scope: string | null;
  suspended?: boolean;
  manual_only?: boolean;
  quota_readable: QuotaReadable | null;
  machines: QuotaMachine[];
  quotas: QuotaWindow[];
}

/** Token and request counters of a session, on the Usage screen. */
export interface UISessionUsage {
  input: number | null;
  output: number | null;
  cache_read: number | null;
  cache_write: number | null;
  tokens: number | null;
  requests: number | null;
}

/** Live context gauge of a session, when a measure reached it. */
export interface UISessionMetrics {
  context_used: number | null;
  context_max: number | null;
  context_nature: string;
  in_turn: boolean | null;
  state: string;
  reason: string;
}

/** One live session row of GET /api/v3/ui/sessions. */
export interface UISessionRow {
  id: number;
  code: string;
  role: string | null;
  machine: string;
  repo: string | null;
  tool: string;
  model: string | null;
  billing_tier: BillingTier | null;
  provider: string | null;
  account_label: string | null;
  usage: UISessionUsage | null;
  metrics: UISessionMetrics | null;
  started_at: string;
  last_seen_at: string;
  ended_at: string | null;
  end_reason: string | null;
}

/** One row of the usage sessions table of GET /api/v3/ui/usage. */
export interface UIUsageSessionRow {
  id: number;
  code: string;
  role: string | null;
  model: string | null;
  billing_tier: BillingTier | null;
  provider: string | null;
  account_label: string | null;
  tokens: number;
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
  context_used: number | null;
  context_max: number | null;
  context_nature: string;
  requests: number;
  messages_total: number;
  open: boolean;
  started_at: string;
  ended_at: string | null;
  /** Share of the account's observed quota delta attributed to this session, when measured. */
  quota_share_pct?: number | null;
  /** Chronological token buckets `[barIndex, input, output, cacheRead, cacheWrite]`. */
  bars?: Array<[number, number, number, number, number]>;
}

/** One per-provider quota delta of the /ui/usage payload (`quota_deltas`). */
export interface QuotaDelta {
  account_id: number;
  provider: string;
  scope?: string;
  window: string;
  delta_pct: number;
  uncertainty_pct: number;
  weighted_total?: number;
}

/** Top-level payload of GET /api/v3/ui/usage (timeline fields for the streamchart). */
export interface UsagePayload {
  sessions: UIUsageSessionRow[];
  quota_deltas: Record<string, QuotaDelta>;
  now: string;
  window: string;
  since: string;
  until: string;
  custom_range: boolean;
  step_s: number;
  bar_count: number;
  measured_since: string | null;
}
