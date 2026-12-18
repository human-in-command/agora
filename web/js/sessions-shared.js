/*
 * Odea v2 — sessions-shared.js:
 * shared visual helpers for the Sessions screen (tints, context ring, gauges, tags, thread
 * links, selection checkboxes, metadata formatters) used by sessions-cards.js and
 * sessions-tables.js.
 *
 * Native ES module, no build tool; imported by sessions.js, sessions-cards.js, and
 * sessions-tables.js.
 */

import { tp } from './i18n-pure.js';
import { editorialSlotColors, SESSION_STATE, h, hasRepo, doSessionName, textPresence, tag,
  toolName } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { endEffect, endText } from './session-actions.js';
import { handoffTag, noHandoffCause, successorOf } from './handoff-pure.js';
import { tags as autoTags } from './auto-handoff-pure.js';
import { hibernatedContextView, isHibernatedSession } from './warm-hibernate-pure.js';
import { sessionInitials } from './machines-pure.js';
import { blockedText } from './core-pure.js';
import { repoBase, createTints, LIGHT_BACKGROUNDS, DARK_BACKGROUNDS, sessionFold } from './tints-pure.js';
import { activitySession } from './activity.js';
import { duration, timePart } from './activity-pure.js';
import { toggleSelection, shownState, selectionState, endException, shortenedThreads,
  contextTooLarge, ALERT_THRESHOLD, contextGauge, workGauge, ringLevel, maxText } from './sessions-pure.js';

export const END_KEYS = {
  detached: 'ss.fin_ended',
  expired: 'ss.fin_expired',
  restarted: 'ss.fin_relaunched',
  token_revoked: 'ss.fin_revoked',
};

export const endLabel = (reason) => (END_KEYS[reason] ? tp(END_KEYS[reason]) : reason || tp('ss.fin_ended'));

export const V2_STATE = {
  get ecoute() { return SESSION_STATE.ecoute; },
  get occupee() { return SESSION_STATE.occupee; },
  get sans_reponse() { return SESSION_STATE.sans_reponse; },
  get injoignable() { return SESSION_STATE.injoignable; },
  get tour() { return tp('ss.state_turn'); },
};

export const CAUSE = {
  get injoignable() { return tp('ss.reason_unreach'); },
  get sans_fil() { return tp('ss.reason_no_thread'); },
};

let slots = new Map();
let colors = new Map();
// The color of a session, that of its messages in a thread (shade of the base of its
// repository, free color or slot, contrasted for each theme): registers reset when slots,
// colors or sessions change, shades assigned by session number (stable from one sort or view
// to another).
const tints = createTints((i, pal) => sessionFold(i, DARK_BACKGROUNDS, pal), DARK_BACKGROUNDS, editorialSlotColors);
const lightTints = createTints((i, pal) => sessionFold(i, LIGHT_BACKGROUNDS, pal), LIGHT_BACKGROUNDS, editorialSlotColors);
let tintsKey = null;

/** Updates the repository palette slots and free colors read from overview. */
export function setSessionPalette(nextSlots, nextColors) {
  slots = nextSlots;
  colors = nextColors;
}

export const pct = (s) => (s && s.metrics && s.metrics.percent != null ? s.metrics.percent : null);

/** The base of a repository: its free color, else its slot; null without a slot. */
export const repoBaseValue = (repoName) => (slots.has(repoName) ? repoBase({ slot: slots.get(repoName), hex: colors.get(repoName) }) : null);

export function setTints(sessions) {
  const withSlot = sessions.filter((s) => s.code && slots.has(s.repo)).sort((a, b) => a.id - b.id);
  const key = JSON.stringify([[...slots], [...colors], withSlot.map((s) => s.id)]);
  if (key === tintsKey) return;
  tintsKey = key;
  const t = { slots: Object.fromEntries(slots), colors: Object.fromEntries(colors), takeovers: {} };
  tints.poser(t); lightTints.poser(t);
  for (const s of withSlot) { tints.couleur(s.code, s.repo); lightTints.couleur(s.code, s.repo); }
}

/** The items of a line, the missing ones left out, a dot between them. */
export function dotted(items) {
  return items.filter(Boolean).flatMap((x, i) => (i ? [' · ', x] : [x]));
}

export function repo(s) {
  return hasRepo(s.repo) ? s.repo : tp('ss.no_repo');
}

/**
 * Machine · tool · origin, the grey line under the name ("successor of X" for the successor
 * of a handoff).
 */
