/*
 * Agora v2 — thread-prefs.js:
 * Shared leaf helpers for threads: thread icons (`ic`), header tags/pills (`accessPill`,
 * `scopePill`, `spaceHeadPill`, `threadTagsHead`), participation checks (`iTakePart`,
 * `threadWithoutAgent`), browser-local drafts/read-state/tracked-threads/section-folding,
 * waiting line, and the pushpin marks menu (`pin`).
 *
 * Native ES module, no build tool; leaf module imported by thread*.js.
 */

import { $, $$, ago, api, h, HUMAN_TYPE, tag, THREAD_STATE, when } from './core.js';
import { accessLabel, accessTooltip } from './access-pure.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView, spacesCatalogSig } from './context-filter-pure.js';
import { t as tr } from './i18n.js';
import { tn, tp } from './i18n-pure.js';
import { brandItems, brandOf, clickGesture, isFolded, isNew, MARKS, NOTE_MAX,
  seenAfterReading, sinceDays } from './thread-sections-pure.js';

// -- open thread icons, line style (24 x 24) ----------------------------------------------

const STROKES = {
  retour: ['m15 6-6 6 6 6'],
  points: ['M5 12h.01M12 12h.01M19 12h.01'],
  plus: ['M12 5v14M5 12h14'],
  envoi: ['M12 19V5M6 11l6-6 6 6'],
  qui: ['M9 5.8a3.2 3.2 0 1 1 0 6.4 3.2 3.2 0 0 1 0-6.4Z',
    'M3 19c.9-3 3.2-4.5 6-4.5s5.1 1.5 6 4.5M16 6.5a3 3 0 0 1 0 5.6M18 14.8c1.4.6 2.4 2 3 4.2'],
  reveil: ['M12 6a7 7 0 1 1 0 14 7 7 0 0 1 0-14Z', 'M12 9.5V13l2.5 2M5 4 2.5 6.5M19 4l2.5 2.5'],
  balance: ['M12 4v16M7 20h10M5 8h14M5 8l-2.5 6a3 3 0 0 0 5 0zM19 8l-2.5 6a3 3 0 0 0 5 0z'],
  info: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 11v6M12 7.5v.5'],
  eclair: ['M13 3 5 14h6l-1 7 8-11h-6z'],
  bas: ['m6 9 6 6 6-6'],
  croix: ['M6 6l12 12M18 6 6 18'],
  ajout: ['M12 21V4', 'M6.5 9.5 12 4l5.5 5.5', 'M4.5 16v4h15v-4'],
};

