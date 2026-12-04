// Pure unit tests: formats-pure.js — dates, times (always in Paris), numbers,
// percentages, sizes and units according to the active language (fr-FR / en-US).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const JS = fileURLToPath(new URL('../../sentinel_agora/v2/static/js/', import.meta.url));
const I = await import(JS + 'i18n-pure.js');
const F = await import(JS + 'formats-pure.js');

const INSTANT = new Date('2026-11-25T17:05:09Z'); // 18:05:09 Paris time (CET, UTC+1)
const ETE = new Date('2026-07-14T22:30:00Z');     // 15/07 00:30 Paris time (CEST, UTC+2)

test('localeLangue suit la langue active et accepte une langue explicite', () => {
  I.setAppLanguage('fr');
  assert.equal(F.languageLocale(), 'fr-FR');
  assert.equal(F.languageLocale('en'), 'en-US');
  I.setAppLanguage('en');
  assert.equal(F.languageLocale(), 'en-US');
  assert.equal(F.languageLocale('fr'), 'fr-FR');
  I.setAppLanguage('fr');
});

test('dates et heures gardent le fuseau Europe/Paris en FR et en EN', () => {
  // FR
  assert.equal(F.formatHourMinute(INSTANT, 'fr'), '18:05');
  assert.equal(F.formatHourMinuteSecond(INSTANT, 'fr'), '18:05:09');
  assert.equal(F.formatDayMonth(INSTANT, 'fr'), '25/11');
  assert.equal(F.formatDateTime(INSTANT, 'fr'), '25/11 18:05');
  assert.equal(F.formatDateTime(ETE, 'fr'), '15/07 00:30');
  // EN: US presentation, but still Paris time (18:05 → 06:05 PM, 00:30 → 12:30 AM)
  assert.match(F.formatHourMinute(INSTANT, 'en'), /06:05\s*PM/);
  assert.match(F.formatHourMinuteSecond(INSTANT, 'en'), /06:05:09\s*PM/);
  assert.equal(F.formatDayMonth(INSTANT, 'en'), '11/25');
  assert.match(F.formatDateTime(ETE, 'en'), /^07\/15 12:30\s*AM$/);
  // Day key independent of the language
  assert.equal(F.parisDayKey(ETE), '2026-07-15');
});

test('jours de semaine et dates courtes suivent la langue', () => {
  assert.match(F.formatWeekday(INSTANT, 'fr'), /mercredi.*25\/11/i);
  assert.match(F.formatWeekday(INSTANT, 'en'), /wednesday.*11\/25/i);
  assert.match(F.formatShortDay(INSTANT, 'fr'), /mer\..*25\/11/i);
  assert.match(F.formatShortDay(INSTANT, 'en'), /wed.*11\/25/i);
  assert.match(F.formatShortDayTime(INSTANT, 'fr'), /mer\..*18:05/i);
  assert.match(F.formatShortDayTime(INSTANT, 'en'), /wed.*06:05\s*PM/i);
  assert.ok(F.formatShortDateTime(INSTANT, 'fr').includes('18:05'));
  assert.match(F.formatShortDateTime(INSTANT, 'en'), /6:05\s*PM/);
});

test('nombres et pourcentages suivent fr-FR / en-US', () => {
  assert.equal(F.formatInteger(12345, 'fr').replace(/\u202f|\u00a0/g, ' '), '12 345');
  assert.equal(F.formatInteger(12345, 'en'), '12,345');
  assert.equal(F.formatDecimal(12.5, 1, 'fr'), '12,5');
  assert.equal(F.formatDecimal(12.5, 1, 'en'), '12.5');
  assert.equal(F.formatPercent(47, 1, 'fr'), '47 %');
  assert.equal(F.formatPercent(47, 1, 'en'), '47%');
  assert.equal(F.formatPercent(12.5, 1, 'fr'), '12,5 %');
  assert.equal(F.formatPercent(12.5, 1, 'en'), '12.5%');
  assert.equal(F.formatShare(0, 'fr'), '0 %');
  assert.equal(F.formatShare(0, 'en'), '0%');
  assert.equal(F.formatShare(0.004, 'fr'), '< 1 %');
  assert.equal(F.formatShare(0.004, 'en'), '< 1%');
  assert.equal(F.formatShare(0.47, 'fr'), '47 %');
  assert.equal(F.formatShare(0.47, 'en'), '47%');
});

test('tailles en base 1024 suivent o/Ko/Mo (FR) et B/KB/MB (EN)', () => {
  const MO = 1024 * 1024;
  assert.equal(F.formatSize(512, 'fr'), '512 o');
  assert.equal(F.formatSize(512, 'en'), '512 B');
  assert.equal(F.formatSize(240 * 1024, 'fr'), '240 Ko');
  assert.equal(F.formatSize(240 * 1024, 'en'), '240 KB');
  assert.equal(F.formatSize(1.5 * MO, 'fr'), '1,5 Mo');
  assert.equal(F.formatSize(1.5 * MO, 'en'), '1.5 MB');
  assert.equal(F.formatSize(10 * MO, 'en'), '10 MB');
});

test('jetons et montants USD suivent FR et EN', () => {
  assert.equal(F.formatUsage(2_475_567_240, 'fr'), '2,48 Md');
  assert.equal(F.formatUsage(2_475_567_240, 'en'), '2.48 B');
  assert.equal(F.formatUsage(13_000_000_000, 'fr'), '13 Md');
  assert.equal(F.formatUsage(13_000_000_000, 'en'), '13 B');
  assert.equal(F.formatTokensShort(6_500_000, 'fr'), '6,5 M');
  assert.equal(F.formatTokensShort(6_500_000, 'en'), '6.5 M');
  assert.equal(F.formatUsd(null, 'fr'), 'sans prix');
  assert.equal(F.formatUsd(null, 'en'), 'unpriced');
  assert.equal(F.formatUsd(0, 'fr'), '0 $');
  assert.equal(F.formatUsd(0, 'en'), '$0');
  assert.equal(F.formatUsd(0.001, 'fr'), '< 0,01 $');
  assert.equal(F.formatUsd(0.001, 'en'), '< $0.01');
  assert.equal(F.formatUsd(3.456, 'fr'), '3,46 $');
  assert.equal(F.formatUsd(3.456, 'en'), '$3.46');
  assert.equal(F.formatUsd(6012.3, 'fr'), '6 012 $');
  assert.equal(F.formatUsd(6012.3, 'en'), '$6,012');
});

test('bascule dynamique via poserLangueApp', () => {
  I.setAppLanguage('en');
  assert.equal(F.formatSize(1536), '2 KB');
  assert.equal(F.formatUsd(3.456), '$3.46');
  assert.equal(F.formatDayMonth(INSTANT), '11/25');
  I.setAppLanguage('fr');
  assert.equal(F.formatSize(1536), '2 Ko');
  assert.equal(F.formatUsd(3.456), '3,46 $');
  assert.equal(F.formatDayMonth(INSTANT), '25/11');
});
