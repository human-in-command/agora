/*
 * Odea v2 — the user's interface, network-tags.js:
 * the label layer of the Network view (`.glabels`): projection of a label to the screen,
 * which labels are shown, placement without overlap (plain and islands layouts) and the
 * session card. Owner of the label elements (`graph.labels`); the texts are in
 * network-names.js.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, appendAll, clear, doSessionName, h, sessionState } from './core.js';
import { DAY_CURVE, accountOf, armedWakeup, labelRankG5, lastActivity, machineOf } from './network-pure.js';
import { GAUGE_THRESHOLD, measureAge } from './participants.js';
import { activitySession } from './activity.js';
import { backgroundJob } from './network-session-state.js';
import { contextText, measureState } from './sessions-pure.js';
import { currentZone } from './network-zone.js';
import { detailSig, readCurves, readCurvesDay, tokensCurve } from './network-curves.js';
import { detailsSession } from './network-tips.js';
import { duration, kTokens, knownState, tokensPerHourText } from './activity-pure.js';
import { graph } from './network-graph.js';
import { liveContextMetrics, showsHibernatedBadge } from './warm-hibernate-pure.js';
import { modelPill } from './model-pure.js';
import { paletteScene } from './network.js';
import { passes } from './network-sieve.js';
import { repoG5 } from './network-g5-facts.js';
import { tp } from './i18n-pure.js';
import { withSomeoneElse } from './network-g5-pure.js';

/**
 * Projects a label of the .glabels layer onto the screen, at the raw position (fixed pixel
 * size, just above the node); none is permanent, hidden behind the camera. `pv` is
 * destructive: it contains the projected position on output. The final placement (within
 * frame, without overlap) is then done by `resolveTags`, once all visible labels of
 * the frame are gathered in `pend` (overlapping or overflowing the frame is only seen once
 * all labels are placed, not one by one). `hum`: a human's label, never hidden.
 */
/**
 * on a long period, a node label only shows permanently if it is among the main ones
 * (`graph.permanentes`); others on hover, theirs or a neighbor's. 3 h and 24 h: all, as
 * before.
 */
export function viewTag(id, hover) {
  return !graph.permanentes || graph.permanentes.has(id) || id === hover
    || !!(graph.nbrs && graph.nbrs.has(id));
}