export function ic(name) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '16'], ['height', '16'],
    ['aria-hidden', 'true'], ['class', `ic ic-${name}`]]) svg.setAttribute(k, v);
  for (const d of STROKES[name]) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', name === 'points' ? '2.6' : '1.7'], ['stroke-linecap', 'round'],
      ['stroke-linejoin', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

// -- thread tags, pills & predicates ------------------------------------------------------

/** Quiet space badge in the open thread meta bar: resolved labels or dashed "Tous"/"All". */
export function spaceHeadPill(t) {
  const badge = spaceBadgeView(t, 'thread-head', currentSpaces());
  if (!badge) return null;
  return h('span', {
    class: 'tag space-tag' + (badge.isAll ? ' is-all' : ''),
    title: badge.tooltip,
    text: badge.label,
  });
}

export function threadTagsSig(t) {
  const sp = Array.isArray(t.spaces) ? t.spaces.join(',') : '';
  return `${t.state}|${t.tier}|${t.type}|${t.scope}|${t.team_id}|${t.access}|${t.access_editable}|${t.access_reason}|${sp}|${!!t.all_spaces}|${spacesCatalogSig(currentSpaces())}|${tr('threads.tag_open_access')}`;
}

/** Whether a thread belongs to a team (by scope or team_id). */
export function isTeamThread(t) {
  return !!(t && (t.scope === 'team' || t.team_id != null));
}

/** Human-readable team scope label ("Team · <name>" or "Team"). */
export function teamScopeLabel(t) {
  const eq = (t && t.team) || {};
  const name = eq.name || (t && t.team_name) || '';
  return name ? tr('threads.team_badge', { nom: name }) : tr('threads.tag_team');
}

/** The access pill, "Libre" or "Sur invitation", with its tooltip; null for team threads. */
export function accessPill(t) {
  if (isTeamThread(t)) return null;
  const lib = accessLabel(t);
  if (!lib) return null;
  const txt = t.access === 'free' ? tr('threads.tag_open_access') : tr('threads.tag_invite_access');
  return tag(txt, 'acces', accessTooltip(t));
}

/** The scope pill of a shared thread; nothing for a personal thread. */
export function scopePill(t) {
  if (!isTeamThread(t)) return null;
  const eq = t.team || {};
  const name = eq.name || t.team_name || '';
  const org = eq.organization || t.organization_name || '';
  const place = [org, name].filter(Boolean).join(' › ');
  const label = teamScopeLabel(t);
  return tag(label, 'equipe th-team-pill',
    place ? tr('threads.team_tip', { lieu: place }) : tr('threads.team_tip_bare'));
}

/** Tags row under the open thread title (factored out for incremental poll redraws). */
export function threadTagsHead(t, opts) {
  const el = h('div', { class: 'head-tags' },
    t.state !== 'open' ? tag(tr('threads.state_' + t.state) || THREAD_STATE[t.state] || t.state) : null,
    opts && opts.skipScope ? null : scopePill(t),
    accessPill(t),
    h('span', { class: 'mono', text: `#${t.id}` }),
    spaceHeadPill(t));
  el.dataset.sig = threadTagsSig(t);
  return el;
}

/** A thread without agents (humans among themselves). */
export function threadWithoutAgent(t) {
  return !(t.participants || []).some((p) => p.agent_type !== HUMAN_TYPE);
}

/** Whether the current human participates in the thread. */
export function iTakePart(t) {
  if (t.scope === 'team') return !!t.me_participant;
  return (t.participants || []).some((p) => p.agent_type === HUMAN_TYPE);
}

/** "active ..." in the line under the title. */
export function threadEssence(t) {
  return tr('time.active_ago', { ago: ago(t.last_activity_at) });
}

// -- drafts, read state, tracked threads & section folding --------------------------------

const CMP_STORE = 'agora.cmp.';
export function threadDraft(tid) {
  try { return localStorage.getItem(CMP_STORE + tid) || ''; } catch (e) { return ''; }
}
export function keepThread(tid, v) {
  try {
    if (v) localStorage.setItem(CMP_STORE + tid, v);
    else localStorage.removeItem(CMP_STORE + tid);
  } catch (e) { /* in memory */ }
}

function readJson(key, fallback) {
  try { return JSON.parse(localStorage.getItem(key) || 'null') || fallback; } catch (e) { return fallback; }
}
function writeJson(key, v) { try { localStorage.setItem(key, JSON.stringify(v)); } catch (e) { /* memory */ } }
function seenUpTo(tid) { return readJson('agora.vu', {})[tid] || 0; }

export function markSeen(tid, mid) {
  if (!mid) return;
  const seen = readJson('agora.vu', {});
  const after = seenAfterReading(seen[tid], mid);
  if (after !== (seen[tid] || 0)) { seen[tid] = after; writeJson('agora.vu', seen); }
}

/** Writing in the thread counts as reading up to that message. */
export function markRead(tid, mid) { markSeen(tid, mid); }
export function tracked() { return readJson('agora.suivis', []); }
export function isTracking(tid) { return tracked().includes(tid); }
export function toggleTracking(tid) {
  const l = tracked();
  writeJson('agora.suivis', l.includes(tid) ? l.filter((x) => x !== tid) : [...l, tid]);
}

let handleHuman = null;
export function setHuman(login) {
  handleHuman = login ? `${String(login)}@agora` : null;
}
export function getHumanHandle() {
  return handleHuman;
}

/** Does the thread have unread messages (in THIS browser)? */
export function unreadThread(tid, threadOrId) {
  const thread = threadOrId && typeof threadOrId === 'object' ? threadOrId : { last_message_id: threadOrId };
  return isNew(thread, seenUpTo(tid), handleHuman);
}

/** The "new" dot: strong for the user's/followed threads, discreet for others, null if read. */
export function newPill(tid, threadOrId, strong) {
  if (!unreadThread(tid, threadOrId)) return null;
  return h('span', { class: 'nouveau' + (strong ? ' fort' : ''), title: tp('fil.new_since_tip'),
    text: strong ? tr('threads.new_badge') : '' });
}

function prefsSections(screen) { return readJson('agora.sections.' + screen, {}); }
export function foldedSection(s, screen) { return isFolded(s, prefsSections(screen)); }

const TRACES = {
  epingle: ['M10.2 1.6 14.4 5.8 12.9 6.4 10.6 8.7 10.9 11.6 9.9 12.6 7 9.7 3.1 13.6 2.4 12.9 6.3 9 3.4 6.1 4.4 5.1 7.3 5.4 9.6 3.1Z'],
  attente: ['M4 2h8M4 14h8', 'M5 2.2v1.6c0 1.6 3 3 3 4.2 0-1.2 3-2.6 3-4.2V2.2M5 13.8v-1.6c0-1.6 3-3 3-4.2 0 1.2 3 2.6 3 4.2v1.6'],
  fond: ['M8 2.5 14 5.5 8 8.5 2 5.5Z', 'M2 8.5 8 11.5 14 8.5', 'M2 11 8 14 14 11'],
};

function icMark(kind, full) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', '13');
  svg.setAttribute('height', '13');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', 'ic-mark ic-' + kind);
  for (const d of TRACES[kind]) {
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', d);
    p.setAttribute('fill', kind === 'epingle' && full ? 'currentColor' : 'none');
    p.setAttribute('stroke', 'currentColor');
    p.setAttribute('stroke-width', '1.3');
    p.setAttribute('stroke-linejoin', 'round');
    p.setAttribute('stroke-linecap', 'round');
    svg.appendChild(p);
  }
  return svg;
}