export function greyedMeta(s, next) {
  const addr = formatAgentAddress(s, { includeId: false })
    || [s.machine || '—', toolName(s.tool || s.agent_type)].filter(Boolean).join(' · ');
  return [addr,
    s.origin && s.origin.agora ? tp('ss.origin_launched') : tp('ss.origin_external'), successorOf(s), next].filter(Boolean).join(' · ');
}

export function originTitle(s) {
  if (!s.origin || !s.origin.agora) return tp('ss.origin_external_tip');
  // The sessions view carries no action id (origin is {agora} only): never print "undefined".
  if (s.origin.action_id == null) return tp('ss.origin_launched_tip');
  return s.origin.requester
    ? tp('ss.origin_agora_by', { id: s.origin.action_id, par: s.origin.requester })
    : tp('ss.origin_agora', { id: s.origin.action_id });
}

export function nameTitle(s) {
  const addr = formatAgentAddress(s, { shortModel: false });
  const ref = `${s.handle}#${s.code} · ${tp('ss.session_n', { id: s.id })}`;
  return [addr || ref, addr ? ref : null, blockedText(s), s.waiting, textPresence(s),
    originTitle(s)].filter(Boolean).join('\n');
}

/**
 * the sentence "what to expect" from the tool, in small under the card name: only what is
 * out of the ordinary: "wakes by itself at each message" is the norm of spawned tools (the
 * same sentence, reread from the server), it would repeat on each card; the name tooltip and
 * the Machines Know-how keep it for all.
 */
const ORDINARY_WAITINGS = new Set([
  'wakes automatically on every message',
  'se réveille seul à chaque message',
]);

export function waitingLine(s) {
  return s.waiting && !ORDINARY_WAITINGS.has(s.waiting)
    ? h('small', { class: 'ss-waiting', text: s.waiting }) : null;
}

/** the red mark next to the name: context beyond the threshold. */
export function contextMarker(s) {
  return contextTooLarge(s)
    ? h('i', { class: 'ss-alert', role: 'img', 'aria-label': tp('ss.ctx_over_alert', { seuil: ALERT_THRESHOLD }),
      title: tp('ss.ctx_over_alert', { seuil: ALERT_THRESHOLD }) }) : null;
}

/** A named and figured gauge: name, bar, figure (tooltip = detail). */
function namedGauge(kind, j) {
  return h('span', { class: `ss-jg ${kind} ${j.niveau}`, title: j.titre, role: 'img',
    'aria-label': `${j.nom} ${j.texte}` },
  h('span', { class: 'ss-jg-n', text: j.nom }),
  h('span', { class: 'ss-jg-b', 'aria-hidden': 'true' }, h('i', { style: `width:${Math.round(j.part * 1000) / 10}%` })),
  h('span', { class: 'ss-jg-v', text: j.texte }));
}

/**
 * the two gauges, at the same place on each card: "Work" (minutes of the last hour) and
 * "Context" (window fill); a gauge without a measure is left out, and all of them on a session
 * nothing reaches any more.
 */
export function gauges(s) {
  // A hibernated session holds only its handoff note: no live context share (#1039).
  if (isHibernatedSession(s)) return [namedGauge('contexte', hibernatedContextView())];
  if (shownState(s) === 'injoignable') return null;
  const a = activitySession(s.id);
  const jt = workGauge(a ? timePart(a) : null);
  if (a && a.last_hour && Number.isFinite(a.last_hour.working_seconds)) {
    jt.titre = tp('ss.worked_dur', { d: duration(a.last_hour.working_seconds) });
  }
  const m = s.metrics;
  const jc = contextGauge(m);
  if (m && m.context_max && jc.part) jc.titre += `\n${tp('ss.window_of', { max: maxText(m.context_max) })}`;
  return [jc.niveau !== 'inconnu' ? namedGauge('contexte', jc) : null, jt.niveau !== 'inconnu' ? namedGauge('travail', jt) : null];
}

/**
 * The exception tags: end requested, end impossible, end in Odea only, handoff, compaction
 * requested; null without exception.
 */
