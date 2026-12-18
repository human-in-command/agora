import test from 'node:test';
import assert from 'node:assert/strict';
import { eventRendering } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const line = (event_data) => ({ kind: 'system', event: 'question_reminder', content: 'A reminder was set on request #1.', event_data });

test('the reminder line is rendered from remind_at, in the app language', () => {
  setAppLanguage('fr');
  const fr = eventRendering(line({ request_id: 1, remind_at: '2026-12-18T13:00:00Z' }));
  assert.match(fr.texte, /^Un rappel est posé sur la question pour le /);
  setAppLanguage('en');
  const en = eventRendering(line({ request_id: 1, remind_at: '2026-12-18T13:00:00Z' }));
  assert.match(en.texte, /^A reminder is set on the question for /);
  setAppLanguage('fr');
});

test('without a readable remind_at, the raw content is the fallback', () => {
  assert.equal(eventRendering(line({})).texte, 'A reminder was set on request #1.');
});
