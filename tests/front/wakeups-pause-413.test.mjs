// Pure unit tests: global "Pause wake-ups" switch and discreet header indicator (#413).
//
// COMMAND (from the repository root):
//   node --test tests/front/wakeups-pause-413.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const web = (rel) => fileURLToPath(new URL(`../../web/${rel}`, import.meta.url));
const P = await import(web('js/auto-handoff-pure.js'));
const I = await import(web('js/i18n-pure.js'));

test('wakeupsPauseIndicator is hidden unless wakeups_paused is true', () => {
  assert.equal(P.wakeupsPauseIndicator(null), null);
  assert.equal(P.wakeupsPauseIndicator({}), null);
  assert.equal(P.wakeupsPauseIndicator({ wakeups_paused: false }), null);
});

test('wakeupsPauseIndicator and wakeupsPauseSwitch localize in FR and EN', () => {
  const prev = I.currentAppLanguage();
  try {
    I.setAppLanguage('fr');
    const indFr = P.wakeupsPauseIndicator({ wakeups_paused: true });
    assert.ok(indFr);
    assert.equal(indFr.texte, 'Réveils en pause');
    assert.match(indFr.titre, /pause/i);

    const swFrOff = P.wakeupsPauseSwitch({ wakeups_paused: false });
    assert.equal(swFrOff.actif, false);
    assert.equal(swFrOff.label, 'Pause des réveils');
    assert.deepEqual(swFrOff.prochain, { wakeups_paused: true });
    assert.ok(swFrOff.aide.length > 20);

    const swFrOn = P.wakeupsPauseSwitch({ wakeups_paused: true });
    assert.equal(swFrOn.actif, true);
    assert.deepEqual(swFrOn.prochain, { wakeups_paused: false });

    I.setAppLanguage('en');
    const indEn = P.wakeupsPauseIndicator({ wakeups_paused: true });
    assert.ok(indEn);
    assert.equal(indEn.texte, 'Wake-ups paused');
    assert.match(indEn.titre, /paused/i);
    assert.notEqual(indEn.texte, indFr.texte);

    const swEn = P.wakeupsPauseSwitch({ wakeups_paused: false });
    assert.equal(swEn.label, 'Pause wake-ups');
    assert.notEqual(swEn.label, swFrOff.label);
    assert.notEqual(swEn.aide, swFrOff.aide);
  } finally {
    I.setAppLanguage(prev);
  }
});

test('header markup, controller and stylesheet wire the pause indicator with CSS tokens', () => {
  const html = readFileSync(web('index.html'), 'utf8');
  assert.match(html, /id="wakeups-paused-ind"/);

  const js = readFileSync(web('js/auto-handoff.js'), 'utf8');
  assert.match(js, /wakeupsPauseIndicator/);
  assert.match(js, /wakeupsPauseSwitch/);
  assert.match(js, /#wakeups-paused-ind/);

  const css = readFileSync(web('css/header-widgets.css'), 'utf8');
  assert.match(css, /\.wk-pause-ind\s*\{[^}]*var\(--warn/);
  assert.match(css, /\.wk-pause-dot\s*\{[^}]*var\(--warn/);
});
