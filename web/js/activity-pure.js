/*
 * Agora v2 — the user's interface, activity-pure.js:
 * the logic of session activity: what the top bar says ("3 au travail · 1 attend"), the
 * thread (ring on the icon, "travaille" / "en veille" in Participants) and the "Au travail"
 * column of Sessions.
 *
 * Data: GET /v2 activity (v3): `{now, machines: [{machine, sessions: [{id, code, role, agent,
 * tool, repo, activity, tokens, last_hour}]}]}`. Activity comes from the connector:
 * `working`, `waiting`, `idle` or `unknown`; when too old, the server serves it as
 * `unknown` with `stale`. Nothing is assumed: an unknown or stale activity is not shown.
 * "en veille" is only a label for `idle`.
 *
 * Tokens of the hour: the OUTPUT (cache reads would dwarf everything); the other counters on
 * hover.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/activite-661.test.mjs.
 */

import { tn, tp } from './i18n-pure.js';
import { decimalMark } from './formats-pure.js';
import { OUTILS as TOOLS } from './outils.js';
import { isFiltering, matchesContextFilter, sessionNeedsHuman } from './context-filter-pure.js';

const KNOWN_STATES = ['working', 'waiting', 'idle'];

export const STATE_LABEL = {
  get working() { return tp('act.working_one'); },
  get waiting() { return tp('act.waiting'); },
  get idle() { return tp('act.resting'); },
};

// The connector's detail is a short technical word (`tour`, `commande`…), never content; a
// word that is not listed here is displayed as is.
const WORKING_DETAIL = { tour: 'act.det_turn', commande: 'act.det_cmd', outil: 'act.det_tool' };
const WAITING_DETAIL = { 'dialog open': 'act.det_dialog', 'input needed': 'act.det_input',
  'sandbox request': 'act.det_sandbox' };

// The `nom` of the tool's sheet, the same on every screen.
const TOOL = Object.fromEntries(Object.entries(TOOLS).filter(([, f]) => f.nom).map(([t, f]) => [t, f.nom]));

/** The tool in plain words ("Cursor" for `cursor-agent`); unknown, as is. */
export function shortTool(t) { return t ? (TOOL[t] || t) : null; }

/**
 * The known state of an activity (`working`, `waiting`, `idle`), or null (missing,
 * `unknown`, stale).
 */
export function knownState(a) {
  if (!a || a.stale) return null;
  return KNOWN_STATES.includes(a.state) ? a.state : null;
}

/**
 * The effective state of a session: its activity known from the connector, or `working` as
 * a fallback when the activity is `unknown`/missing but the session has a fresh turn in
 * progress (`in_turn === true`). Aligns Participants and Network with the top counter.
 */
export function sessionActivityState(s) {
  if (!s) return null;
  const e = knownState(s.activity);
  return e || (s.in_turn === true ? 'working' : null);
}

/** The detail in words, according to the state; null without a detail. */
export function detailText(state, detail) {
  if (!detail) return null;
  if (state === 'working') return WORKING_DETAIL[detail] ? tp(WORKING_DETAIL[detail]) : detail;
  if (state === 'waiting') return WAITING_DETAIL[detail] ? tp(WAITING_DETAIL[detail]) : detail;
  // The turn is over but a job still runs in the background: this is not work.
  if (state === 'idle' && isBackgroundJobDetail(detail)) return tp('act.bg_job');
  return null;
}

/**
 * The detail of a session on standby with a background job running (Claude Code `shell`,
 * normalized by the server).
 */
export const BACKGROUND_JOB = 'job de fond';
export const BACKGROUND_JOB_EN = 'background job';

/**
 * True when an activity detail represents a background job (FR or EN).
 */
export function isBackgroundJobDetail(detail) {
  if (typeof detail !== 'string') return false;
  const d = detail.trim().toLowerCase();
  return d === BACKGROUND_JOB || d === BACKGROUND_JOB_EN;
}

/**
 * The seconds elapsed since `depuis` (ISO), at `nowMs`; null without a readable date.
 */
export function secondsSince(since, nowMs) {
  const t = since ? Date.parse(since) : NaN;
  return Number.isFinite(t) ? Math.max(0, (nowMs - t) / 1000) : null;
}

/**
 * "45 s", "12 min", "3 h", "2 j" (the same scale as `span` of core.js).
 */
export function duration(s) {
  const x = Math.max(0, Math.round(s));
  if (x < 60) return `${x} s`;
  const m = Math.floor(x / 60);
  if (m < 120) return `${m} min`;
  const hrs = Math.floor(m / 60);
  if (hrs < 48) return `${hrs} h`;
  return `${Math.floor(hrs / 24)} ${tp('time.days_suffix')}`;
}

