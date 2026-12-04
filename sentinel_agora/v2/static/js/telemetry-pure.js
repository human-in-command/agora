/*
 * Agora v2 — the user's interface, telemetry-pure.js:
 * light auditor of main thread freezes (`longtask` and event loop drift), of API call waits
 * (client vs server `Server-Timing` vs SQLite wait) and of screen renderings.
 *
 * 100% pure (zero DOM, zero network), tested by tests/front/telemetrie-345.test.mjs.
 */

import { tp } from './i18n-pure.js';

export const LONGTASK_THRESHOLD_MS = 60;
export const LOOP_FREEZE_THRESHOLD_MS = 120;
export const SLOW_CALL_THRESHOLD_MS = 300;
export const SLOW_RENDER_THRESHOLD_MS = 80;
export const LOOP_STEP_MS = 250;
export const SLEEP_CAP_MS = 30000;

const MAX_RECENTS = 60;
const MAX_SEND_QUEUE = 80;
const MAX_ROUTES_CLIENT = 80;
const SAMPLE_WINDOW = 120;

const RE_SEG_ID = /^(?:\d+|[td]\d+)$/;

/** Says whether the path is that of telemetry itself (never self-audited). */
export function isTelemetryRoute(path) {
  const p = String(path || '').split('?')[0];
  return p.endsWith('/ui/telemetry') || p.endsWith('/ui/telemetry/reset');
}

/** Normalizes an API path called by the browser into a readable template. */
export function normalizeFrontRoute(path) {
  const raw = String(path || '/').split('?')[0].trim() || '/';
  const segs = raw.split('/');
  const out = [];
  let previous = '';
  for (const s of segs) {
    if (!s) { out.push(''); continue; }
    if (RE_SEG_ID.test(s)) out.push('{id}');
    else if ((previous === 'enrollments' || previous === 'machines') && s !== 'approve' && s !== 'deny' && s !== 'revoke') {
      out.push('{cible}');
    } else out.push(s);
    previous = s;
  }
  const norm = out.join('/');
  return norm.startsWith('/') ? norm : '/' + norm;
}

/**
 * Reads the HTTP header `Server-Timing: total;dur=12.4, db_wait;dur=0.3, db_exec;dur=2.8`.
 * Returns `{ totalMs, dbWaitMs, dbExecMs }` or `null` if absent / unreadable.
 */
export function readServerTiming(header) {
  if (!header || typeof header !== 'string') return null;
  const out = { totalMs: null, dbWaitMs: null, dbExecMs: null };
  let seen = false;
  for (const part of header.split(',')) {
    const chunkList = part.trim().split(';').map((x) => x.trim());
    const name = chunkList[0];
    if (!name) continue;
    let hard = null;
    for (let i = 1; i < chunkList.length; i++) {
      if (chunkList[i].startsWith('dur=')) {
        const v = Number(chunkList[i].slice(4));
        if (Number.isFinite(v) && v >= 0) hard = v;
      }
    }
    if (hard === null) continue;
    if (name === 'total') { out.totalMs = hard; seen = true; }
    else if (name === 'db_wait') { out.dbWaitMs = hard; seen = true; }
    else if (name === 'db_exec') { out.dbExecMs = hard; seen = true; }
  }
  return seen ? out : null;
}

/**
 * What the "long animation frames" (Chromium) that fell in the window of a freeze say: the
 * loop probe knows it happened, not why. `entrees`: the recent `long-animation-frame`
 * entries. Returns "images 640 ms, mise en page 600 · thread.js:poster 120": the time of the
 * frames covering the window, their share of style and layout, and the longest script. With
 * none: the main thread did not work (page slowed from outside).
 */
export function imageSummary(entryList, startMs, endMs) {
  const within = (entryList || []).filter((e) => e.startTime < endMs && e.startTime + e.duration > startMs);
  if (!within.length) return 'aucune image longue';
  let total = 0; let page = 0; let worst = null;
  for (const e of within) {
    total += e.duration;
    if (e.styleAndLayoutStart) page += e.startTime + e.duration - e.styleAndLayoutStart;
    for (const s of e.scripts || []) {
      page += s.forcedStyleAndLayoutDuration || 0;
      if (!worst || s.duration > worst.duration) worst = s;
    }
  }
  let said = `images ${Math.round(total)} ms, mise en page ${Math.round(page)}`;
  if (worst) {
    const file = String(worst.sourceURL || '').split('?')[0].split('/').pop();
    const name = worst.sourceFunctionName || worst.invoker || '';
    said += ` · ${[file, name].filter(Boolean).join(':').slice(0, 48)} ${Math.round(worst.duration)}`;
  }
  return said;
}

