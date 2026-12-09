/*
 * Agora v2 — the user's interface, core.js:
 * the shared core: DOM tools (`h`, `$`), Paris times, labels, identity and name of a
 * session, its four states, API calls.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { shouldRenavigateSamePath } from './anchor-pure.js';
import { parisDayKey, formatDayMonth, formatHourMinute, formatHourMinuteSecond } from './formats-pure.js';
import { appEl, current, docRef, showLock, threadId } from './state.js';
import { mergeScopes, actionScope, affectedViews } from './change-pure.js';
import { createTints, LIGHT_BACKGROUNDS, DARK_BACKGROUNDS, sessionFold } from './tints-pure.js';
import { probeDelay, actionFailure, unavailable, bannerText } from './reconnect-pure.js';
import { createReader, parisDateTime, now, recordServerClock } from './core-pure.js';
import { displayName } from './sessions-pure.js';
import { externalAgentAddress, externalAgentDisplayName, isExternalAgent } from './agent-name-pure.js';
import { briefLabel, modelPill } from './model-pure.js';
import { OUTILS as TOOLS } from './outils.js';
import { recordCallFront } from './telemetry.js';
import { loadFilter, withContextParam } from './context-filter-pure.js';

// The server clock, read from the `Date` headers of `call()`: views that date ("… ago") read
// it through `maintenant`.
export { now, recordServerClock };
// -- tools -------------------------------------------------------------------

export const $ = (sel, root) => (root || document).querySelector(sel);
export const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));

/** h('div', {class: 'x', onclick: fn}, 'text', otherNode, [list], null) */
export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'text') el.textContent = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else if (k === 'style') {
      // CSP `style-src 'self'` (ui.py): the browser ignores the style attribute set by
      // setAttribute; declarations passed through the CSSOM do get through. `v`:
      // "property:value; property:value".
      for (const decl of String(v).split(';')) {
        const i = decl.indexOf(':');
        if (i > 0) el.style.setProperty(decl.slice(0, i).trim(), decl.slice(i + 1).trim());
      }
    }
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, String(v));
  }
  appendAll(el, children);
  return el;
}

// -- copy -------------------------------------------------------------------------------

/**
 * Copies `texte` to the clipboard; returns true if done. First the clipboard API (secure
 * context, on a user gesture); refused or absent, the classic fallback: an off-screen,
 * selected `textarea` and `execCommand('copy')`.
 */
export async function copyText(text) {
  try {
    if (navigator.clipboard && navigator.clipboard.writeText && window.isSecureContext !== false) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch (e) { /* refused: the fallback */ }
  const ta = h('textarea', { class: 'copy-fold', readonly: true, 'aria-hidden': 'true', tabindex: '-1' });
  ta.value = text;
  document.body.appendChild(ta);
  let ok = false;
  try {
    ta.select();
    ta.setSelectionRange(0, text.length);
    ok = document.execCommand('copy');
  } catch (e) { ok = false; }
  ta.remove();
  return ok;
}

/**
 * The "Copy" button of a block: `texte()` returns what it copies. It says "Copied" for 1.5
 * s, or "Copy refused" for 3 s if the browser refuses.
 */
export function copyButton(text, tagLabel) {
  const b = h('button', { class: 'copy-b', type: 'button', text: tp('common.copy'), title: tagLabel || tp('common.copy'),
    'aria-label': tagLabel || tp('common.copy') });
  let timer = null;
  b.addEventListener('pointerdown', (ev) => ev.stopPropagation());
  b.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    ev.preventDefault();
    const ok = await copyText(text());
    clearTimeout(timer);
    b.textContent = ok ? tp('common.copied') : tp('common.copy_denied');
    b.classList.toggle('ok', ok);
    b.classList.toggle('refus', !ok);
    if (!ok) b.title = tp('common.copy_denied_full');
    timer = setTimeout(() => {
      b.textContent = tp('common.copy');
      b.classList.remove('ok', 'refus');
      b.title = tagLabel || tp('common.copy');
    }, ok ? 1500 : 3000);
  });
  return b;
}

/** A brief notice at the bottom of the screen: "Text copied", or the refusal. */
export function copyNotice(ok) {
  for (const x of document.querySelectorAll('.copy-notice')) x.remove();
  const a = h('div', { class: 'copy-notice' + (ok ? '' : ' refus'), role: 'status',
    text: ok ? tp('common.text_copied') : tp('common.copy_denied_full') });
  document.body.appendChild(a);
  setTimeout(() => a.remove(), ok ? 1600 : 3500);
}

