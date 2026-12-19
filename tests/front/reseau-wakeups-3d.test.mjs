// Pure unit tests for the visible armed wake-ups of the 3D Network view: the
// eligibility helper of armed threads (`armedWakeup`: an active
// `next_wakeup.at`, vs null or empty), the boosted placement priority of armed
// labels (`labelRankG5`, and the sorts of `resolveTags` / `resolveTagsG5` in the
// scene), the clean rebuild signature of a thread label, and the `--wakeup`
// token of odea.css: cold cyan — never the gold of the human — at >= 4.5:1 on
// the three grounds of all twelve palettes, read by the floating labels and the
// hover tooltip alike. Reads files; neither DOM, nor WebGL, nor server.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-wakeups-3d.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
let R; let T;
try {
  R = await import(STATIC + 'js/network-pure.js');
  T = await import(STATIC + 'js/tints-pure.js');
} catch (e) { console.error(`FAILURE: ${e.message}`); process.exit(1); }

const SCENE = sceneSource();   // the scene and the modules cut out of it
const CSS = [STATIC + 'odea.css', STATIC + 'css/network-view.css']
  .map((f) => readFileSync(f, 'utf8')).join('\n').replace(/\/\*[\s\S]*?\*\//g, '');

// -- the eligibility of armed threads -------------------------------------------

test('armedWakeup: a thread is armed only if its next_wakeup has its time set', () => {
  const at = '2026-12-08T05:30:00Z';
  assert.deepEqual(R.armedWakeup({ next_wakeup: { at } }), { at });
  assert.equal(R.armedWakeup({ next_wakeup: { at: '' } }), null, 'an empty time is unarmed');
  assert.equal(R.armedWakeup({ next_wakeup: { at: null } }), null);
  assert.equal(R.armedWakeup({ next_wakeup: null }), null);
  assert.equal(R.armedWakeup({}), null);
  assert.equal(R.armedWakeup(null), null);
});

// -- the boosted placement of armed labels ------------------------------------

test('labelRankG5: an armed wake-up outranks idle threads, behind working and active', () => {
  const armed = R.labelRankG5({ thread: true, armed: true });
  assert.ok(armed < R.labelRankG5({ thread: true }), 'an armed thread beats an idle thread');
  assert.ok(armed < R.labelRankG5({}), 'an armed thread beats a resting session');
  assert.ok(armed > R.labelRankG5({ active: true, thread: true }), 'an active thread stays ahead');
  assert.ok(armed > R.labelRankG5({ working: true }), 'a working session stays ahead');
  assert.ok(armed > R.labelRankG5({ guard: true }), 'the guarded label stays ahead');
  assert.equal(R.labelRankG5({ thread: true, armed: true }), R.labelRankG5({ armed: true }),
    'an armed session-less label keeps the rank of its wake-up');
  assert.equal(R.labelRankG5({ guard: true, armed: true, working: true, active: true }), 0,
    'the strongest wins when several apply');
});

test('labelRankG5: the tiers of before hold, the armed tier alone in between', () => {
  assert.equal(R.labelRankG5({ guard: true }), 0);
  assert.equal(R.labelRankG5({ working: true }), 1);
  assert.equal(R.labelRankG5({ active: true }), 2);
  assert.equal(R.labelRankG5({ thread: true }), 4, 'an unarmed thread keeps its tier');
  assert.equal(R.labelRankG5({}), 5, 'a resting session keeps the last tier');
});

// -- the wiring of the scene ---------------------------------------------------

test('no mark in 3D: neither the ring nor the clock sprite, nor the ?wakemark option', () => {
  assert.ok(!/wakeHalo|wake-halo/.test(SCENE), 'the thick cyan ring is gone');
  assert.ok(!/wakeClock|wake-clock|WAKE_MARK|wakemark|wakeupColor/.test(SCENE),
    'the clock sprite, its variant switch and its colour reader are gone: the label says it');
});

test('the hover tooltip of an armed thread says the wake-up in one short line', () => {
  assert.match(SCENE, /armedWakeup\(t\) \? h\('div', \{ class: 'tt-wakeup' \}, clockIcon\(\), wakeupTip\(armedWakeup\(t\)\)\) : null/);
  assert.match(CSS, /\.gtip \.tt-wakeup \{[^}]*color: var\(--wakeup\)/, 'tinted by the token');
});

test('armed labels keep their clock: labelSet carries the flag, both resolvers sort by it', () => {
  assert.match(SCENE, /const armed = !!\(nd && nd\.fil && armedWakeup\(nd\.fil\)\)/,
    'labelSet derives armed from the thread node');
  assert.match(SCENE, /hum: !!hum, armed, nx: x/, 'the flag rides the pending entries');
  // resolveTags (the simulation renderings): armed first among the rest, whatever
  // the distance to camera.
  assert.match(SCENE, /if \(!!a\.armed !== !!b\.armed\) return a\.armed \? -1 : 1;\s*\n\s*return a\.dCam - b\.dCam;/);
  // resolveTagsG5 (the computed layout): labels place by labelRankG5.
  assert.match(SCENE, /const rank = \(p\) => labelRankG5\(\{ guard: p\.garde, working: p\.travaille, active: p\.actif,\s*\n\s*armed: p\.armed, thread: p\.fil \}\)/);
});

test('on a long period, an armed thread counts as alive for its permanent label', () => {
  assert.match(SCENE, /vivant: \(t\.recent \|\| 0\) > 0 \|\| !!armedWakeup\(t\)/,
    'updateGraph passes armed threads to permanentTags as alive');
});

test('threadTag: the label rebuilds when the armed wake-up or the subject changes', () => {
  // the wake-up of the label is the armed one (an unset time shows nothing)
  assert.match(SCENE, /const pr = armedWakeup\(t\);\s*\n\s*const whenAt = pr \? dateOrTime\(pr\.at\) : '';/);
  // the signature: the time first (an ellipsis never cuts it), then the subject
  assert.match(SCENE, /const sig = `\$\{whenAt\}\|\$\{subject\}`;/);
  assert.match(SCENE, /if \(el\.dataset\.sig === sig\) return;/, 'unchanged labels rebuild nothing');
  // the clock and time come back only when armed; with the wake-up gone, the
  // span leaves with it.
  assert.match(SCENE, /el\.prepend\(h\('span', \{ class: 'gl-wakeup', title: wakeupTip\(pr\) \}/,
    'one form: the clock and time in the label, the short line in its tooltip');
  assert.ok(!/gl-wakeup\.big/.test(CSS), 'no larger variant left in the sheet');
});

// -- the --wakeup token of the sheet -------------------------------------------

/** The token blocks of odea.css, by exact selector. */
function tokensOf(sel) {
  const out = {};
  for (const [, s, corps] of CSS.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (s.trim() !== sel) continue;
    for (const [, k, v] of corps.matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) out[k] = v.trim();
  }
  return out;
}

const PALETTES = [
  ['sideral dark', ':root'],
  ['emeraude dark', ':root[data-theme="sombre"][data-palette="emeraude"]'],
  ['forge dark', ':root[data-theme="sombre"][data-palette="forge"]'],
  ['obsidienne dark', ':root[data-theme="sombre"][data-palette="obsidienne"]'],
  ['nocturne dark', ':root[data-theme="sombre"][data-palette="nocturne"]'],
  ['editorial dark', ':root[data-theme="sombre"][data-palette="editorial"]'],
  ['clair', '[data-theme="clair"]'],
  ['editorial light', ':root[data-theme="clair"][data-palette="editorial"]'],
  ['emeraude light', ':root[data-theme="clair"][data-palette="emeraude"]'],
  ['forge light', ':root[data-theme="clair"][data-palette="forge"]'],
  ['obsidienne light', ':root[data-theme="clair"][data-palette="obsidienne"]'],
  ['nocturne light', ':root[data-theme="clair"][data-palette="nocturne"]'],
];

const hex6 = (v) => {
  const h = v.replace('#', '');
  return '#' + (h.length === 3 ? [...h].map((c) => c + c).join('') : h).toLowerCase();
};

/** The hue of a `#rrggbb`, in degrees (gold sits around 40°; cold cyan 170-250°). */
const hueOf = (v) => {
  const h = hex6(v).slice(1);
  const [r, g2, b] = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255);
  const max = Math.max(r, g2, b), d = max - Math.min(r, g2, b);
  if (d === 0) return 0;
  const q = max === r ? ((g2 - b) / d) % 6 : max === g2 ? (b - r) / d + 2 : (r - g2) / d + 4;
  return ((q * 60) + 360) % 360;
};

test('--wakeup: defined in all twelve palettes, cold cyan, >= 4.5:1 on the three grounds', () => {
  for (const [name, sel] of PALETTES) {
    const j = tokensOf(sel);
    assert.ok(j.wakeup, `${name}: --wakeup is defined`);
    assert.match(j.wakeup, /^#[0-9a-f]{6}$/i, `${name}: --wakeup is a hex color`);
    for (const f of ['bg', 'panel', 'panel-2']) {
      const r = T.contrast(hex6(j.wakeup), hex6(j[f]));
      assert.ok(r >= 4.5, `${name}: --wakeup on --${f}: ${r.toFixed(2)} < 4.5`);
    }
    const h = hueOf(j.wakeup);
    assert.ok(h >= 170 && h <= 250,
      `${name}: --wakeup stays cold cyan (${Math.round(h)}°), never the gold of the human`);
  }
});

test('.gl-wakeup reads --wakeup (the labels and the tooltip share one meaning)', () => {
  const rule = CSS.match(/\.glabel \.gl-wakeup \{[^}]*\}/);
  assert.ok(rule, 'the rule .glabel .gl-wakeup exists');
  assert.match(rule[0], /color: var\(--wakeup\)/, 'the clock and time read --wakeup');
  assert.ok(!rule[0].includes('var(--accent-2)'),
    'not --accent-2 anymore (muted silver in dark Editorial)');
});