export function labelSet(key, pv, cam, camDir, pxRadius, hPx, wL, seen, dCam, pending, hum) {
  const el = graph.labels.get(key);
  if (!el) return;
  const front = pv.clone().sub(cam.position).dot(camDir) > 0;
  if (!front || !seen || !passes(key)) { el.classList.add('off'); return; }
  pv.project(cam);
  const x = ((pv.x + 1) / 2) * wL;
  const y = ((1 - pv.y) / 2) * (hPx * 2) - pxRadius - 6;
  el.classList.remove('off');
  // an armed wake-up keeps its clock and time ahead of idle labels when labels are
  // de-overlapped (`resolveTags`, `resolveTagsG5`).
  const nd = hum ? null : graph.nodes.get(key);
  const armed = !!(nd && nd.fil && armedWakeup(nd.fil));
  if (pending) pending.push({ el, key, x, y, dCam: dCam || 1, hum: !!hum, armed, nx: x, ny: y + pxRadius + 6, r: pxRadius });
  else el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px) translate(-50%, -100%)`;
}

/**
 * reframes each visible label within the graph frame (it must no longer overflow: before,
 * `overflow: hidden` on `.glabels` truncated it at the edge rather than bringing it in),
 * then erases those still overlapping once reframed. The closest to camera wins the overlap
 * (the one the eye follows turning the view); the label of the hovered or selected node, and
 * that of a human, stay visible, overlap or not: highest priority (a human's label must
 * never be erased, the other gives way). Hiding rather than moving: moving would slide the
 * label far from its node, as unreadable as the overlap it corrects.
 */
export function resolveTags(pending, wL, hTotal, hover) {
  const margin = 4;
  for (const p of pending) {
    // the card opens before being measured: open it is much taller, and reframing as well as
    // overlap count its real size.
    if (p.el.classList.contains('carte')) p.el.classList.toggle('hovered', p.key === hover);
    // A session title can be long (the subject of the current thread sometimes appears
    // there): without a bound, it would exceed the frame on one side whatever the reframing.
    // `max-width` truncates it (ellipsis) before measuring, so the following reframing uses
    // a width that can really fit in the frame.
    const capW = Math.max(40, wL - margin * 2 - 14);
    if (p.el.style.maxWidth !== capW + 'px') p.el.style.maxWidth = capW + 'px';
    const w = p.el.offsetWidth || 60;
    const h = p.el.offsetHeight || 16;
    p.w = w; p.h = h;
    p.el.__w = w; p.el.__h = h;   // framing counts labels at their size
    // Reframing: anchoring is bottom-center (translate(-50%, -100%)), so the visible top is
    // y - h and the bottom y.
    const halfW = w / 2;
    if (halfW * 2 + margin * 2 > wL) p.x = wL / 2;    // does not fit even truncated: in the center
    else p.x = Math.min(Math.max(p.x, halfW + margin), wL - halfW - margin);
    p.y = Math.min(Math.max(p.y, h + margin), hTotal - margin);
  }
  // A human's label and that of the hovered node go first, whatever the distance to camera;
  // among the rest, the closest (smallest dCam) goes first and wins overlaps met after it.
  const order = pending.slice().sort((a, b) => {
    const ga = a.hum || a.key === hover, gb = b.hum || b.key === hover;
    if (ga !== gb) return ga ? -1 : 1;
    // an armed wake-up keeps its clock and time, whatever its distance to camera.
    if (!!a.armed !== !!b.armed) return a.armed ? -1 : 1;
    return a.dCam - b.dCam;
  });
  const placed = [];
  const overlaps = (bx) => placed.some(q => !(bx.d < q.g || bx.g > q.d || bx.b < q.h2 || bx.h2 > q.b));
  for (const p of order) {
    let box = { g: p.x - p.w / 2, d: p.x + p.w / 2, h2: p.y - p.h, b: p.y };
    // a card (never hidden) overlapping another shifts above or below its node, at most two
    // heights.
    if (p.el.classList.contains('carte') && overlaps(box)) {
      for (const dy of [p.h + 6, -(p.h + 6), 2 * (p.h + 6), -2 * (p.h + 6)]) {
        const y = Math.min(Math.max(p.y + dy, p.h + margin), hTotal - margin);
        const attempt = { g: box.g, d: box.d, h2: y - p.h, b: y };
        if (!overlaps(attempt)) { p.y = y; box = attempt; break; }
      }
    }
    const keyStroke = overlaps(box);
    const guard = p.hum || p.key === hover;    // never hidden
    p.el.style.opacity = (keyStroke && !guard) ? '0' : '';
    if (!keyStroke || guard) placed.push(box);
    p.el.style.transform = `translate(${Math.round(p.x)}px, ${Math.round(p.y)}px) translate(-50%, -100%)`;
  }
}

/**
 * the labels of the G5 layout, by priority: the human and the hovered node (never hidden),
 * working sessions (always shown), active threads, other threads, sessions at rest. Each
 * tries a few places around its node (above, right, left, below…) and takes the first free
 * one: neither on an already placed label, nor on a plate or the ruler, nor in the panel
 * bars, and, for a session, never on another repository's island. A resting session without
 * place keeps its percentage alone (`seul`); with no place at all, it fades (as before).
 */
export function resolveTagsG5(pending, wL, hTotal, hover, islands) {
  const margin = 4;
  const zone = currentZone(wL, hTotal);
  const capW = Math.max(40, wL - margin * 2 - 14);
  const rank = (p) => labelRankG5({ guard: p.garde, working: p.travaille, active: p.actif,
    armed: p.armed, thread: p.fil });
  for (const p of pending) {
    if (p.el.classList.contains('carte')) p.el.classList.toggle('hovered', p.key === hover);
    if (p.el.style.maxWidth !== capW + 'px') p.el.style.maxWidth = capW + 'px';
    const w = p.el.offsetWidth || 60, hh = p.el.offsetHeight || 16;
    if (p.el.classList.contains('alone')) p.el.__wSeul = w;
    else { p.el.__wPlein = w; p.el.__hPlein = hh; }
    p.h = p.el.__hPlein || hh;
    p.w = p.el.__wPlein || w;
    p.wSeul = p.el.__wSeul || 44;
    p.el.__w = p.w; p.el.__h = p.h;   // for framing
    const n = graph.nodes.get(p.key);
    p.sess = !!(n && n.sess); p.fil = !!(n && n.fil);
    p.repo = p.sess ? repoG5(n) : null;
    p.garde = p.hum || p.key === hover;
    p.travaille = p.sess && !p.el.classList.contains('repos');
    p.actif = p.fil && p.el.classList.contains('fil-actif');
  }
  const order = pending.slice().sort((a, b) => rank(a) - rank(b) || a.dCam - b.dCam);
  const placed = islands.obstacles.slice();
  // the heads of working sessions: nothing is written on them
  for (const p of pending) if (p.sess && p.travaille) placed.push({ g: p.nx - p.r, d: p.nx + p.r, h2: p.ny - p.r, b: p.ny + p.r, tete: p.key });
  const keyStroke = (bx, self) => placed.some((q) => q.tete !== self && !(bx.d < q.g || bx.g > q.d || bx.b < q.h2 || bx.h2 > q.b));
  const within = (bx) => bx.g >= margin && bx.d <= wL - margin && bx.h2 >= zone.haut + margin && bx.b <= hTotal - zone.bas - margin;
  const box = (x, y, w, hh) => ({ g: x - w / 2, d: x + w / 2, h2: y - hh, b: y });
  const positioned = (p, w) => {
    const { nx, ny, r } = p, hh = p.h, e = r + 6;
    const above = box(nx, ny - e, w, hh), right = box(nx + e + w / 2, ny + hh / 2, w, hh),
      left = box(nx - e - w / 2, ny + hh / 2, w, hh), below = box(nx, ny + e + hh, w, hh);
    if (p.fil) return [right, left, above];
    return [above, right, left, below, box(nx + e + w / 2, ny - r / 2, w, hh), box(nx - e - w / 2, ny - r / 2, w, hh),
      box(nx, ny - e - hh - 2, w, hh)];
  };
  for (const p of order) {
    const free = (bx, island) => within(bx) && !keyStroke(bx, p.key) && !(island && p.sess && withSomeoneElse(bx, islands.ellipses, p.repo));
    let bx = null, alone = false;
    if (p.garde) {
      bx = positioned(p, p.w).find((q) => free(q, false)) || box(p.x, p.y, p.w, p.h);
      // within the frame, whatever happens
      const dx = Math.max(margin - bx.g, 0) - Math.max(bx.d - (wL - margin), 0);
      const dy = Math.max(p.h + margin - bx.b, 0) - Math.max(bx.b - (hTotal - margin), 0);
      bx = { g: bx.g + dx, d: bx.d + dx, h2: bx.h2 + dy, b: bx.b + dy };
    } else {
      const cands = positioned(p, p.w);
      bx = cands.find((q) => free(q, true)) || null;
      if (!bx && p.travaille) bx = cands.find((q) => free(q, false)) || cands[0];
      if (!bx && p.sess && p.el.dataset.pct) {
        bx = positioned(p, p.wSeul).slice(0, 4).find((q) => free(q, false)) || null;
        alone = !!bx;
      }
    }
    if (p.el.classList.contains('alone') !== alone) p.el.classList.toggle('alone', alone);
    if (!bx) { p.el.style.opacity = '0'; continue; }
    p.el.style.opacity = '';
    placed.push(bx);
    p.el.style.transform = `translate(${Math.round((bx.g + bx.d) / 2)}px, ${Math.round(bx.b)}px) translate(-50%, -100%)`;
  }
}

/**
 * the label of a session carries its state (dot) and, if it measures its context, its
 * percentage: what reads without hover, hence also with a finger. A working session has a
 * card (mockup M1): name and token curve of the hour, machine and model, hour total and
 * context gauge, edge in the color of its account. Rebuilt only if what it shows changes.
 */
export function sessionTag(el, s) {
  const state = showsHibernatedBadge(s) || s.state === 'hibernated' ? 'hibernated' : sessionState(s);
  const m = s.metrics;
  const cm = liveContextMetrics(s), pct = cm && cm.percent != null ? cm.percent : null;   // none when hibernated
  const em = measureState(cm);   // failure said, cumulative total never a %
  const age = measureAge(cm);       // the label dates its figure
  const act = s.session_id != null ? activitySession(s.session_id) : null;
  const working = !!act && knownState(act.activity) === 'working';
  // a single card shape, at work as at rest; at rest it is greyed (`repos`), the state dot
  // says the rest.
  const sinceJob = working ? null : backgroundJob(s);
  const job = sinceJob === null ? null : sinceJob ? duration(Math.max(0, (Date.now() - Date.parse(sinceJob)) / 1000)) : '';
  // Resolved Odea tier label ("Avancé" / "Advanced"), with exact model + effort on hover;
  // falls back to "Opus 5.5 · high" (model-pure.js) when no level is resolved.
  const pm = modelPill(s.model || (m && m.model), s.effort, s);
  const model = pm ? pm.texte : '';
  const machineName = machineOf(s.agent_handle);
  const account = accountOf(s.agent_type, s.model || (m && m.model));
  readCurves();
  const serieH = graph.courbes ? graph.courbes.get(s.session_id) : null;
  const emptyTime = !serieH || !serieH.some((v) => v > 0);
  // Nothing produced over the last hour: the last known activity (24 h).
  let seriesEntry = serieH, tokens = working || !emptyTime ? tokensPerHourText(act) : '';
  let curveTitle = tp('net.curve_1h');
  if (!working && emptyTime) {
    readCurvesDay();
    const j = graph.courbesJour;
    const sj = j && j.series.get(s.session_id);
    const last = sj ? lastActivity(sj, j.debutMs, DAY_CURVE.pas, Date.now()) : null;
    if (last) {
      seriesEntry = sj;
      curveTitle = tp('net.curve_24h');
      tokens = tp('net.tokens_last_act', { total: kTokens(last.total), d: duration(last.ageMin * 60) });
    } else if (j) tokens = tp('net.no_act_24h');
  } else if (!working && !emptyTime) {
    tokens = tokensPerHourText(act);
  }
  const sig = `${state}|${doSessionName(s)}|${pct}|${em}|${age}|${working}|${tokens}|${model}|${pm ? pm.titre : ''}|${machineName}|${seriesEntry ? seriesEntry.join(',') : ''}|${job}|${detailSig(s)}`;
  if (el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  const tier = pct == null ? '' : pct >= GAUGE_THRESHOLD.haut ? ' haut'
    : pct >= GAUGE_THRESHOLD.moyen ? ' moyen' : '';
  el.classList.add('carte');
  el.classList.toggle('repos', !working);
  // context at the top of the column, in the label
  if (pct != null) el.dataset.pct = String(pct); else delete el.dataset.pct;
  el.style.setProperty('--compte', paletteScene().comptes[account] || paletteScene().comptes.autre);
  appendAll(clear(el), [
    h('span', { class: 'gl-l1' },
      h('span', { class: `gl-st ${state}`, 'aria-hidden': 'true' }),
      h('span', { class: 'gl-name', text: doSessionName(s) }),
      pct != null ? h('span', { class: 'gl-pct', text: `${pct} %`, title: tp('net.ctx_used_tip') }) : null,
      tokensCurve(seriesEntry, curveTitle),
      job !== null ? h('span', { class: 'gl-job', text: job ? `⋯ ${job}` : '⋯',
        title: `${tp('act.thread_bg_job_agents', { agents: doSessionName(s) })} — ${tp('net.bg_job_tip')}` }) : null),
    h('span', { class: 'gl-l2', title: pm ? pm.titre : null, text: [machineName, model].filter(Boolean).join(' · ') }),
    h('span', { class: 'gl-l3' },
      h('span', { class: 'gl-tk', text: tokens === '—' ? '' : tokens }),
      pct != null ? h('span', { class: 'gl-gauge' + (cm && cm.stale ? ' perimee' : tier),
        title: age ? `${tp('ss.ctx_pct', { p: pct })} · ${age}` : tp('ss.ctx_pct', { p: pct }) },
        h('i', { style: `width:${Math.max(3, Math.min(100, pct))}%` }))
        // then the user's decision: a cumulative total does not compare and its total
        // answers nothing: "not measurable".
        : em === 'echec' || em === 'cumul'
          ? h('span', { class: `gl-jg ${em}`, title: contextText(cm),
            text: em === 'cumul' ? tp('ss.ctx_unmeasurable') : contextText(cm) }) : null,
      pct != null && age ? h('span', { class: 'gl-age', text: `${pct} % · ${age}` }) : null),
    // what the tooltip said, visible on opening only.
    h('span', { class: 'gl-more' }, detailsSession(s))]);
}