/**
 * What a session says: `{etat, libelle, detail, depuisS}` or null if its activity is not
 * known.
 */
export function stateLine(s, nowMs) {
  const a = s && s.activity;
  const state = knownState(a);
  if (state) {
    return { etat: state, libelle: STATE_LABEL[state], detail: detailText(state, a.detail),
      depuisS: secondsSince(a.since, nowMs) };
  }
  if (s && s.in_turn === true) {
    return { etat: 'working', libelle: STATE_LABEL.working, detail: tp(WORKING_DETAIL.tour), depuisS: null };
  }
  return null;
}

/**
 * "travaille · lance une commande · depuis 12 min"; without a known duration, without
 * "depuis". `withDuration` false: the state and the detail only.
 */
export function stateText(l, withDuration = true) {
  if (!l) return null;
  return [l.libelle, l.detail, withDuration && l.depuisS != null ? tp('act.for_dur', { d: duration(l.depuisS) }) : null]
    .filter(Boolean).join(' · ');
}

const comma = decimalMark;

/** "812", "9,4 k", "38 k", "9,9 M"; null without a value. */
export function kTokens(n) {
  if (n == null || !Number.isFinite(n)) return null;
  const v = Math.max(0, Math.round(n));
  if (v < 1000) return String(v);
  if (v < 10000) return `${comma((Math.floor(v / 100) / 10).toFixed(1)).replace(',0', '')} k`;
  if (v < 1e6) return `${Math.round(v / 1000)} k`;
  if (v < 1e7) return `${comma((Math.floor(v / 1e5) / 10).toFixed(1)).replace(',0', '')} M`;
  return `${Math.round(v / 1e6)} M`;
}

/**
 * Output tokens of the last hour; null if the session measures none.
 */
export function tokensPerHour(s) {
  const d = s && s.last_hour;
  return d && Number.isFinite(d.output) ? d.output : null;
}

/** "38 k / h", "—" without a measure. */
export function tokensPerHourText(s) {
  const k = kTokens(tokensPerHour(s));
  return k == null ? '—' : `${k} / h`;
}

/**
 * The hover of the tokens: all the counters of the hour, kept separate (they do not add up);
 * the server's reason without a measure.
 */
export function tokensTitle(s) {
  const d = s && s.last_hour;
  if (!d) {
    const pq = s && s.why_not && s.why_not.tokens;
    return pq ? tp('act.tokens_unmeasured_why', { pq }) : tp('act.tokens_unmeasured');
  }
  const l = [tp('act.tokens_out', { k: kTokens(d.output) }),
    tp('act.tokens_in', { k: kTokens(d.input) }), tp('act.tokens_cache_read', { k: kTokens(d.cache_read) }),
    tp('act.tokens_cache_write', { k: kTokens(d.cache_write) })];
  if (d.requests != null) l.push(tn('act.requests', d.requests));
  if (d.working_seconds != null) l.push(tp('act.worked_hour', { d: duration(d.working_seconds) }));
  return l.join('\n');
}

/**
 * The share of the last hour spent working, between 0 and 1; null without a measure.
 */
export function timePart(s) {
  const d = s && s.last_hour;
  if (!d || !Number.isFinite(d.working_seconds)) return null;
  return Math.max(0, Math.min(1, d.working_seconds / 3600));
}

/**
 * The sessions of the response, flattened, each with its `machine` and its `handle`
 * (`agent@machine`, the one of a thread's participants).
 */
export function flatten(data) {
  const out = [];
  for (const p of (data && data.machines) || []) {
    for (const s of p.sessions || []) {
      out.push({ ...s, machine: p.machine, handle: s.agent && p.machine ? `${s.agent}@${p.machine}` : null });
    }
  }
  return out;
}

/**
 * The index of the response: `parId` (session id → session) and `parHandle` (handle → its
 * sessions).
 */
export function indexItems(data) {
  const byId = new Map(); const byHandle = new Map();
  for (const s of flatten(data)) {
    byId.set(s.id, s);
    if (s.handle) {
      if (!byHandle.has(s.handle)) byHandle.set(s.handle, []);
      byHandle.get(s.handle).push(s);
    }
  }
  return { parId: byId, parHandle: byHandle };
}

/**
 * The state of a whole agent, from its sessions: `working` if one is working, else
 * `waiting` if one is waiting, else `idle` if all are known and inactive; null otherwise
 * (unknown).
 */
