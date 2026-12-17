// @ts-check
/*
 * Odea v2 — decks-remarks-pure.js: the threads of remarks on a deck: their resolution, the margins they sit in,
 * and the agent's view of them.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { parisDayKey, parisParts } from './formats-pure.js';
import { lines } from './decks-blocks-pure.js';
import { CITATION_MAX, squeeze, tighten } from './decks-anchors-pure.js';

/**
 * The margin cards, in list order (chronological): one per global remark (`global`), one per
 * block remark without passage (`bloc`), one per passage (`passage`): remarks of one block
 * with the same quote (spaces ignored) follow one another, the first on top, the others as
 * replies. The passage takes the anchor and version of the first; it is only changed if all
 * say so.
 */
export function remarkThreads(remarks) {
  const threads = [];
  const byKey = new Map();
  for (const r of remarks || []) {
    if (!r) continue;
    if (r.block == null) { threads.push({ cle: `g${r.id}`, genre: 'global', bloc: null, ancre: null, etat: null, version: null, remarques: [r] }); continue; }
    const c = r.anchor ? squeeze(r.anchor.quote).t : '';
    if (!c) { threads.push({ cle: `b${r.id}`, genre: 'bloc', bloc: r.block, ancre: null, etat: null, version: null, remarques: [r] }); continue; }
    const key = `p${r.block}|${c}`;
    let f = byKey.get(key);
    if (!f) {
      f = { cle: key, genre: 'passage', bloc: r.block, ancre: r.anchor, etat: null, version: r.anchor_version ?? null, remarques: [] };
      byKey.set(key, f);
      threads.push(f);
    }
    f.remarques.push(r);
  }
  for (const f of byKey.values()) {
    // The thread card is local to the margin; the anchor state it shows comes from the API.
    const alive = f.remarques.find((r) => r.anchor_state !== 'modified');
    f.etat = alive ? (alive.anchor_state || 'intact') : 'modified';
  }
  for (const f of threads) Object.assign(f, resolutionResult(f.remarques));
  return threads;
}


/**
 * "Resolved": `resoluble`, the server says the state of each remark (v67); `resolue`, all
 * are, by whom and when, the most recent.
 */
export function resolutionResult(remarks) {
  const rs = remarks || [];
  const resolvable = rs.length > 0 && rs.every((r) => r && 'resolved_at' in r);
  const resolved = resolvable && rs.every((r) => !!r.resolved_at);
  let der = null;
  if (resolved) for (const r of rs) if (!der || String(r.resolved_at) > String(der.resolved_at)) der = r;
  return { resoluble: resolvable, resolue: resolved, resolue_par: der ? der.resolved_by : null, resolue_le: der ? der.resolved_at : null };
}


/** The action of a card, remark by remark: those not already in the targeted state. */
export function toResolve(remarks, action) {
  return (remarks || []).filter((r) => r && 'resolved_at' in r && (action === 'resolve' ? !r.resolved_at : !!r.resolved_at)).map((r) => r.id);
}


export const resolutionPath = (tid, rid, action) => `/api/v3/ui/threads/${tid}/remarks/${rid}/${action === 'reopen' ? 'reopen' : 'resolve'}`;


/** The folded line of a resolved card; `quand`: the date already put into words. */
export const resolvedLabel = (par, whenAt) => (par ? tp('trv.resolved_by', { par }) : tp('trv.resolved')) + (whenAt ? ` · ${whenAt}` : '');


/**
 * The body of a remark: its text, and the anchor of the passage it targets if any. Optional
 * `opts` (`silent`, `auto_resume`) for the quiet pass.
 */
export function remarkBody(text, anchor, opts = null) {
  const body = { body: String(text || '').trim() };
  if (anchor && anchor.quote) body.anchor = { quote: anchor.quote, before: anchor.before || '', after: anchor.after || '' };
  if (opts && opts.silent) body.silent = true;
  if (opts && opts.auto_resume) body.auto_resume = true;
  return body;
}


export const quoteTooLong = (anchor) => !!anchor && String(anchor.quote || '').length > CITATION_MAX;


export const tooLongLabel = () => tp('trv.passage_too_long');


export const modifiedLabel = (v) => (v == null ? '' : tp('trv.since_version', { v }));


export const messagesLabel = (n) => tn('fl.msgs', n);


/**
 * The top of each margin card (same order as `items`): each facing its passage (`y`), global
 * ones on top, none above `plancher`, `ecart` between two. The `actif` card is exactly
 * facing; earlier ones go up above it, later ones go down. `garder` (an input open in the
 * active card): it no longer moves when the earlier ones do not fit; they go up in cascade
 * and only those hitting `plancher` overlap, far from the input.
 */
export function placeMargin(items, floorValue, gap = 10, keep = false) {
  const order = items.map((x, i) => ({ ...x, i, y: x.glob ? floorValue : Math.max(x.y, floorValue) }))
    .sort((a, b) => (a.glob !== b.glob ? (a.glob ? -1 : 1) : (a.y - b.y) || (a.i - b.i)));
  const tops = order.map((x) => x.y);
  const goDown = (de) => {
    for (let k = Math.max(1, de); k < order.length; k++) tops[k] = Math.max(order[k].y, tops[k - 1] + order[k - 1].h + gap);
  };
  const iAt = order.findIndex((x) => x.actif);
  if (iAt > 0) {
    goDown(iAt + 1);
    for (let k = iAt - 1; k >= 0; k--) tops[k] = Math.min(order[k].y, tops[k + 1] - order[k].h - gap);
    if (keep) { for (let k = 0; k < iAt && tops[k] < floorValue; k++) tops[k] = floorValue; } else if (tops[0] < floorValue) { tops[0] = floorValue; goDown(1); }
  } else goDown(1);
  const out = new Array(items.length);
  order.forEach((x, k) => { out[x.i] = tops[k]; });
  return out;
}


/**
 * The number of remarks under each title: `titres`, the place of each title in the text
 * (increasing); `places`, [{pos, n}]. Before the first title, under the first.
 */
export function remarksByTitle(titles, positioned) {
  const n = titles.map(() => 0);
  if (!titles.length) return n;
  for (const p of positioned || []) {
    let k = 0;
    while (k + 1 < titles.length && titles[k + 1] <= p.pos) k++;
    n[k] += p.n;
  }
  return n;
}


/**
 * What the agent rereads of a remark (`odea travail lire`, connector): "── remarque #id ·
 * who · HH:MM", the targeted passage ("· passage changed" if it cannot be found), the text.
 */
export function agentView(r, now = new Date()) {
  const a = r.author || {};
  const name = a.session_role || a.session_code;
  const who = `${a.handle || a.name || '?'}${name ? ` « ${name} »` : ''}`;
  const d = r.created_at ? new Date(r.created_at) : null;
  let hm = '?';
  if (d && !Number.isNaN(d.getTime())) {
    const p = parisParts(d);
    hm = `${p.hour}:${p.minute}`;
    if (parisDayKey(d) !== parisDayKey(now)) hm = `${p.day}/${p.month} ${hm}`;
  }
  const lines = [`── remarque #${r.id} · ${who} · ${hm}${r.resolved_at ? ' (résolue)' : ''}`];
  if (r.anchor && r.anchor.quote) lines.push(`sur « ${tighten(r.anchor.quote)} »${r.anchor_state === 'modified' ? ' · passage modifié' : ''}`);
  lines.push(r.body || '');
  return lines;
}