export function tags(s, short, endRequested) {
  const e = endEffect(s);
  const l = [];
  if (endRequested(s)) l.push(tag(short ? tp('ss.tag_end_req_short') : tp('ss.tag_end_req_long'), 'ok', e.long));
  else if (endException(e.mode)) l.push(tag(short ? tp('ss.tag_agora_only') : endException(e.mode), 'nonoff', e.long));
  else if (!e.actif) l.push(tag(short ? tp('ss.tag_cant_end') : tp('ss.end_prefix', { texte: endText(e) }), 'nonoff', endText(e)));
  const r = handoffTag(s.handoff);
  if (r) l.push(tag(r.texte, 'nonoff', r.titre));
  // "auto handoff".
  for (const a of autoTags(s)) l.push(tag(a.texte, 'nonoff', a.titre));
  if (s.compaction_requested != null) {
    l.push(tag(tp('ss.tag_compact'), 'nonoff', tp('ss.tag_compact_tip')));
  }
  return l.length ? h('span', { class: 'ss-tags' }, l) : null;
}

/**
 * The ring: context as an arc (repository slot, amber from 50%, red beyond 85%), initials in
 * the session color, state as a dot.
 */
export function ring(s) {
  const hib = isHibernatedSession(s);
  const p = (s.ended_at || hib) ? null : pct(s);
  const e = hib ? 'hibernee' : s.ended_at ? 'terminee' : shownState(s);
  const base = repoBaseValue(s.repo);
  const c = base && s.code
    ? `--c:${base};--sess:${tints.couleur(s.code, s.repo)};--sess-light:${lightTints.couleur(s.code, s.repo)}`
    : null;
  const state = hib ? tp('wh.badge') : s.ended_at ? tp('ss.fin_ended') : V2_STATE[e];
  return h('span', { class: `ss-o ${ringLevel(p)}${c ? ' teinte' : ''}`, style: `--p:${p ?? 0}${c ? `;${c}` : ''}`,
    role: 'img', 'aria-label': p != null ? `${state}, ${tp('ss.ctx_pct', { p })}` : state,
    title: p != null ? `${state} · ${tp('ss.ctx_pct', { p })}` : `${state} · ${tp('ss.ctx_unmeasured_tip')}` },
  h('span', { class: 'ss-o-i', text: sessionInitials(doSessionName(s)) }),
  h('i', { class: `ss-o-e ${e}` }));
}

/** The names of open threads, as pills; "no open thread" otherwise. */
export function linksThreads(fo, max) {
  if (!fo.length) return [h('span', { class: 'ss-aucun', text: tp('ss.no_open_thread') })];
  const { visibles: visible, reste: remainder } = shortenedThreads(fo, max);
  return [...visible.map((f) => h('a', { class: 'ss-thread', href: `/threads/${f.id}`, title: `#${f.id} ${f.subject}` },
    h('span', { text: f.subject || tp('ss.thread_n', { id: f.id }) }))), remainder ? h('span', { class: 'ss-threads-more', text: `+${remainder}` }) : null];
}

/**
 * a "select all" box on `lines`: indeterminate state if only part is, disabled without a
 * checkable session. `label`: what it says (list, column or machine).
 */
export function allSlot(lines, label, ctx) {
  const e = selectionState(lines, ctx.selected, ctx.checkable);
  const box = h('input', { type: 'checkbox', class: 'ss-slot', checked: e.etat === 'toutes',
    disabled: !e.cochables, 'aria-label': label,
    title: e.cochables ? `${label} (${tp('ss.n_of_m', { n: e.cochees, m: e.cochables })})`
      : tp('ss.none_selectable') });
  box.indeterminate = e.etat === 'partielle';
  box.addEventListener('click', (ev) => ev.stopPropagation());
  box.addEventListener('change', () => {
    const after = toggleSelection(lines, ctx.selected, ctx.checkable);
    ctx.selected.clear();
    for (const id of after) ctx.selected.add(id);
    ctx.render();
  });
  return { box, e };
}

export function sessionSlot(s, ctx) {
  const e = endEffect(s);
  const ok = ctx.checkable(s);
  const box = h('input', { type: 'checkbox', class: 'ss-slot', checked: ctx.selected.has(s.id),
    disabled: !ok, 'aria-label': tp('ss.select_aria', { nom: doSessionName(s) }),
    title: ok ? [e.actif ? tp('ss.end_colon', { long: e.long }) : tp('ss.end_prefix', { texte: endText(e) }),
      noHandoffCause(s) ? tp('ss.handoff_reason', { raison: noHandoffCause(s) }) : tp('ss.can_handoff')].join(' · ')
      : ctx.endRequested(s) ? tp('ss.end_already_req') : tp('ss.end_cap_prefix', { texte: endText(e) }) });
  box.addEventListener('change', () => {
    if (box.checked) ctx.selected.add(s.id); else ctx.selected.delete(s.id);
    ctx.render();
  });
  return box;
}
