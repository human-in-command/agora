/*
 * Odea v2 — the user's interface, warm-hibernate-pure.js:
 * pure, DOM-free logic for warm hibernation operator settings and the distinct
 * "Hibernated" session state (strict ground truth: a hibernated handoff has no
 * running process and is never presented as an active session).
 *
 * Server bounds mirror `server/internal/domain/warm_hibernate.go`:
 * - warm_hibernate_idle_minutes:      10..240 (default 45)
 * - warm_hibernate_context_min:       10000..500000 (default 50000)
 * - warm_hibernate_fallback_requests: 1..10000 (optional, effective default 15)
 * - warm_hibernate_fallback_tokens:   1000..100000000 (optional, effective default 150000)
 */
// @ts-check

/** @typedef {import('../../tests/front/types/api.js').WarmHibernateSettings} WarmHibernateSettings */

import { tp } from './i18n-pure.js';

export const WARM_HIBERNATE_BOUNDS = Object.freeze({
  idleMinutes: Object.freeze({ min: 10, max: 240, default: 45 }),
  contextMin: Object.freeze({ min: 10000, max: 500000, default: 50000 }),
  fallbackRequests: Object.freeze({ min: 1, max: 10000, default: 15 }),
  fallbackTokens: Object.freeze({ min: 1000, max: 100000000, default: 150000 }),
});

/**
 * True iff a session or thread participant represents a hibernated handoff
 * (process stopped, waiting for the next message or scheduled wake-up).
 */
/** @param {object|null} s @returns {boolean} */
/**
 * Whether a sleeping session shows its hibernation badge: not when it will not answer for
 * now — a subscription that cannot serve it is the fact to show then (#895).
 */
export function showsHibernatedBadge(s) {
  return isHibernatedSession(s) && !(s && s.state === 'will_not_answer');
}

export function isHibernatedSession(s) {
  if (!s || typeof s !== 'object') return false;
  if (s.hibernated === true) return true;
  return Boolean(s.handoff && s.handoff.state === 'hibernated');
}

/**
 * The measure of context a screen may draw for a session, or null. A hibernated session has
 * no live context: its process is stopped, and the figure it kept from before the sleep
 * (high, since it went to sleep for that) would show it nearly full. It is drawn like a
 * session without a measure (#1039).
 */
/** @param {any} s @returns {any|null} */
export function liveContextMetrics(s) {
  if (!s || typeof s !== 'object') return null;
  if (isHibernatedSession(s) || s.state === 'hibernated') return null;
  return s.metrics || null;
}

/**
 * Partitions sessions into `{ open, hibernated, ended }` with strict ground truth:
 * a hibernated session is NEVER placed in `open`, even if `ended_at` is absent.
 */
/** @param {object[]|null} sessions @returns {{open: object[], hibernated: object[], ended: object[]}} */
export function splitSessionTabs(sessions) {
  const open = [];
  const hibernated = [];
  const ended = [];
  for (const s of sessions || []) {
    if (!s) continue;
    if (isHibernatedSession(s)) hibernated.push(s);
    else if (s.ended_at) ended.push(s);
    else open.push(s);
  }
  return { open, hibernated, ended };
}

function positiveIntOr(v, fallback) {
  const n = Number(v);
  return Number.isInteger(n) && n > 0 ? n : fallback;
}

function nullablePositiveInt(v) {
  if (v == null || v === '') return null;
  const n = Number(v);
  return Number.isInteger(n) && n > 0 ? n : null;
}

/**
 * Normalizes a `GET /api/v3/ui/settings/auto-handoff` payload into UI-ready
 * warm hibernation values.
 */
/** @param {WarmHibernateSettings|null} setting @returns {{enabled: boolean, idleMinutes: number, contextMin: number, fallbackRequests: number|null, fallbackTokens: number|null, effectiveFallbackRequests: number, effectiveFallbackTokens: number}} */
export function warmHibernateState(setting) {
  const r = setting || /** @type {Partial<WarmHibernateSettings>} */ ({});
  const idleMinutes = positiveIntOr(r.warm_hibernate_idle_minutes, WARM_HIBERNATE_BOUNDS.idleMinutes.default);
  const contextMin = positiveIntOr(r.warm_hibernate_context_min, WARM_HIBERNATE_BOUNDS.contextMin.default);
  const fallbackRequests = nullablePositiveInt(r.warm_hibernate_fallback_requests);
  const fallbackTokens = nullablePositiveInt(r.warm_hibernate_fallback_tokens);
  return {
    enabled: Boolean(r.warm_hibernate_enabled),
    idleMinutes,
    contextMin,
    fallbackRequests,
    fallbackTokens,
    effectiveFallbackRequests: fallbackRequests ?? WARM_HIBERNATE_BOUNDS.fallbackRequests.default,
    effectiveFallbackTokens: fallbackTokens ?? WARM_HIBERNATE_BOUNDS.fallbackTokens.default,
  };
}

function parseStrictInt(raw) {
  if (typeof raw === 'number') return Number.isInteger(raw) ? raw : null;
  const s = String(raw ?? '').trim().replace(/[\s\u00a0\u202f_]/g, '');
  if (!/^-?\d+$/.test(s)) return null;
  const n = Number(s);
  return Number.isSafeInteger(n) ? n : null;
}

function isBlank(raw) {
  return raw == null || String(raw).trim() === '';
}

