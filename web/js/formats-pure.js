/*
 * Odea v2 — the user's interface, formats-pure.js:
 * single formatter for dates, times, numbers, percentages, sizes and units according to the
 * active language (`fr-FR` in French, `en-US` in English).
 *
 * The time zone never changes: Europe/Paris stays the instance time, only the presentation
 * follows the language.
 *
 * Pure logic (neither DOM nor network), tested by `node --test
 * tests/front/formats-374.test.mjs`.
 */

// @ts-check

/**
 * The Paris date/time components `parisParts` reads off one instant.
 * @typedef {object} ParisParts
 * @property {string} [year]
 * @property {string} [month]
 * @property {string} [day]
 * @property {string} [hour]
 * @property {string} [minute]
 * @property {string} [second]
 */

/**
 * The named options of `initials`: connector words to skip.
 * @typedef {object} InitialsOptions
 * @property {Set<string>} [stopWords]
 */

import { currentAppLanguage, normalizeLanguage, translate } from './i18n-pure.js';

export const PARIS_TZ = 'Europe/Paris';

/** @param {string|null|undefined} [languageCode] @returns {string} */
function resolvedLanguage(languageCode) {
  return normalizeLanguage(languageCode) || currentAppLanguage();
}

/** BCP 47 locale associated with the active language (`fr-FR` or `en-US`). */
/** @param {string|null|undefined} [languageCode] @returns {string} */
export function languageLocale(languageCode) {
  return resolvedLanguage(languageCode) === 'en' ? 'en-US' : 'fr-FR';
}

// Cache of Intl instances per (locale, profile): avoids recreating a formatter at each 5 s
// heartbeat.
/** @type {Map<string, Intl.DateTimeFormat>} */
const CACHE_DT = new Map();
/** @type {Map<string, Intl.NumberFormat>} */
const CACHE_NF = new Map();

/** @param {string} key @param {Intl.DateTimeFormatOptions} opts @param {string|null|undefined} languageCode @returns {Intl.DateTimeFormat} */
function dt(key, opts, languageCode) {
  const loc = languageLocale(languageCode);
  const k = `${loc}|${key}`;
  let f = CACHE_DT.get(k);
  if (!f) {
    f = new Intl.DateTimeFormat(loc, { timeZone: PARIS_TZ, ...opts });
    CACHE_DT.set(k, f);
  }
  return f;
}

/** @param {number} maxFrac @param {string|null|undefined} languageCode @returns {Intl.NumberFormat} */
function nf(maxFrac, languageCode) {
  const loc = languageLocale(languageCode);
  const k = `${loc}|${maxFrac}`;
  let f = CACHE_NF.get(k);
  if (!f) {
    f = new Intl.NumberFormat(loc, { maximumFractionDigits: maxFrac });
    CACHE_NF.set(k, f);
  }
  return f;
}

const FMT_DAY_KEY = new Intl.DateTimeFormat('fr-CA', {
  timeZone: PARIS_TZ, year: 'numeric', month: '2-digit', day: '2-digit',
});

const FMT_PARTS = new Intl.DateTimeFormat('en-GB', {
  timeZone: PARIS_TZ, hourCycle: 'h23',
  year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit',
});

/** ISO day key in Paris time ("2026-10-30"), independent of the language. */
/** @param {Date} d @returns {string} */
export function parisDayKey(d) {
  return FMT_DAY_KEY.format(d);
}

/**
 * Date and 24-hour time components in Paris time (`{ year, month, day, hour, minute, second }`).
 * Shared across pure modules so no caller recreates its own `Intl.DateTimeFormat`.
 */
/** @param {Date} d @returns {ParisParts} */
export function parisParts(d) {
  /** @type {ParisParts} */
  const parts = {};
  for (const p of FMT_PARTS.formatToParts(d)) parts[p.type] = p.value;
  return parts;
}

/**
 * Two-letter uppercase initials for a person or entity name (e.g. "Clara Moreau" -> "CM").
 * Optional `stopWords` Set filters connector words (used by the Network view).
 */