function icMarkSection(key) {
  const m = MARKS.find((x) => x.section === key);
  return m ? icMark(m.kind, true) : null;
}

/** Collapsible section header with chevron, mark icon, thread count, and unread dot. */
export function sectionHeader(s, screen, after) {
  const folded = foldedSection(s, screen);
  const point = folded && s.nonLus > 0;
  const b = h('button', { class: 'fsec' + (folded ? ' replie' : ''), type: 'button',
    'aria-expanded': folded ? 'false' : 'true', dataset: { sec: s.cle },
    title: point ? tp('fil.n_unread', { n: s.nonLus, fils: tn('ev.n_threads', s.nonLus) }) : undefined },
  h('span', { class: 'fsec-chevron', 'aria-hidden': 'true', text: folded ? '▸' : '▾' }),
  icMarkSection(s.cle),
  h('span', { class: 'fsec-titre', text: tr('threads.sec_' + s.cle) || s.titre }),
  h('span', { class: 'fsec-n', text: `· ${s.items.length}` }),
  point ? h('span', { class: 'nouveau', 'aria-label': tp('fil.unread') }) : null,
  s.cle === 'calmes' ? h('span', { class: 'fsec-hint', text: '> 24 h' }) : null);
  b.addEventListener('click', () => {
    const p = prefsSections(screen);
    p[s.cle] = !folded;
    writeJson('agora.sections.' + screen, p);
    after();
  });
  return b;
}

/** The waiting line of a "Waiting" thread: the note and since when, or null. */
export function waitingLine(t, cls) {
  if (brandOf(t) !== 'attente') return null;
  const m = (t && t.mark) || {};
  const at = m.since || m.depuis;
  const since = sinceDays(at, Date.now());
  return h('div', { class: cls, title: at ? tp('fil.waiting_since', { quand: when(at) }) : undefined },
    h('span', { class: 'note', text: m.note ? tp('fil.waiting_for_note', { note: m.note }) : tp('fil.waiting_lower') }),
    since ? h('span', { class: 'depuis', text: since }) : null);
}

// -- the pushpin marks menu ---------------------------------------------------------------

let markMenu = null;

function closeMenuMark(renderFocus) {
  if (!markMenu) return;
  const { el, ancre: anchor } = markMenu;
  markMenu = null;
  el.remove();
  if (anchor.isConnected) {
    anchor.setAttribute('aria-expanded', 'false');
    if (renderFocus) anchor.focus();
  }
}
document.addEventListener('click', (ev) => {
  if (markMenu && !markMenu.el.contains(ev.target) && !markMenu.ancre.contains(ev.target)) {
    closeMenuMark(false);
  }
});
window.addEventListener('resize', () => closeMenuMark(false));
document.addEventListener('scroll', (ev) => {
  if (markMenu && !markMenu.el.contains(ev.target)) closeMenuMark(false);
}, true);

function placeMenuMark(el, anchor) {
  const r = anchor.getBoundingClientRect();
  const width = Math.min(280, window.innerWidth - 16);
  el.style.setProperty('width', `${width}px`);
  const left = Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8));
  const top = el.offsetHeight || 160;
  let y = r.bottom + 4;
  if (y + top > window.innerHeight - 8 && r.top - top - 4 > 8) y = r.top - top - 4;
  el.style.setProperty('left', `${left}px`);
  el.style.setProperty('top', `${Math.max(8, y)}px`);
}

