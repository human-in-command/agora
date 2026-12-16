// Unit tests of the owner's data marks (#211): the ZDR and "supervised" buttons of a
// subscription card.
//
// COMMAND (from the repository root):
//   node --test tests/front/data-marks.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { classifyEvent, eventRendering } from '../../web/js/events-pure.js';
import { accountMarkToggles } from '../../web/js/machines-pure.js';
import { DICT, setAppLanguage } from '../../web/js/i18n-pure.js';

const WEB_JS_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'web', 'js');

test('an unmarked subscription resolves to the strict no state, fail-closed to non-ZDR', () => {
  setAppLanguage('fr');
  for (const account of [{ label: 'Max' }, { label: 'Max', zdr: 'unknown', supervised: false }, null]) {
    const m = accountMarkToggles(account);
    assert.equal(m.zdrState, 'no');
    assert.deepEqual(m.zdr.map((b) => [b.label, b.on, b.body]), [
      ['oui', false, { zdr: 'yes' }],
      ['non', true, { zdr: 'no' }],
    ]);
    assert.equal(m.supervised.on, false);
    assert.deepEqual(m.supervised.body, { supervised: true });
    assert.match(m.zdrTip, /cet abonnement conserve des données/);
  }
  setAppLanguage('en');
  const en = accountMarkToggles({ label: 'Max' });
  assert.equal(en.zdrState, 'no');
  assert.match(en.zdrTip, /this subscription keeps data/);
  assert.equal(DICT.fr['abonnements.zdr_default_non'], undefined);
  assert.equal(DICT.en['abonnements.zdr_default_non'], undefined);
});

test('a mark in place stays a strict 2-state choice; supervised keeps toggling', () => {
  setAppLanguage('en');
  const m = accountMarkToggles({ label: 'Team', zdr: 'yes', supervised: true });
  assert.equal(m.zdrState, 'yes');
  assert.deepEqual(m.zdr.map((b) => [b.on, b.body, b.noopWhenOn]), [
    [true, { zdr: 'yes' }, true],
    [false, { zdr: 'no' }, true],
  ]);
  assert.equal(m.zdr[0].cssClass, 'cp-mark on');
  assert.equal(m.supervised.label, '✓ Supervised');
  assert.deepEqual(m.supervised.body, { supervised: false });
  assert.equal(m.supervised.noopWhenOn, undefined);
  assert.match(m.zdr[0].ariaLabel, /Team/);
});

test('legacy repository_zdr and zdr_required callers are completely removed from web/js/', () => {
  for (const file of readdirSync(WEB_JS_DIR).filter((f) => f.endsWith('.js'))) {
    const src = readFileSync(path.join(WEB_JS_DIR, file), 'utf8');
    assert.equal(/\brepository_zdr\b/.test(src), false, `${file} must not reference removed repository_zdr`);
    assert.equal(/\bzdr_required\b/.test(src), false, `${file} must not reference removed zdr_required`);
  }
  const repos = readFileSync(path.join(WEB_JS_DIR, 'repositories.js'), 'utf8');
  const pillStart = repos.indexOf('function renderZdrPill(');
  const pillSrc = repos.slice(pillStart, repos.indexOf('\n}\n', pillStart) + 3);
  assert.match(pillSrc, /repo\.client_zdr !== true/);
  assert.doesNotMatch(pillSrc, /zdr_required/);

  const subs = [readFileSync(path.join(WEB_JS_DIR, 'subscriptions.js'), 'utf8'),
    readFileSync(path.join(WEB_JS_DIR, 'subscriptions-drawer.js'), 'utf8')].join('\n');
  assert.doesNotMatch(subs, /zdrState === 'unknown'/);
  assert.doesNotMatch(subs, /abonnements\.zdr_default_non/);
});

test('a thread says which subscription is not ZDR', () => {
  setAppLanguage('fr');
  const sys = (d) => ({ id: 1, kind: 'system', event: 'invited', event_data: { par: 'zdr', ...d }, content: '' });
  const talk = sys({ subscription: 'anthropic', label: 'Claude Code', client: false });
  assert.equal(eventRendering(talk).texte, 'Claude n’est pas ZDR : discutez librement, hors données confidentielles du client');
  assert.equal(classifyEvent(talk), null);
  const client = sys({ subscription: 'cursor:x', label: 'Cursor (x)', client: true, sessions: ['Dev'] });
  assert.match(eventRendering(client).texte, /^Dev .*Cursor \(x\)/);
  assert.equal(classifyEvent(client).niveau, 'alerte');
  assert.equal(classifyEvent(client).qui, 'Dev');
});