/** @param {string|null|undefined} name @param {InitialsOptions|null|undefined} [opts] @returns {string} */
export function initials(name, opts) {
  const stopWords = opts && opts.stopWords;
  const words = (String(name || '').normalize('NFC').match(/[\p{L}\p{N}]+/gu) || [])
    .filter((w) => !stopWords || !stopWords.has(w.toLowerCase()));
  if (!words.length) return '?';
  const letters = words.length > 1
    ? [...words[0]][0] + [...words[1]][0]
    : [...words[0]].slice(0, 2).join('');
  return letters.toLocaleUpperCase('fr-FR');
}

// -- dates and times (always Paris) ----------------------------------------------

/** Hour and minute in Paris ("18:02" in FR, "06:02 PM" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatHourMinute(d, languageCode) {
  return dt('hm', { hour: '2-digit', minute: '2-digit' }, languageCode).format(d);
}

/** Hour, minute and second in Paris ("18:02:05" in FR, "06:02:05 PM" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatHourMinuteSecond(d, languageCode) {
  return dt('hms', { hour: '2-digit', minute: '2-digit', second: '2-digit' }, languageCode).format(d);
}

/** Day and month in Paris ("24/09" in FR, "09/24" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatDayMonth(d, languageCode) {
  return dt('dm', { day: '2-digit', month: '2-digit' }, languageCode).format(d);
}

/** Day, month and time in Paris ("24/09 18:02" in FR, "09/24 06:02 PM" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatDateTime(d, languageCode) {
  return `${formatDayMonth(d, languageCode)} ${formatHourMinute(d, languageCode)}`;
}

/** Long weekday + day/month ("jeudi 28/10" in FR, "Thursday, 10/28" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatWeekday(d, languageCode) {
  return dt('jsem', { weekday: 'long', day: '2-digit', month: '2-digit' }, languageCode).format(d);
}

/** Short weekday + day/month ("jeu. 28/10" in FR, "Thu, 10/28" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatShortDay(d, languageCode) {
  return dt('jcourt', { weekday: 'short', day: '2-digit', month: '2-digit' }, languageCode).format(d);
}

/** Short weekday + hour/minute ("jeu. 18:02" in FR, "Thu, 06:02 PM" in EN). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatShortDayTime(d, languageCode) {
  return dt('jhcourt', { weekday: 'short', hour: '2-digit', minute: '2-digit' }, languageCode).format(d);
}

/** Short date and time in Paris (invitation gateways). */
/** @param {Date} d @param {string|null|undefined} [languageCode] @returns {string} */
export function formatShortDateTime(d, languageCode) {
  return dt('dch', { dateStyle: 'short', timeStyle: 'short' }, languageCode).format(d);
}

// -- numbers and percentages -------------------------------------------------------

/** Number formatted according to the language (`maxFrac` decimals at most). */
/** @param {number} n @param {number} [maxFrac] @param {string|null|undefined} [languageCode] @returns {string} */
export function formatNumber(n, maxFrac = 0, languageCode) {
  return nf(maxFrac, languageCode).format(Number(n || 0));
}

/**
 * Localizes the decimal mark of a `toFixed` string ("9.4" -> "9,4" in FR, left as is in
 * EN); for the hand-built short numbers that do not go through `formatNumber`.
 */
/** @param {string} x @returns {string} */
export function decimalMark(x) {
  return resolvedLanguage() === 'en' ? String(x) : String(x).replace('.', ',');
}

/** Rounded integer with thousands separators ("12 345" in FR, "12,345" in EN). */
/** @param {number} n @param {string|null|undefined} [languageCode] @returns {string} */
export function formatInteger(n, languageCode) {
  return formatNumber(Math.round(Number(n || 0)), 0, languageCode);
}

/** Decimal with at most `maxFrac` digits after the comma/point. */
/** @param {number} n @param {number} [maxFrac] @param {string|null|undefined} [languageCode] @returns {string} */
export function formatDecimal(n, maxFrac = 1, languageCode) {
  return formatNumber(Number(n || 0), maxFrac, languageCode);
}