const SVG_NS = 'http://www.w3.org/2000/svg';

/**
 * Builds an accessible inline SVG icon from one or more path `d` strings.
 * Options: `viewBox` (default `'0 0 16 16'`), `size` (optional width/height),
 * `className`, `strokeWidth` (when set, strokes paths with `currentColor` and `fill="none"`).
 */
export function svgIcon(paths, opts = {}) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', opts.viewBox || '0 0 16 16');
  if (opts.size !== undefined && opts.size !== null) {
    svg.setAttribute('width', String(opts.size));
    svg.setAttribute('height', String(opts.size));
  }
  svg.setAttribute('aria-hidden', 'true');
  if (opts.className) svg.setAttribute('class', opts.className);
  const list = Array.isArray(paths) ? paths : [paths];
  for (const d of list) {
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', d);
    if (opts.strokeWidth !== undefined && opts.strokeWidth !== null) {
      p.setAttribute('fill', 'none');
      p.setAttribute('stroke', 'currentColor');
      p.setAttribute('stroke-width', String(opts.strokeWidth));
      p.setAttribute('stroke-linejoin', 'round');
      p.setAttribute('stroke-linecap', 'round');
    }
    svg.appendChild(p);
  }
  return svg;
}

export function appendAll(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false) continue;
    if (Array.isArray(c)) appendAll(el, c);
    else el.appendChild(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

export function clear(el) { while (el.firstChild) el.removeChild(el.firstChild); return el; }

/**
 * Writes a text only if it changes: the finest fingerprint, the DOM does not move for an
 * identical value.
 */
export function ifText(el, text) { if (el && el.textContent !== text) el.textContent = text; }

export function plural(n, one, many) { return `${n} ${n > 1 ? (many || one + 's') : one}`; }

// -- times (always Paris, presentation according to the language) ----------------

export const fmtHM = { format: (d) => formatHourMinute(d) };
export const fmtHMS = { format: (d) => formatHourMinuteSecond(d) };

export function parse(iso) {
  if (!iso) return null;
  // The server returns microseconds: some browsers only read 3 digits.
  const d = new Date(String(iso).replace(/(\.\d{3})\d+/, '$1'));
  return isNaN(d) ? null : d;
}

/** "18:02" the same day, otherwise "24/09 18:02" (FR) / "09/24 06:02 PM" (EN), Paris time. */
export function when(iso) {
  const d = parse(iso);
  if (!d) return '—';
  const same = parisDayKey(d) === parisDayKey(new Date());
  return same ? formatHourMinute(d) : `${formatDayMonth(d)} ${formatHourMinute(d)}`;
}

/**
 * Always "DD/MM HH:MM" (Paris time), even the same day, for documents and decks not yet
 * decided in the thread view.
 */
export const timeDateWhen = parisDateTime;

export function span(seconds) {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 120) return `${m} min`;
  const hrs = Math.floor(m / 60);
  if (hrs < 48) return `${hrs} h`;
  return `${Math.floor(hrs / 24)} ${tp('time.days_suffix')}`;
}

/**
 * The age, in seconds, of an ISO date according to the server clock; null without a readable
 * date.
 */
export function ageS(iso) {
  const d = parse(iso);
  return d ? Math.max(0, (now() - d.getTime()) / 1000) : null;
}

/**
 * The last sign of life of a session: the most recent of its pulse (Claude relay, ZCode
 * standby) and its last call; 0 during a stream wait. The only date of "seen … ago", in
 * Network as in Sessions (which read the last turn or message: "2 d" for a session seen 26
 * min earlier).
 */
export function lifeAgeS(s) {
  const until = parse(s.waiting_until);
  if (until && until.getTime() > now()) return 0;
  const v = [ageS(s.last_pulse_at), ageS(s.last_seen_at)].filter((x) => x !== null);
  return v.length ? Math.min(...v) : Infinity;
}

/** "seen 26 min ago" from `lifeAgeS`, whatever the state. */
export function viewText(s) {
  const age = lifeAgeS(s);
  return age === Infinity ? tp('core.no_pulse') : age < 45 ? tp('core.pulse_now') : tp('core.pulse_ago', { span: span(age) });
}

