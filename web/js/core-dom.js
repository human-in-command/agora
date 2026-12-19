/*
 * Odea v2 — core-dom.js:
 * Shared DOM helpers (`$`, `$$`, `h`, clipboard copy, inline SVG icons, append/clear/ifText)
 * and Paris-time formatting / relative age utilities.
 *
 * Native ES module, no build tool; leaf module re-exported by `core.js`.
 */

import { tp } from './i18n-pure.js';
import { parisDayKey, formatDayMonth, formatHourMinute, formatHourMinuteSecond } from './formats-pure.js';
import { parisDateTime, now, recordServerClock } from './core-pure.js';

// The server clock, read from the `Date` headers of `call()`: views that date ("... ago") read
// it through `now`.
export { now, recordServerClock };

// -- DOM tools -------------------------------------------------------------------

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
      // CSP `style-src 'self'`: the browser ignores the style attribute set by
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
 * Copies `text` to the clipboard; returns true if done. First the clipboard API (secure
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
 * The "Copy" button of a block: `text()` returns what it copies. It says "Copied" for 1.5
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
  return isNaN(d.getTime()) ? null : d;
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
 * standby) and its last call; 0 during a stream wait. The only date of "seen ... ago", in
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