export function agentState(sessions) {
  const states = (sessions || []).map((s) => sessionActivityState(s));
  if (states.includes('working')) return 'working';
  if (states.includes('waiting')) return 'waiting';
  return states.length && states.every((e) => e === 'idle') ? 'idle' : null;
}

/**
 * The session of an agent that carries its state: the first working one, else a waiting one,
 * else the first; null without a session.
 */
export function carrierSession(sessions) {
  const l = sessions || [];
  return l.find((s) => sessionActivityState(s) === 'working')
    || l.find((s) => sessionActivityState(s) === 'waiting') || l[0] || null;
}

const nameOf = (s) => s.role || (s.repo && s.repo !== 'aucun' ? `${s.repo} · ${s.code}` : s.code) || s.agent || '—';

/**
 * The name of a session in the activity: its role, else "repository · code" (the rule of
 * `displayName`, sessions-pure.js).
 */
export function activityName(s) { return nameOf(s); }

/**
 * The user's rule: a session is working if it wrote a message less than 3 min ago.
 */
export const WORKING_MESSAGE_S = 180;

/**
 * The single rule of "working" (header, Sessions, Network): a turn in progress (`in_turn`,
 * said by the activity endpoint: connector `working` or a fresh "mid-turn" measure), or a
 * message written less than `WORKING_MESSAGE_S` ago (`last_message_at`).
 */
export function working(s, nowMs) {
  if (!s) return false;
  if (s.in_turn === true) return true;
  const age = secondsSince(s.last_message_at, nowMs);
  return age != null && age < WORKING_MESSAGE_S;
}

/**
 * True only if a session is performing real active LLM work (not an idle background job).
 */
export function sessionWorking(s) {
  if (!s) return false;
  return sessionActivityState(s) === 'working';
}

/**
 * True if a session has a fresh background-job detail ("job de fond" / "background job")
 * while not actively performing LLM work.
 */
export function sessionBackgroundJob(s) {
  if (!s || sessionWorking(s)) return false;
  const a = s.activity;
  return !!(a && !a.stale && isBackgroundJobDetail(a.detail));
}

/**
 * True if a session is actively working OR running a background job.
 */
export function sessionBusy(s) {
  return sessionWorking(s) || sessionBackgroundJob(s);
}

/**
 * Unlimited-depth cycle-safe BFS over open threads and active agent participants:
 * returns a Map<threadId, { direct: boolean, via: string | null }> for every open thread
 * where at least one participant — or any agent reachable through an arbitrary-depth chain
 * of agent-to-agent / sub-threads — is currently busy (working or running a background job).
 *
 * Traversal expands through delegation/agent-only/sub-threads and stops at human-facing
 * root threads so unrelated human threads do not leak sideways.
 */
export function transitiveWorkingThreads(threads, busySessionIds, busyHandles = new Set(), sessionNames = new Map()) {
  const openThreads = (threads || []).filter((t) => t && t.state === 'open');
  const threadsByAgent = new Map();
  const agentsByThread = new Map();
  const threadById = new Map();

  const isHuman = (p) => !!p && p.agent_type === 'human';
  const agentKey = (p) => (p.session_id != null ? `s:${p.session_id}` : null);
  const isActiveAgent = (p) => p && !isHuman(p) && p.session_id != null && !p.departed_at && !p.ended_at && !p.session_ended_at;
  const hasHuman = (t) => (t.participants || []).some((p) => isHuman(p) && !p.departed_at);
  const isDelegationThread = (t) => !hasHuman(t) || !!t.hidden || !!t.sous || t.parent_thread_id != null || t.parent_id != null;

  for (const t of openThreads) {
    threadById.set(t.id, t);
    const keys = [];
    for (const p of (t.participants || [])) {
      if (!isActiveAgent(p)) continue;
      const k = agentKey(p);
      if (!k) continue;
      keys.push(k);
      if (!threadsByAgent.has(k)) threadsByAgent.set(k, []);
      threadsByAgent.get(k).push(t);
    }
    agentsByThread.set(t.id, keys);
  }

  const result = new Map();
  const visitedAgents = new Set();
  const queue = [];

  for (const sid of (busySessionIds || [])) {
    const k = `s:${sid}`;
    visitedAgents.add(k);
    queue.push({ key: k, direct: true, sourceName: sessionNames.get(sid) || null });
  }
  for (const h of (busyHandles || [])) {
    const k = `h:${h}`;
    if (!visitedAgents.has(k)) {
      visitedAgents.add(k);
      queue.push({ key: k, direct: true, sourceName: h });
    }
  }

  let head = 0;
  while (head < queue.length) {
    const { key, direct, sourceName } = queue[head++];
    for (const t of (threadsByAgent.get(key) || [])) {
      const prev = result.get(t.id);
      if (!prev) {
        result.set(t.id, { direct, via: direct ? null : sourceName, agents: sourceName ? [sourceName] : [] });
      } else {
        if (direct && !prev.direct) {
          prev.direct = true;
          prev.via = null;
        }
        if (sourceName && !prev.agents.includes(sourceName)) {
          prev.agents.push(sourceName);
        }
      }
      const parentId = t.parent_thread_id ?? t.parent_id ?? null;
      if (parentId != null && threadById.has(parentId)) {
        const prevParent = result.get(parentId);
        if (!prevParent) {
          result.set(parentId, { direct: false, via: sourceName, agents: sourceName ? [sourceName] : [] });
        } else if (sourceName && !prevParent.agents.includes(sourceName)) {
          prevParent.agents.push(sourceName);
        }
      }
      if (isDelegationThread(t)) {
        for (const otherKey of (agentsByThread.get(t.id) || [])) {
          if (!visitedAgents.has(otherKey)) {
            visitedAgents.add(otherKey);
            queue.push({ key: otherKey, direct: false, sourceName });
          }
        }
      }
    }
  }
  return result;
}