/**
 * Since when there has been no news of a session that is not listening: a fact, not a state
 * ("seen 86 min ago"). null when it is listening or working.
 */
export function agoView(s) {
  if (s.state === 'listening' || s.state === 'busy') return null;
  return viewText(s);
}

export function ago(iso) {
  const d = parse(iso);
  if (!d) return tp('time.never');
  // According to the server clock (the offset read from responses), since the phone clock
  // can drift.
  const s = (now() - d.getTime()) / 1000;
  return s < 45 ? tp('time.just_now') : tp('time.ago', { span: span(s) });
}

// -- labels --------------------------------------------------------------------------------

// The states of a session: four, see `sessionState`.
export const TIER = {
  get fresh() { return tp('core.palier_frais'); },
  get warm() { return tp('core.palier_tiede'); },
  get cold() { return tp('core.palier_froid'); },
  get archived() { return tp('core.palier_archive'); },
};
export const THREAD_STATE = {
  get open() { return tp('core.thread_open'); },
  get closed() { return tp('core.thread_closed'); },
  get archived() { return tp('core.thread_archived'); },
};
export const DECISION_KIND = {
  get decision() { return tp('core.dec_decision'); },
  get mandate() { return tp('core.dec_mandate'); },
  get rename() { return tp('core.dec_rename'); },
  get close() { return tp('core.dec_close'); },
  get reopen() { return tp('core.dec_reopen'); },
};
export const ENROLL_STATE = {
  get pending() { return tp('core.enroll_pending'); },
  get approved() { return tp('core.enroll_approved'); },
  get rejected() { return tp('core.enroll_denied'); },
  get delivered() { return tp('core.enroll_delivered'); },
  get expired() { return tp('core.enroll_expired'); },
};

// The agent type in plain words (`agent_types` configuration): the `nom` of the tool sheet;
// a type without a name is displayed as is.
const TOOL = Object.fromEntries(Object.entries(TOOLS).filter(([, f]) => f.nom).map(([t, f]) => [t, f.nom]));
const NO_REPO = 'aucun'; // repository explicitly declared absent
// the only type with a free name: `nom_libre` of the sheet
const APP_TYPE = Object.keys(TOOLS).find((t) => TOOLS[t].nom_libre);

export function toolName(t) { return t ? (TOOL[t] || t) : '—'; }
export function hasRepo(repo) { return !!repo && repo !== NO_REPO; }

// Color of a session in a thread: that of its REPOSITORY in the Network view
// (`tints-pure.js`: same palette slot, or its free color, which wins; shades between
// sessions of one repository, a handoff keeps the shade of the replaced session). Without a
// repository (application, "none"), without a known slot or for someone else's agent, the
// former fallback: each session receives its color at its first appearance in message
// reading order, so a reload, replaying the same order, returns the same ones. Sober
// fallback palette, outside the state color families: seven light colors, then five muted
// variants, then the golden angle (`REPLI`, `repliSession` of tints-pure.js). The register
// starts over at each thread load. Two registers fed in the same order, one per theme: the
// dark color in `--sess`, the light one in `--sess-clair`; agora.css takes the second in
// light theme, so changing theme redraws nothing.
/**
 * Returns the 14 `--scene-depot-<slot>` colors from CSS when the Editorial palette is active,
 * or `null` for all other palettes so they keep `SLOT_COLORS` unchanged.
 */
