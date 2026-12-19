/*
 * Odea — api.d.ts: TypeScript contracts of the v3 UI JSON API, for the zero-bundler JSDoc
 * typecheck (tests/front/tsconfig.check.json). Types live here, outside web/, so the shipped front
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

  // Browser timer used by the reread gate's default timer (change-pure.js) — declared
  // here for the same reason: tsconfig stays ES2022-only, no DOM lib in web/.
  function setTimeout(handler: () => void, timeout?: number): number;

  // Browser monotonic clock used by core-pure.js read timings — same reason.
  const performance: { now(): number };

  // Browser fetch cancellation used by core-pure.js read timeouts — same reason.
  class AbortController {
    constructor();
    signal: { aborted: boolean };
    abort(): void;
  }

  // Browser timer clear used by core-pure.js after a timed read — same reason.
  function clearTimeout(handle?: number | null): void;

  // Byte codecs used by sketch-pure.js hashes — same reason.
  class TextEncoder {
    constructor();
    encode(text: string): Uint8Array;
  }
  class TextDecoder {
    constructor(label?: string);
    decode(bytes: Uint8Array): string;
  }

  // Minimal WHATWG URL surface used by paths-pure.js (`innerPath`) — declared here for
  // the same reason: tsconfig stays ES2022-only, no DOM lib in web/.
  class URL {
    constructor(url: string);
    origin: string;
    pathname: string;
    search: string;
    hash: string;
  }

  // Base64 codecs used by passkeys-pure.js — declared here for the same reason.
  function atob(data: string): string;
  function btoa(data: string): string;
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
  nature?: string | null;
  percent?: number | null;
  value_stale?: boolean;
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
  /** Whether the session's machine reported a working folder. */
  has_folder?: boolean;
  /** The end policy of the session: how "end" behaves on it. */
  end?: { mode: string; via?: string; reason_code?: string } | null;
  /** The handoff in progress or done (buildUISessionHandoff). */
  handoff?: {
    id: number;
    state: string;
    has_note?: boolean;
    trigger?: string;
    reason?: string | null;
    successor?: { name?: string } | null;
    end_mode?: string;
    seen_at?: string | null;
    triggered_context?: number | null;
    triggered_threshold?: number | null;
    feedback?: { state?: string } | null;
  } | null;
  /** The predecessor this session took over. */
  takeover_of?: { id: number; code?: string; name?: string, trigger?: string } | null;
  handle?: string;
  origin?: { agora: boolean } | null;
  hot_effort?: boolean;
  requested_end?: { id: number; state: string; requested_at: string } | null;
  requested_effort?: { id: number; state: string; requested_at: string; level?: string } | null;
  threads?: { open: Array<{ id: number; subject?: string | null; participating: boolean; by_session?: boolean }>; closed: unknown[] } | null;
}

/*
 * The responses of GET /api/v3/ui/usage and GET /api/v3/ui/settings/auto-handoff come from
 * the Go types (api.generated.d.ts, regenerated by odea-webcontract); these names stay for
 * the modules that import them.
 */
type Generated = import('./api.generated.js').Routes;

/** Top-level payload of GET /api/v3/ui/usage. */
export type UsagePayload = Generated['GET /api/v3/ui/usage'];

/** One row of the usage sessions table of GET /api/v3/ui/usage. */
export type UIUsageSessionRow = UsagePayload['sessions'][number];

/** One per-provider quota delta of the /ui/usage payload (`quota_deltas`). */
export type QuotaDelta = import('./api.generated.js').DomainAccountQuotaDelta;

/** Minutes following a pause gap of one range (domain.CacheGapBucket). */
export type CacheGapBucket = import('./api.generated.js').DomainCacheGapBucket;

/** How well one session reused its prompt cache (domain.SessionCacheEfficiency). */
export type SessionCacheEfficiency = import('./api.generated.js').DomainSessionCacheEfficiency;

/** Per-(tool, provider) cache efficiency aggregation (domain.ToolCacheEfficiency). */
export type ToolCacheEfficiency = import('./api.generated.js').DomainToolCacheEfficiency;

/** Warm hibernation operator settings of GET /api/v3/ui/settings/auto-handoff. */
export type WarmHibernateSettings = Generated['GET /api/v3/ui/settings/auto-handoff'];

/** Conduct counters of a rule, an agent or a whole window (`follow_rate` in [0, 1]). */
export interface ConductTotals {
  reminded: number;
  followed: number;
  ignored: number;
  blocked: number;
  follow_rate: number | null;
}

/** One conduct rule over a window (domain.ConductRuleStats). */
export interface ConductRuleStats extends ConductTotals {
  rule: string;
}

/** One agent's conduct over a window (domain.ConductAgentStats). */
export interface ConductAgentStats extends ConductTotals {
  agent_id: number;
  agent_handle: string;
}

/** The conduct report of one window (7 or 30 days). */
export interface ConductWindowReport {
  days: number;
  totals: ConductTotals;
  by_rule: ConductRuleStats[];
  by_agent: ConductAgentStats[];
}

/** The `conduct` block of GET /api/v3/admin/telemetry/functional. */
export interface AdminConductTelemetry {
  window_7d: ConductWindowReport;
  window_30d: ConductWindowReport;
}

/** Command usage counters by outcome: a refusal is neither a failure nor a success. */
export interface CommandUsageTotals {
  uses: number;
  refused: number;
  errors: number;
  failure_rate: number | null;
}

/** One recurring error of a command. */
export interface CommandError {
  error: string;
  uses: number;
}

/** One command over a window; the durations cover the runs that worked. */
export interface CommandStats extends CommandUsageTotals {
  command: string;
  top_errors: CommandError[];
  p50_ms: number | null;
  p95_ms: number | null;
}

/** One agent's command use over a window. */
export interface CommandAgentStats extends CommandUsageTotals {
  agent_id: number;
  agent_handle: string;
}

/** The use of the odea command over a window. */
export interface CommandUsageWindow {
  days: number;
  totals: CommandUsageTotals;
  by_command: CommandStats[];
  by_agent: CommandAgentStats[];
}

/** The `commands` block of GET /api/v3/admin/telemetry/functional. */
export interface AdminCommandsTelemetry {
  window_7d: CommandUsageWindow;
  window_30d: CommandUsageWindow;
}

/** One capability declaration of a connector session or installation (/api/v3/machines). */
export interface CapabilityDeclaration {
  kind?: string | null;
  state?: string | null;
  reason?: string | null;
  reason_code?: string | null;
}

/** One repository of a machine host (/api/v3/machines): approval state and location. */
export interface MachineRepository {
  key?: string | null;
  name?: string | null;
  path?: string | null;
  tools?: string[];
  checked?: boolean;
  ignored?: boolean;
}

/** The choice body of POST /api/v3/ui/machines/choices for a detected inventory item. */
export interface MachineChoiceBody {
  kind: 'tool' | 'root' | 'repository';
  key: string;
}