/**
 * Evaluates one step of the event loop probe. Returns the freeze duration (in ms) or `0` if
 * there is no real UI freeze:
 *  - ignores any hidden tab (`documentCache`);
 *  - ignores system sleep resumptions (`reelMs >= SLEEP_CAP_MS`);
 *  - avoids double counting when `PerformanceObserver('longtask')` has just caught the same
 *    blockage on Chromium.
 */
export function evaluateLoopDrift({
  attenduMs: expectedMs = LOOP_STEP_MS,
  reelMs: actualMs = 0,
  documentCache = false,
  dernierLongtaskMs: lastLongtaskMs = -Infinity,
  maintenantMs: nowMs = 0,
} = {}) {
  if (documentCache) return 0;
  if (!Number.isFinite(actualMs) || actualMs >= SLEEP_CAP_MS) return 0;
  const excess = actualMs - expectedMs;
  if (excess < LOOP_FREEZE_THRESHOLD_MS) return 0;
  if (Number.isFinite(lastLongtaskMs) && (nowMs - lastLongtaskMs) <= actualMs + 80) {
    return 0;
  }
  return Math.round(excess * 10) / 10;
}

/** Computes p50, p95 and max of a numeric list. */
export function frontPercentiles(values) {
  const sortBy = Array.from(values || [], Number).filter(Number.isFinite).sort((a, b) => a - b);
  if (!sortBy.length) return { p50Ms: 0, p95Ms: 0, maxMs: 0 };
  const rank = (p) => {
    const idx = Math.max(0, Math.min(sortBy.length - 1, Math.ceil(p * sortBy.length) - 1));
    return Math.round(sortBy[idx] * 10) / 10;
  };
  return {
    p50Ms: rank(0.50),
    p95Ms: rank(0.95),
    maxMs: Math.round(sortBy[sortBy.length - 1] * 10) / 10,
  };
}

function pushBounded(tab, val, max) {
  tab.push(val);
  if (tab.length > max) tab.shift();
}