/**
 * Parses server-computed `working_threads` from GET /api/v3/activity into a
 * Map<threadId, { direct: boolean, via: string | null, working_agents: string[] }>.
 * Returns null when the field is absent (e.g. legacy backend) so callers can fall back
 * cleanly to client-side transitive calculation.
 */
export function parseServerWorkingThreads(data) {
  if (!data || typeof data !== 'object' || !data.working_threads || typeof data.working_threads !== 'object') {
    return null;
  }
  const out = new Map();
  for (const [rawId, entry] of Object.entries(data.working_threads)) {
    const tid = Number(rawId);
    if (!Number.isInteger(tid) || tid <= 0 || !entry || !entry.has_working_agent) continue;
    const agents = Array.isArray(entry.working_agents)
      ? entry.working_agents.filter((x) => typeof x === 'string' && x.trim())
      : [];
    out.set(tid, {
      direct: !!entry.direct,
      via: typeof entry.via === 'string' && entry.via.trim() ? entry.via.trim() : null,
      working_agents: agents,
    });
  }
  return out;
}

/**
 * Parses server-computed `working_threads` from GET /api/v3/activity into a
 * Map<threadId, { background_job_agents: string[] }> for threads with an active
 * background job. Returns null when `working_threads` is absent.
 */
export function parseServerBackgroundJobThreads(data) {
  if (!data || typeof data !== 'object' || !data.working_threads || typeof data.working_threads !== 'object') {
    return null;
  }
  const out = new Map();
  for (const [rawId, entry] of Object.entries(data.working_threads)) {
    const tid = Number(rawId);
    if (!Number.isInteger(tid) || tid <= 0 || !entry || !entry.has_background_job) continue;
    const agents = Array.isArray(entry.background_job_agents)
      ? entry.background_job_agents.filter((x) => typeof x === 'string' && x.trim())
      : [];
    out.set(tid, { background_job_agents: agents });
  }
  return out;
}

/**
 * Accessible tooltip / aria-label for a thread background-job pulsing dots indicator.
 */
export function backgroundJobLabel(info) {
  const agents = Array.isArray(info && info.background_job_agents)
    ? info.background_job_agents.filter((x) => typeof x === 'string' && x.trim())
    : [];
  if (agents.length) return tp('act.thread_bg_job_agents', { agents: agents.join(', ') });
  return tp('act.thread_bg_job');
}

/**
 * Extracts normalized background-job info from a thread object served by
 * GET /api/v3/threads or GET /api/v3/ui/for-you.
 */
export function threadBackgroundJobInfo(thread) {
  if (!thread || !thread.has_background_job) {
    return { active: false, background_job_agents: [], label: '' };
  }
  const agents = Array.isArray(thread.background_job_agents)
    ? thread.background_job_agents.filter((x) => typeof x === 'string' && x.trim())
    : [];
  const info = { active: true, background_job_agents: agents };
  return { ...info, label: backgroundJobLabel(info) };
}

/**
 * Accessible tooltip / aria-label for a thread spinning-diamond activity indicator.
 */
export function workingDiamondLabel(info) {
  if (!info) return tp('act.thread_working');
  if (!info.direct && info.via) return tp('act.thread_working_via', { via: info.via });
  const agents = Array.isArray(info.working_agents)
    ? info.working_agents.filter((x) => typeof x === 'string' && x.trim())
    : [];
  if (agents.length) return tp('act.thread_working_agents', { agents: agents.join(', ') });
  if (info.via) return tp('act.thread_working_via', { via: info.via });
  return tp('act.thread_working');
}