function openMenuMark(anchor, t, putDown) {
  closeMenuMark(false);
  const currentOne = brandOf(t);
  const el = h('div', { class: 'gs-menu mq-menu', role: 'menu', 'aria-label': tp('fil.thread_mark') },
    h('div', { class: 'gs-menu-title', text: tp('fil.thread_mark') }));
  const status = h('div', { class: 'gs-help err', role: 'status' });
  const act = async (kind, note) => {
    status.textContent = '';
    el.classList.add('busy');
    try {
      await putDown(kind, note);
      closeMenuMark(false);
    } catch (e) {
      el.classList.remove('busy');
      if (e.status !== 401) status.textContent = (e.body && e.body.why) || tp('fil.gesture_refused');
    }
  };
  const field = h('input', { class: 'mq-note', type: 'text', maxlength: String(NOTE_MAX),
    placeholder: tp('fil.waiting_ph'), 'aria-label': tp('fil.waiting_aria'),
    value: (t.mark && t.mark.note) || '' });
  const validate = h('button', { class: 'chip on', type: 'button', text: tp('fil.set') });
  const formNote = h('div', { class: 'mq-form', hidden: true }, field,
    h('div', { class: 'mq-form-act' }, validate,
      h('span', { class: 'mq-compte', text: tp('fil.chars_at_most', { max: NOTE_MAX }) })));
  validate.addEventListener('click', () => act('attente', field.value));
  field.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); act('attente', field.value); }
  });
  for (const it of brandItems(currentOne)) {
    const b = h('button', { class: 'gs-item mq-item' + (it.coche ? ' coche' : ''), type: 'button',
      role: 'menuitemradio', 'aria-checked': it.coche ? 'true' : 'false' },
    h('span', { class: 'gs-label' }, it.kind ? icMark(it.kind, true) : null, it.geste,
      it.coche ? h('span', { class: 'mq-coche', text: '✓', 'aria-hidden': 'true' }) : null),
    h('span', { class: 'gs-help', text: it.aide }));
    b.addEventListener('click', () => {
      const k = clickGesture(it);
      if (k === 'attente') {
        formNote.hidden = false;
        placeMenuMark(el, anchor);
        field.focus();
        return;
      }
      act(k, null);
    });
    el.appendChild(b);
    if (it.kind === 'attente') el.appendChild(formNote);
  }
  el.appendChild(status);
  el.addEventListener('click', (ev) => ev.stopPropagation());
  el.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); closeMenuMark(true); return; }
    if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return;
    const items = $$('.mq-item', el);
    const i = items.indexOf(document.activeElement);
    if (i < 0 && document.activeElement === field) return;
    ev.preventDefault();
    const j = ev.key === 'ArrowDown' ? (i + 1) % items.length : (i - 1 + items.length) % items.length;
    items[j].focus();
  });
  document.body.appendChild(el);
  markMenu = { el, ancre: anchor };
  anchor.setAttribute('aria-expanded', 'true');
  placeMenuMark(el, anchor);
  const first = $('.mq-item.coche', el) || $('.mq-item', el);
  if (first) first.focus({ preventScroll: true });
}

/** The pushpin of a thread row opening the marks menu. */
export function pin(tid, t) {
  const kind = brandOf(t);
  const name = { epingle: 'fil.mark_pinned', attente: 'fil.mark_waiting', fond: 'fil.mark_background' }[kind];
  const label = kind ? tp('fil.mark_of', { nom: tp(name) }) : tp('fil.mark_thread');
  const s = h('span', { class: 'tpin' + (kind ? ` on mq-${kind}` : ''), role: 'button', tabindex: '0',
    'aria-haspopup': 'menu', 'aria-expanded': 'false', 'aria-label': label, title: label },
  icMark(kind || 'epingle', !!kind));
  const putDown = async (k, note) => {
    if (k === null) await api('DELETE', `/api/v3/ui/threads/${tid}/pin`);
    else await api('PUT', `/api/v3/ui/threads/${tid}/pin`, { kind: k, note: k === 'attente' ? note : null });
  };
  const toggle = (ev) => {
    ev.stopPropagation();
    ev.preventDefault();
    if (markMenu && markMenu.ancre === s) { closeMenuMark(true); return; }
    openMenuMark(s, t, putDown);
  };
  s.addEventListener('click', toggle);
  s.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' || ev.key === ' ' || ev.key === 'ArrowDown') toggle(ev);
  });
  return s;
}
