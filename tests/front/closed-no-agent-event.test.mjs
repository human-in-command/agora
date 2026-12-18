import test from 'node:test';
import assert from 'node:assert/strict';
import { eventRendering } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const line = (event_data) => ({ kind: 'system', event: 'closed_no_agent', content: 'Thread closed automatically: no active participant left.', event_data });

test('the automatic close line is localized and names the wake-ups it cancelled', () => {
  setAppLanguage('fr');
  const fr = eventRendering(line({ reason: 'no_agent', wakeups: [{ number: 1, start: 'Veille du lundi' }, { number: 3, start: 'Rappel' }] }));
  assert.match(fr.texte, /^Fil fermé automatiquement : plus aucun participant actif/);
  assert.match(fr.texte, /2 réveil\(s\) annulé\(s\) : #1 « Veille du lundi », #3 « Rappel »/);
  setAppLanguage('en');
  const en = eventRendering(line({ reason: 'no_agent', wakeups: [{ number: 1, start: 'Monday watch' }] }));
  assert.match(en.texte, /^Thread closed automatically: no active participant left — 1 wake-up\(s\) cancelled: #1 « Monday watch »/);
  setAppLanguage('fr');
});

test('without wake-ups the line says nothing about them', () => {
  setAppLanguage('en');
  const r = eventRendering(line({ reason: 'no_agent', wakeups: [] }));
  assert.equal(r.texte, 'Thread closed automatically: no active participant left');
  setAppLanguage('fr');
});