/** Builds the in-memory collector of the current tab. */
export function createFrontCollector() {
  let freezesTotal = 0;
  let freezeMaxMs = 0;
  let slowCallsTotal = 0;
  let pollDelaysTotal = 0;
  let slowRendersTotal = 0;

  const recentOnes = [];       // latest notable events (most recent first)
  const sendQueue = [];     // events to send up to the server
  const byRoute = new Map();
  const byView = new Map();

  function addNotable(ev) {
    recentOnes.unshift(ev);
    if (recentOnes.length > MAX_RECENTS) recentOnes.pop();
    if (sendQueue.length >= MAX_SEND_QUEUE) sendQueue.shift();
    sendQueue.push(ev);
  }

  function recordFreeze(kind, durationMs, view, detail, ts) {
    const d = Math.round(Number(durationMs || 0) * 10) / 10;
    const threshold = kind === 'freeze_longtask' ? LONGTASK_THRESHOLD_MS : LOOP_FREEZE_THRESHOLD_MS;
    if (!Number.isFinite(d) || d < threshold) return null;
    freezesTotal++;
    if (d > freezeMaxMs) freezeMaxMs = d;
    const ev = {
      genre: kind,
      duree_ms: d,
      vue: String(view || '—'),
      cible: kind === 'freeze_longtask' ? 'main-thread (longtask)' : 'boucle UI (timer)',
      detail: String(detail || ''),
      ts: ts || new Date().toISOString(),
    };
    addNotable(ev);
    return ev;
  }

  function recordCall({
    method = 'GET',
    path = '/',
    status = 0,
    dureeMs: durationMs = 0,
    cache304 = false,
    delaiPoll: pollDelay = false,
    serverTiming = null,
    vue: view = '—',
    ts = '',
  } = {}) {
    if (isTelemetryRoute(path)) return null;
    const route = normalizeFrontRoute(path);
    const key = `${String(method).toUpperCase()} ${route}`;
    let st = byRoute.get(key);
    if (!st) {
      if (byRoute.size >= MAX_ROUTES_CLIENT) {
        byRoute.delete(byRoute.keys().next().value);
      }
      st = {
        methode: String(method).toUpperCase(),
        route,
        appels: 0,
        cache304: 0,
        delaisPoll: 0,
        erreurs: 0,
        durees: [],
        reseauMaxMs: 0,
        serveurMaxMs: 0,
        dbWaitMaxMs: 0,
      };
      byRoute.set(key, st);
    }
    const d = Math.max(0, Math.round(Number(durationMs || 0) * 10) / 10);
    st.appels++;
    if (cache304) st.cache304++;
    if (pollDelay) st.delaisPoll++;
    if (!pollDelay && (status === 0 || status >= 500)) st.erreurs++;
    pushBounded(st.durees, d, SAMPLE_WINDOW);

    const srv = serverTiming && serverTiming.totalMs != null
      ? Math.round(serverTiming.totalMs * 10) / 10 : null;
    const dbW = serverTiming && serverTiming.dbWaitMs != null
      ? Math.round(serverTiming.dbWaitMs * 10) / 10 : null;
    const resMs = srv != null ? Math.max(0, Math.round((d - srv) * 10) / 10) : null;
    if (srv != null && srv > st.serveurMaxMs) st.serveurMaxMs = srv;
    if (dbW != null && dbW > st.dbWaitMaxMs) st.dbWaitMaxMs = dbW;
    if (resMs != null && resMs > st.reseauMaxMs) st.reseauMaxMs = resMs;

    if (pollDelay) {
      pollDelaysTotal++;
      const ev = {
        genre: 'delai_poll',
        duree_ms: d,
        vue: String(view || '—'),
        cible: key,
        detail: tp('tel.poll_aborted'),
        status: 0,
        ts: ts || new Date().toISOString(),
      };
      addNotable(ev);
      return ev;
    }

    if (d >= SLOW_CALL_THRESHOLD_MS) {
      slowCallsTotal++;
      const ev = {
        genre: 'appel_lent',
        duree_ms: d,
        vue: String(view || '—'),
        cible: key,
        detail: srv != null
          ? tp('tel.timing_detail', { srv, db: dbW ?? 0, res: resMs })
          : `statut ${status}`,
        status,
        ts: ts || new Date().toISOString(),
      };
      if (srv != null) ev.serveur_ms = srv;
      if (dbW != null) ev.db_wait_ms = dbW;
      if (resMs != null) ev.reseau_ms = resMs;
      addNotable(ev);
      return ev;
    }
    return null;
  }

  function recordRender(view, durationMs, ts) {
    const name = String(view || '—');
    const d = Math.max(0, Math.round(Number(durationMs || 0) * 10) / 10);
    let st = byView.get(name);
    if (!st) {
      st = { vue: name, rendus: 0, durees: [] };
      byView.set(name, st);
    }
    st.rendus++;
    pushBounded(st.durees, d, SAMPLE_WINDOW);
    if (d >= SLOW_RENDER_THRESHOLD_MS) {
      slowRendersTotal++;
      const ev = {
        genre: 'rendu_lent',
        duree_ms: d,
        vue: name,
        cible: `vue:${name}`,
        detail: 'montage + peinture rAF',
        ts: ts || new Date().toISOString(),
      };
      addNotable(ev);
      return ev;
    }
    return null;
  }

  function takeBatchToSend(max = 25) {
    if (!sendQueue.length) return [];
    return sendQueue.splice(0, max);
  }

  function resetLocal() {
    freezesTotal = 0;
    freezeMaxMs = 0;
    slowCallsTotal = 0;
    pollDelaysTotal = 0;
    slowRendersTotal = 0;
    recentOnes.length = 0;
    sendQueue.length = 0;
    byRoute.clear();
    byView.clear();
  }

  function localSummary() {
    const routes = Array.from(byRoute.values()).map((r) => {
      const p = frontPercentiles(r.durees);
      return {
        methode: r.methode,
        route: r.route,
        appels: r.appels,
        cache304: r.cache304,
        delaisPoll: r.delaisPoll,
        erreurs: r.erreurs,
        p50Ms: p.p50Ms,
        p95Ms: p.p95Ms,
        maxMs: p.maxMs,
        serveurMaxMs: r.serveurMaxMs,
        dbWaitMaxMs: r.dbWaitMaxMs,
        reseauMaxMs: r.reseauMaxMs,
      };
    }).sort((a, b) => (b.p95Ms - a.p95Ms) || (b.maxMs - a.maxMs) || (b.appels - a.appels));

    const views = Array.from(byView.values()).map((v) => {
      const p = frontPercentiles(v.durees);
      return { vue: v.vue, rendus: v.rendus, p50Ms: p.p50Ms, p95Ms: p.p95Ms, maxMs: p.maxMs };
    }).sort((a, b) => (b.maxMs - a.maxMs) || (b.p95Ms - a.p95Ms));

    return {
      freezesTotal,
      freezeMaxMs,
      appelsLentsTotal: slowCallsTotal,
      delaisPollTotal: pollDelaysTotal,
      rendusLentsTotal: slowRendersTotal,
      routes: routes.slice(0, 25),
      vues: views,
      recents: recentOnes.slice(0, 30),
    };
  }

  return {
    noterFreeze: recordFreeze,
    noterAppel: recordCall,
    noterRendu: recordRender,
    prendreLotAEnvoyer: takeBatchToSend,
    reinitialiserLocal: resetLocal,
    bilanLocal: localSummary,
  };
}