export function editorialSlotColors() {
  if (typeof document === 'undefined' || typeof getComputedStyle !== 'function') return null;
  const root = document.documentElement;
  if (!root || root.dataset.palette !== 'editorial') return null;
  const cs = getComputedStyle(root);
  const out = [];
  for (let i = 0; i < 14; i += 1) {
    const v = cs.getPropertyValue(`--scene-depot-${i}`).trim();
    if (/^#[0-9a-f]{6}$/i.test(v)) out.push(v.toLowerCase());
  }
  return out.length ? out : null;
}

const tints = createTints((i, pal) => sessionFold(i, DARK_BACKGROUNDS, pal), DARK_BACKGROUNDS, editorialSlotColors);
const lightTints = createTints((i, pal) => sessionFold(i, LIGHT_BACKGROUNDS, pal), LIGHT_BACKGROUNDS, editorialSlotColors);
/**
 * The register restarts at zero when a thread loads (`loadThread`), with the `teintes` field
 * of its sheet (repository slots, free colors, handoff links).
 */
export function clearTints(t) { tints.poser(t); lightTints.poser(t); }

/**
 * The colors of a thread session (its code and repository, `author.repo`), as style
 * declarations: `--sess` (dark) and `--sess-clair`.
 */
export function sessionStyle(code, repo) {
  return `--sess:${tints.couleur(code, repo)};--sess-light:${lightTints.couleur(code, repo)}`;
}

export function tag(text, cls, titleText) { return h('span', { class: `tag ${cls || ''}`, text, title: titleText }); }

// -- the model of a session, as a short label
// ------------------------------------------------
//
// The model is said in the dialect of its tool: Anthropic identifier with Claude Code
// ("claude-opus-5-5"), "providerId/modelId" with ZCode
// ("account:zai-individual-coding-plan/GLM-5.3"). Everywhere a session shows, only the SHORT
// LABEL is written (the one the connector declares in its catalogue, otherwise the last
// segment of the identifier), the full identifier stays on hover; nothing if the model is
// unknown (session never measured, old connector).

/**
 * The short label of a model: its declared `libelle` (catalogue entry), otherwise "Sonnet
 * 5.5" for a Claude identifier, otherwise the last segment. The rule is that of the pill
 * (`model-pure.js::libelleCourt`): a model is written the same everywhere.
 */
export function modelLabel(m) { return briefLabel(m); }

/**
 * THE level / model pill of a session, written the same everywhere (rule: model-pure.js):
 * when Agora's resolved cognitive level is known, shows the translated tier label
 * ("Avancé" / "Advanced") with the raw model + reasoning effort on hover; otherwise falls
 * back to "Sonnet 5.5 · medium" (or the model alone if effort is unknown). Returns null when
 * neither model nor level is known.
 */
export function modelBadge(model, effort, level = null) {
  const p = modelPill(model, effort, level);
  if (!p) return null;
  if (p.niveau) {
    return h('span', {
      class: 'tag modele ppl-niveau',
      text: p.niveau.label,
      title: p.titre,
      'aria-label': p.titre,
    });
  }
  return h('span', { class: 'tag modele', title: p.titre },
    p.modele, p.effort ? h('span', { class: 'eff', text: ` · ${p.effort}` }) : null);
}

// -- identity of an agent -----------------------------------------------------------------

/** The repository of an identity (or "no repository"). */
function repoLabel(repo) {
  return hasRepo(repo) ? h('span', { class: 'ident-repo', text: repo })
    : h('span', { class: 'ident-repo none', text: tp('core.no_repo') });
}

/** A labelled fact, in small: "session no. 12". */
function fact(k, v) {
  return h('span', { class: 'fact' }, h('span', { class: 'k', text: k }), ' ',
    h('span', { class: 'v', text: String(v) }));
}

export function humanAgent(handle) {
  if (!handle) return tp('core.an_agent');
  const name = String(handle).split('@')[0];
  for (const [k, v] of Object.entries(TOOL)) {
    if (name.endsWith('-' + k)) return `${name.slice(0, -k.length - 1)} · ${v}`;
  }
  return name;
}

export const HUMAN_TYPE = 'human';

/**
 * "session « dalor » · scribe": the code, then the role if any; the number stays in a
 * tooltip, carried by the caller.
 */
/**
 * A session has ONE name: its role when it has one, otherwise the auto-generated code until
 * it names itself. The code no longer appears next to the role (it stays on hover).
 */
function sessionName(code, roleName) {
  return roleName || code || '';
}

// -- ONE name and FOUR states for a session, everywhere --------------------------------
//
// Decision: everywhere the session name in plain words (its role, otherwise its code), the
// full address on hover; only four states, one color each, the same words in all views:
// listening (green), busy (periwinkle), paused (amber), unreachable (grey). The declared
// presence (available / busy / away + note) is not a state: it is read apart, without a
// state color (`textPresence`). All views go through these functions.

/**
 * The session fields of an object, whatever the shape of the view: author or participant
 * identity (`session_code`, `session_role`, `handle`), Network session (`code`, `role`,
 * `agent_handle`), Machines or pulse session (`code`, `role`, `handle`). A participant also
 * carries `role` (creator / member): it is `session_role` that counts.
 */
function sessionFields(x) {
  if (!x) return { code: null, role: null, handle: '' };
  if (typeof x === 'string') return { code: null, role: null, handle: x };
  if (typeof x !== 'object') return { code: null, role: null, handle: '' };
  const byId = 'session_code' in x || 'session_role' in x;
  return {
    code: (byId ? x.session_code : x.code) || null,
    role: (byId ? x.session_role : x.role) || null,
    handle: x.handle || x.agent_handle || '',
  };
}

/**
 * THE name of a session: its role, otherwise its code; without a role, "repository · code"
 * (`nomAffiche`, sessions-pure.js). A human by their name (their displayed name); an agent
 * without a session (a "whole agent" participant, an author from before sessions) by
 * "repository · Tool".
 */
export function doSessionName(x) {
  if (!x) return 'Agora';
  if (typeof x === 'string') return humanAgent(x);
  if (typeof x !== 'object') return 'Agora';
  // The new contract names a human author `human`; the routes not moved yet, `humain`.
  if (x.agent_type === HUMAN_TYPE || x.agent_type === 'human') {
    const n = x.display_name || x.name || String(x.handle || 'humain').split('@')[0];
    return n.charAt(0).toUpperCase() + n.slice(1);
  }
  if (x.agent_type === 'guest' || x.agent_type === 'invite') {
    return x.display_name || x.name || humanAgent(sessionFields(x).handle);
  }
  const c = sessionFields(x);
  if (isExternalAgent(x)) {
    return c.role || externalAgentDisplayName(x);
  }
  return displayName(c.role, c.code, x.repo) || x.session_name || x.nom || x.display_name || humanAgent(c.handle);
}

/**
 * The full address of a session, for hover: `handle#code`, the reference the invitation
 * doors take; the handle alone without a code. For another owner's agent, only its opaque
 * public reference (`dispo:<n>` or `agent:<id>`) or empty.
 */
export function sessionAddress(x) {
  if (isExternalAgent(x)) return externalAgentAddress(x);
  const c = sessionFields(x);
  return c.code ? `${c.handle}#${c.code}` : c.handle;
}

/** The name as an element: the text, and the address on hover. */
export function sessionNameEl(x, cls, titleExtra) {
  const title = [sessionAddress(x), titleExtra].filter(Boolean).join('\n');
  return h('span', { class: 'sess-name' + (cls ? ' ' + cls : ''), title: title, text: doSessionName(x) });
}

/**
 * The state of a session, among four. `s` carries `state` (derived by the server:
 * listening, busy, unreachable, ended) and `push_paused_at`. Pause wins
 * over listening: "will it read me if I write?" is the user's question. A terminated or
 * inactive session will receive nothing: unreachable.
 */
export function sessionState(s) {
  if (!s || s.state === 'ended') return 'injoignable';
  if (s.push_paused_at) return 'pause';
  if (s.state === 'listening') return 'ecoute';
  if (s.state === 'busy') return 'occupee';
  return 'injoignable';
}
export const SESSION_STATE = {
  get ecoute() { return tp('core.st_ecoute'); },
  get occupee() { return tp('core.st_occupee'); },
  get pause() { return tp('core.st_pause'); },
  get injoignable() { return tp('core.st_injoignable'); },
};
// The plural of each state ("4 do not receive"), for counters.
export const PL_SESSION_STATE = {
  get ecoute() { return tp('core.st_ecoute'); },
  get occupee() { return tp('core.st_occupee'); },
  get pause() { return tp('core.st_pause'); },
  get injoignable() { return tp('core.st_injoignable_pl'); },
};
export const ORDER_STATE = { ecoute: 0, occupee: 1, pause: 2, injoignable: 3 };

/** The state pill: color dot and label. */
export function statePill(state) {
  return h('span', { class: `etat ${state}`, text: SESSION_STATE[state] || SESSION_STATE.injoignable });
}
/** The dot alone (dense lists); the label goes in the tooltip. */
export function statePoint(state) {
  return h('span', { class: `lm ${state || ''}`, 'aria-hidden': 'true' });
}

/**
 * The presence declared by the session, apart from the state: "says it is busy — note". null
 * if nothing is declared.
 */
const PRESENCE = { available: 'core.pres_available', busy: 'core.pres_busy', away: 'core.pres_away' };
export function textPresence(x) {
  if (!x || typeof x !== 'object' || !PRESENCE[x.presence]) return null;
  return tp('core.says_presence', { etat: tp(PRESENCE[x.presence]) }) + (x.presence_note ? ` — ${x.presence_note}` : '');
}

function sessionTag(code, roleName) {
  return h('span', { class: 'fact', title: roleName ? tp('core.code_quoted', { code }) : '' },
    h('span', { class: 'k', text: 'session' }), ' ',
    h('span', { class: 'v sess-code', text: tp('ev.quoted', { s: sessionName(code, roleName) }) }));
}

/**
 * What follows the repository: the tool ("Claude Code"), or the name of an application,
 * which is not a coding tool and which only its name distinguishes.
 */
export function toolLabel(a) {
  if (!a || typeof a !== 'object') return toolName('');
  return a.agent_type === APP_TYPE && a.name ? a.name : toolName(a.agent_type);
}

/** The identity as text only: "workstation › ops-control › Claude Code". */
export function identText(a, omit) {
  if (!a) return 'Agora';
  if (typeof a === 'string') return a;
  if (typeof a !== 'object') return 'Agora';
  if (isExternalAgent(a)) return externalAgentDisplayName(a);
  const o = new Set(omit || []);
  return [o.has('machine') ? null : a.machine,
    o.has('repo') ? null : (hasRepo(a.repo) ? a.repo : tp('core.no_repo')),
    toolLabel(a)].filter(Boolean).join(' › ');
}

/**
 * The identity of an agent, same grammar everywhere: "machine › repository › Tool", then in
 * small "session « code » · role". The name and session number are only in a tooltip (the
 * handle `name@machine`). `a`: {handle, name, machine, agent_type, repo, session_id?,
 * session_code?, session_role?}. Options: `omit` (parts already said by a group header:
 * 'machine', 'repo'), `session` (number to show, otherwise `a.session_id`), `compact` (one
 * line, for lists), `extra` (node at the end of the main line), `meta` (one more node on the
 * small line).
 */
export function ident(a, o) {
  o = o || {};
  const cls = 'ident' + (o.compact ? ' compact' : '');
  if (!a) return h('span', { class: cls },
    h('span', { class: 'ident-main' }, h('span', { class: 'ident-tool', text: 'Agora' })));
  const omit = new Set(o.omit || []);
  const session = o.session !== undefined ? o.session : a.session_id;
  const shares = [];
  if (!omit.has('machine') && a.machine) shares.push(h('span', { class: 'ident-machine', text: a.machine }));
  if (!omit.has('repo')) shares.push(repoLabel(a.repo));
  shares.push(h('span', { class: 'ident-tool', text: toolLabel(a) }));
  const main = [];
  shares.forEach((p, i) => {
    if (i) main.push(h('span', { class: 'ident-sep', 'aria-hidden': 'true', text: '›' }));
    main.push(p);
  });
  const meta = [];
  if (a.agent_type === APP_TYPE) meta.push(h('span', { class: 'fact', text: tp('core.application') }));
  if (a.session_code) meta.push(sessionTag(a.session_code, a.session_role));
  else if (session) meta.push(fact(tp('core.session_no_k'), session));
  if (o.meta) meta.push(o.meta);
  const titleText = [a.handle || a.name,
    session != null ? tp('core.session_no', { n: session }) : null].filter(Boolean).join(' · ');
  return h('span', { class: cls, title: titleText },
    h('span', { class: 'ident-main' }, main, o.extra || null),
    meta.length ? h('span', { class: 'ident-meta' }, meta) : null);
}

/** "machine" group header: same tag as in an identity. */
export function machineLabel(name) {
  return h('span', { class: 'machine-label' }, h('span', { class: 'k', text: 'machine' }), ' ',
    h('span', { class: 'machine-name', text: name }));
}

/**
 * Agents of a machine grouped by repository: repositories in alphabetical order, "no
 * repository" last; within a repository, the order received is kept.
 */
export function byRepo(agents) {
  const groups = new Map();
  for (const a of agents) {
    const k = hasRepo(a.repo) ? a.repo : NO_REPO;
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push(a);
  }
  return Array.from(groups, ([repo, list]) => ({ repo, agents: list }))
    .sort((x, y) => (x.repo === NO_REPO) - (y.repo === NO_REPO) || x.repo.localeCompare(y.repo));
}

export function repoHead(repo, count) {
  return h('div', { class: 'repo-head' }, hasRepo(repo) ? h('span', { class: 'k', text: tp('core.repo_k') }) : null,
    repoLabel(repo),
    count ? h('span', { class: 'count', text: count }) : null);
}

// -- API ---------------------------------------------------------------------------------

class ApiError extends Error {
  constructor(status, body) {
    super((body && body.why) || tp('core.error_status', { status }));
    this.status = status;
    this.body = body || {};
  }
}

/**
 * Go to a screen: a real path (`/threads/118`), put in history; app.js listens to
 * "agora:navigation" (and popstate for Back) and renders the screen. The same path pushes
 * nothing, like the former assignment of `location.hash`. `remplacer`: without a new history
 * entry (a redirect, the arrival after the code).
 */
export function navigate(filePath, replaceBlock) {
  const currentPath = location.pathname + location.search + location.hash;
  if (currentPath === filePath) {
    if (!shouldRenavigateSamePath(currentPath, filePath)) return;
    dispatchEvent(new Event('agora:navigation'));
    return;
  }
  history[replaceBlock ? 'replaceState' : 'pushState'](null, '', filePath);
  dispatchEvent(new Event('agora:navigation'));
}

/**
 * call(): reading a response, its retries and, on a weak network, merging identical GETs in
 * flight and the timeout of poll reads, conditional revalidation (memorized ETag, 304
 * replayed from memory). The mechanics live in core-pure.js, tested without DOM; the resume
 * banner (probe, below) stays here.
 */
export const call = createReader({
  fetch: (filePath, query) => fetch(filePath, query),
  indisponible: unavailable, echecGeste: actionFailure, attendreReprise: awaitResume, ApiError,
  noterDate: recordServerClock,
  noterAppel: recordCallFront,
});

// -- reconnection
// -----------------------------------------------------------------------------
//
// Only one resumption at a time: the first call that finds Agora unavailable raises the
// banner and probes `/api/v3/health` (without a token) until it returns; the others wait for
// the same promise. On resumption, the banner leaves and "agora:reprise" is emitted on
// `window` (app.js rereads the view).
let resumption = null;

/** Agora is unavailable and the interface is waiting for it to return. */
export function inResumption() { return resumption !== null; }

function awaitResume(status) {
  if (!resumption) resumption = probe(status);
  return resumption;
}

async function probe(status) {
  const banner = h('div', { id: 'bandeau-reprise', class: 'resume-banner', role: 'status',
    text: bannerText(status) });
  document.body.appendChild(banner);
  for (let n = 0; ; n++) {
    await new Promise((r) => setTimeout(r, probeDelay(n)));
    let s = 0;
    let d = null;
    try {
      const r = await fetch('/api/v3/health', { cache: 'no-store' });
      s = r.status;
      try { d = await r.json(); } catch (e) { d = null; }
    } catch (e) { s = 0; }
    if (!unavailable(s, d)) break;
  }
  banner.remove();
  resumption = null;
  window.dispatchEvent(new CustomEvent('agora:reprise'));
}

// Expired session (a locked tab kept probing activity and plans, ~10,600 refusals in 44 h):
// after the first 401, no authenticated call leaves anymore (the header polls have their own
// timers) until unlocking (showApp → reopenApi). The refusal is returned on the spot, as a
// 401, without network and without setting the lock again.
let cutSession = false;
// As long as the interface has never been mounted (showApp), a 401 does not set the lock:
// `start()` chooses the screen (that of the code, or the form of an invitation link, which a
// call sent at load covered with "Session ended").
let riseSession = false;
export function reopenApi() { cutSession = false; riseSession = true; }
function cutoff() {
  cutSession = true;
  if (riseSession) showLock(tp('core.session_ended_lock'));
}
function localRefusal() {
  return new ApiError(401, { error: 'interface_locked', why: tp('core.session_ended'),
    what_to_do: tp('core.enter_code') });
}

/**
 * Authenticated call: a 401 brings back to the code screen. A successful call that changes a
 * state signals the change. `opts`: the options of `call` (`{delaiMs}`, the timeout of a
 * poll).
 */
export async function api(method, path, body, opts) {
  if (cutSession) throw localRefusal();
  // The Work / Personal filter travels with every read: the server filters its lists.
  if (method === 'GET') path = withContextParam(path, loadFilter(globalThis.localStorage));
  let r;
  try {
    r = await call(method, path, body, opts);
  } catch (e) {
    if (e.status === 401) cutoff();
    throw e;
  }
  signal(actionScope(method, path, body));
  return r;
}

/**
 * A raw-body file (an attachment, one file per request, without multipart). Like api(): a
 * 401 brings back to the code screen, a success signals the action. Returns the response
 * JSON.
 */
export async function sendFile(path, file) {
  if (cutSession) throw localRefusal();
  let res;
  try {
    res = await fetch(path, { method: 'POST', credentials: 'same-origin', cache: 'no-store',
      headers: { 'X-Agora-Interface': '1',
        'Content-Type': file.type || 'application/octet-stream' }, body: file });
  } catch (e) {
    throw new ApiError(0, { error: 'reseau', why: tp('core.agora_unresponsive'),
      what_to_do: tp('core.check_network') });
  }
  let data = null;
  try { data = await res.json(); } catch (e) { data = null; }
  if (!res.ok) {
    if (res.status === 401) cutoff();
    throw new ApiError(res.status, data);
  }
  signal(actionScope('POST', path));
  return data;
}

/**
 * The bytes of an authenticated resource (an attachment), as a Blob: an `<img>` tag does not
 * send the interface header.
 */
export async function readFile(path) {
  if (cutSession) throw localRefusal();
  let res;
  try {
    res = await fetch(path, { credentials: 'same-origin', cache: 'no-store',
      headers: { 'X-Agora-Interface': '1' } });
  } catch (e) {
    throw new ApiError(0, { error: 'reseau', why: tp('core.agora_unresponsive'),
      what_to_do: tp('core.retry_shortly') });
  }
  if (!res.ok) {
    let data = null;
    try { data = await res.json(); } catch (e) { data = null; }
    if (res.status === 401) cutoff();
    throw new ApiError(res.status, data);
  }
  return res.blob();
}

// -- after an action
// ----------------------------------------------------------------------------
//
// A single signal: the "agora:change" event on `window`, `detail` = the scope
// (change-pure.js). It leaves a short moment after the last action, once: the action's
// code has finished (strip closed, field empty), and the burst of calls of one action
// (adding several participants, a batch of sessions) only rereads the page once. Each view
// listens and rereads itself if `vuesConcernees` names it, without flash, scroll jump or
// lost input: that is the view's job.
const SIGNAL_MS = 80;
let waitingInScope = null;
let signalTimer = null;

/**
 * Signals a change of scope `p` (null: nothing). For an action that does not go through the
 * API (following a thread, stored in this browser).
 */
export function signal(p) {
  if (!p) return;
  waitingInScope = mergeScopes(waitingInScope, p);
  clearTimeout(signalTimer);
  signalTimer = setTimeout(() => {
    const detail = waitingInScope;
    waitingInScope = null;
    window.dispatchEvent(new CustomEvent('agora:change', { detail }));
  }, SIGNAL_MS);
}

/**
 * Wires the view `cle` ('liste', 'fil', 'pourtoi', 'sessions', 'reseau', 'document') to the
 * signal: `relire(portee)` when an action touches it, according to the screen of the moment.
 * To be called at module load of the view.
 */
export function afterAction(key, reread) {
  window.addEventListener('agora:change', (ev) => {
    if (appEl.hidden) return;
    const ctx = { vue: current, filOuvert: threadId, docFil: docRef ? docRef.fil : null };
    if (affectedViews(ev.detail, ctx).has(key)) reread(ev.detail);
  });
}

/**
 * All pages of a paginated list (10 at most: lists are short). `opts`: the options of `api`
 * (`{delaiMs}`, the timeout of a poll). `total` is the first page's (a filtered list gives
 * it on its first page only); null when the server gave none.
 */
export async function all(path, opts) {
  const items = [];
  let cursor = null;
  let total = null;
  for (let i = 0; i < 10; i++) {
    const separator = path.includes('?') ? '&' : '?';
    const page = await api('GET', path + separator + 'limit=200' +
                           (cursor ? '&after=' + encodeURIComponent(cursor) : ''), undefined, opts);
    if (i === 0 && typeof page.total === 'number') total = page.total;
    items.push(...page.items);
    if (!page.has_more || !page.next_cursor) return { items, page, total, complete: true };
    cursor = page.next_cursor;
  }
  return { items, page: null, total, complete: false };
}

export function errorBox(e) {
  const b = (e && e.body) || {};
  return h('div', { class: 'error-line', role: 'alert' },
    b.why || (e && e.message) || tp('core.error_dot'),
    b.what_to_do ? h('div', { class: 'faint', text: b.what_to_do }) : null);
}