function formatNum(n) {
  return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, '\u202f');
}

/**
 * Validates raw form values for warm hibernation settings against exact server
 * bounds. Blank `fallbackRequests` / `fallbackTokens` are omitted (keeping
 * server defaults).
 *
 * Returns `{ ok: true, payload }` or `{ ok: false, field, error }`.
 */
/** @param {{idleMinutes?: string|number, contextMin?: string|number, fallbackRequests?: string|number|null, fallbackTokens?: string|number|null}} [draft] @returns {{ok: true, payload: object}|{ok: false, field: string, error: string}} */
export function validateWarmHibernateForm(draft = {}) {
  const b = WARM_HIBERNATE_BOUNDS;
  const idle = parseStrictInt(draft.idleMinutes);
  if (idle == null) {
    return { ok: false, field: 'idleMinutes', error: tp('wh.err_integer') };
  }
  if (idle < b.idleMinutes.min || idle > b.idleMinutes.max) {
    return {
      ok: false,
      field: 'idleMinutes',
      error: tp('wh.err_idle_range', { min: b.idleMinutes.min, max: b.idleMinutes.max }),
    };
  }

  const ctx = parseStrictInt(draft.contextMin);
  if (ctx == null) {
    return { ok: false, field: 'contextMin', error: tp('wh.err_integer') };
  }
  if (ctx < b.contextMin.min || ctx > b.contextMin.max) {
    return {
      ok: false,
      field: 'contextMin',
      error: tp('wh.err_context_range', { min: formatNum(b.contextMin.min), max: formatNum(b.contextMin.max) }),
    };
  }

  const payload = {
    warm_hibernate_idle_minutes: idle,
    warm_hibernate_context_min: ctx,
  };

  if (!isBlank(draft.fallbackRequests)) {
    const reqs = parseStrictInt(draft.fallbackRequests);
    if (reqs == null) {
      return { ok: false, field: 'fallbackRequests', error: tp('wh.err_integer') };
    }
    if (reqs < b.fallbackRequests.min || reqs > b.fallbackRequests.max) {
      return {
        ok: false,
        field: 'fallbackRequests',
        error: tp('wh.err_fallback_requests_range', {
          min: formatNum(b.fallbackRequests.min),
          max: formatNum(b.fallbackRequests.max),
        }),
      };
    }
    payload.warm_hibernate_fallback_requests = reqs;
  }

  if (!isBlank(draft.fallbackTokens)) {
    const toks = parseStrictInt(draft.fallbackTokens);
    if (toks == null) {
      return { ok: false, field: 'fallbackTokens', error: tp('wh.err_integer') };
    }
    if (toks < b.fallbackTokens.min || toks > b.fallbackTokens.max) {
      return {
        ok: false,
        field: 'fallbackTokens',
        error: tp('wh.err_fallback_tokens_range', {
          min: formatNum(b.fallbackTokens.min),
          max: formatNum(b.fallbackTokens.max),
        }),
      };
    }
    payload.warm_hibernate_fallback_tokens = toks;
  }

  return { ok: true, payload };
}

/**
 * Computes the minimal PUT payload containing only fields that differ from the
 * current server state, or null when nothing changed.
 */
/** @param {WarmHibernateSettings|null} currentSetting @param {object|null} validatedPayload @returns {object|null} */
export function warmHibernatePayloadDiff(currentSetting, validatedPayload) {
  if (!validatedPayload) return null;
  const cur = warmHibernateState(currentSetting);
  const diff = {};
  if (validatedPayload.warm_hibernate_idle_minutes !== cur.idleMinutes) {
    diff.warm_hibernate_idle_minutes = validatedPayload.warm_hibernate_idle_minutes;
  }
  if (validatedPayload.warm_hibernate_context_min !== cur.contextMin) {
    diff.warm_hibernate_context_min = validatedPayload.warm_hibernate_context_min;
  }
  if (
    validatedPayload.warm_hibernate_fallback_requests != null &&
    validatedPayload.warm_hibernate_fallback_requests !== cur.fallbackRequests
  ) {
    diff.warm_hibernate_fallback_requests = validatedPayload.warm_hibernate_fallback_requests;
  }
  if (
    validatedPayload.warm_hibernate_fallback_tokens != null &&
    validatedPayload.warm_hibernate_fallback_tokens !== cur.fallbackTokens
  ) {
    diff.warm_hibernate_fallback_tokens = validatedPayload.warm_hibernate_fallback_tokens;
  }
  return Object.keys(diff).length ? diff : null;
}

/**
 * Badge descriptor for a hibernated session or participant, or null when not
 * hibernated.
 */
/** @param {object|null} s @returns {{text: string, tip: string, wakeNote: string}|null} */
export function hibernatedBadge(s) {
  if (!isHibernatedSession(s)) return null;
  return {
    text: tp('wh.badge'),
    tip: tp('wh.wake_tip'),
    wakeNote: tp('wh.wake_short'),
  };
}

/**
 * The context-gauge view of a hibernated session (#1039): no live share is
 * shown — the process is stopped and only the handoff note subsists, so the
 * pre-sleep measure is stale, never presented as current.
 */
export function hibernatedContextView() {
  return { nom: tp('ss.gauge_ctx'), texte: tp('wh.only_handoff_note'), niveau: 'hibernee',
    part: 0, titre: tp('wh.wake_tip') };
}