/** Percentage according to the language ("47 %" / "12,5 %" in FR, "47%" / "12.5%" in EN). */
/** @param {number} n @param {number} [maxFrac] @param {string|null|undefined} [languageCode] @returns {string} */
export function formatPercent(n, maxFrac = 1, languageCode) {
  const num = formatDecimal(n, maxFrac, languageCode);
  return resolvedLanguage(languageCode) === 'en' ? `${num}%` : `${num} %`;
}

/** A share [0..1] as a short percentage ("47 %", "< 1 %" in FR; "47%", "< 1%" in EN). */
/** @param {number} part @param {string|null|undefined} [languageCode] @returns {string} */
export function formatShare(part, languageCode) {
  const en = resolvedLanguage(languageCode) === 'en';
  if (!(part > 0)) return en ? '0%' : '0 %';
  if (part < 0.01) return en ? '< 1%' : '< 1 %';
  return formatPercent(Math.round(part * 100), 0, languageCode);
}

// -- sizes and units ----------------------------------------------------------------

/**
 * Readable size in base 1024: "512 o", "240 Ko", "1,5 Mo" (FR) or "512 B", "240 KB", "1.5
 * MB" (EN).
 */
/** @param {number} n @param {string|null|undefined} [languageCode] @returns {string} */
export function formatSize(n, languageCode) {
  const en = resolvedLanguage(languageCode) === 'en';
  if (n < 1024) return `${n} ${en ? 'B' : 'o'}`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} ${en ? 'KB' : 'Ko'}`;
  const mo = Math.round(n / (1024 * 1024) * 10) / 10;
  return en ? `${mo} MB` : `${String(mo).replace('.', ',')} Mo`;
}

/**
 * Consumption tokens, short: "2,48 Md" (FR) / "2.48 B" (EN), "244 M", "352 k", "12".
 */
/** @param {number|null|undefined} n @param {string|null|undefined} [languageCode] @returns {string} */
export function formatUsage(n, languageCode) {
  if (n == null || !Number.isFinite(n)) return '—';
  const v = Math.max(0, Math.round(n));
  if (v < 1000) return String(v);
  if (v < 1e6) return `${Math.round(v / 1000)} k`;
  if (v < 1e9) return `${Math.round(v / 1e6)} M`;
  const en = resolvedLanguage(languageCode) === 'en';
  if (en) return `${(v / 1e9).toFixed(2).replace(/\.00$/, '')} B`;
  return `${(v / 1e9).toFixed(2).replace('.', ',').replace(/,00$/, '')} Md`;
}

/** Short tokens for plans ("459 k", "6,0 M" in FR / "6.0 M" in EN). */
/** @param {number} n @param {string|null|undefined} [languageCode] @returns {string} */
export function formatTokensShort(n, languageCode) {
  if (n >= 1e6) return `${formatDecimal(n / 1e6, 1, languageCode)} M`;
  if (n >= 1e3) return `${Math.round(n / 1e3)} k`;
  return String(n);
}

/**
 * Short USD amount: "6 012 $", "3,46 $", "< 0,01 $" (FR) or "$6,012", "$3.46", "< $0.01"
 * (EN).
 */
/** @param {number|null|undefined} v @param {string|null|undefined} [languageCode] @returns {string} */
export function formatUsd(v, languageCode) {
  const l = resolvedLanguage(languageCode);
  if (v == null || !Number.isFinite(v)) return translate(l, 'usage.unpriced');
  if (l === 'en') {
    if (v <= 0) return '$0';
    if (v < 0.01) return '< $0.01';
    if (v < 10) return `$${v.toFixed(2)}`;
    return `$${formatInteger(Math.round(v), 'en')}`;
  }
  if (v <= 0) return '0 $';
  if (v < 0.01) return '< 0,01 $';
  if (v < 10) return `${v.toFixed(2).replace('.', ',')} $`;
  return `${formatInteger(Math.round(v), 'fr').replace(/\u202f|\u00a0/g, ' ')} $`;
}