/**
 * Extracts normalized working-agent info from a thread object served by
 * GET /api/v3/threads or GET /api/v3/ui/for-you.
 */
export function threadWorkingInfo(thread) {
  if (!thread || !thread.has_working_agent) {
    return { active: false, direct: false, via: null, working_agents: [], label: '' };
  }
  const via = typeof thread.working_via === 'string' && thread.working_via.trim()
    ? thread.working_via.trim()
    : null;
  const agents = Array.isArray(thread.working_agents)
    ? thread.working_agents.filter((x) => typeof x === 'string' && x.trim())
    : [];
  const direct = !via;
  const info = { active: true, direct, via, working_agents: agents };
  return { ...info, label: workingDiamondLabel(info) };
}

/**
 * The ids of the working sessions (`working`), in the activity response.
 */
export function workingIds(data, nowMs) {
  return new Set(flatten(data).filter((s) => working(s, nowMs)).map((s) => s.id));
}

/**
 * Filters a GET /api/v3/activity payload under the Work / Personal context filter, keeping
 * sessions matching the active context (and untagged/dual-tagged sessions) as well as any
 * session needing human attention (`sessionNeedsHuman`, e.g. waiting for a permission).
 */
export function filterActivityData(data, filter) {
  if (!data || !isFiltering(filter)) return data;
  return {
    ...data,
    machines: (data.machines || []).map((p) => ({
      ...p,
      sessions: (p && Array.isArray(p.sessions) ? p.sessions : []).filter((s) => s && (
        sessionNeedsHuman(s, knownState(s.activity) === 'waiting')
        || matchesContextFilter(s.context_tags, filter)
      )),
    })),
  };
}

/**
 * The top bar: `{travail, attend}`: the working sessions (`working`) and those waiting
 * without working, the biggest consumer of the hour first, then the oldest in its state;
 * `connue`: at least one known activity. When `filter` is provided, sessions of the hidden
 * Work / Personal context are excluded.
 */
export function topSummary(data, nowMs, filter = null) {
  const l = flatten(filter ? filterActivityData(data, filter) : data);
  const since = (s) => secondsSince(s.activity && s.activity.since, nowMs) ?? -1;
  const sortBy = (a, b) => (tokensPerHour(b) ?? -1) - (tokensPerHour(a) ?? -1)
    || since(b) - since(a) || nameOf(a).localeCompare(nameOf(b), 'fr');
  const deck = l.filter((s) => working(s, nowMs));
  return {
    travail: deck.sort(sortBy),
    attend: l.filter((s) => !deck.includes(s) && knownState(s.activity) === 'waiting').sort(sortBy),
    connue: l.some((s) => knownState(s.activity) !== null || working(s, nowMs)),
  };
}

/** "3 travaillent · 1 attend"; the "attend" part is omitted when zero. */
export function topText(r) {
  const n = r.travail.length; const m = r.attend.length;
  const a = tn('act.top_working', n);
  return m ? `${a} · ${tp('act.top_waiting', { m })}` : a;
}

/**
 * The reminder in the thread header: who is working or waiting in it right now ("Expert UX
 * travaille", "Expert UX, Intégrateur travaillent", "3 travaillent"); a single known agent
 * at rest: "X en veille"; null otherwise. `lignes`: `[{nom, etat}]`, one per agent
 * participant.
 */
export function threadText(lines) {
  const knownOnes = (lines || []).filter((x) => x && x.etat);
  const de = (state, one, several) => {
    const names = knownOnes.filter((x) => x.etat === state).map((x) => x.nom);
    if (!names.length) return null;
    if (names.length === 1) return `${names[0]} ${one}`;
    return names.length === 2 ? `${names.join(', ')} ${several}` : `${names.length} ${several}`;
  };
  const shares = [de('working', tp('act.working_one'), tp('act.working_many')),
    de('waiting', tp('act.waiting'), tp('act.waiting_pl'))].filter(Boolean);
  if (shares.length) return shares.join(' · ');
  return knownOnes.length === 1 && knownOnes[0].etat === 'idle' ? `${knownOnes[0].nom} ${tp('act.resting')}` : null;
}

/**
 * The "Au travail" column: the total tokens of the hour of `sessions` (null if none measures
 * any).
 */
export function totalTokensPerHour(sessions) {
  const v = (sessions || []).map(tokensPerHour).filter((x) => x != null);
  return v.length ? v.reduce((a, b) => a + b, 0) : null;
}
