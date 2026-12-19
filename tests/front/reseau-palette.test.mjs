// Pure unit tests: the palette of the Network scene, as `--scene-*` tokens of
// odea.css (a dark set, a light set), read by network.js (`paletteScene()`, fallback
// `REPLI_SCENE`). Reads files; neither DOM, nor server, nor browser.
//
// COMMAND (from the repository root):
//   node tests/front/reseau-palette.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
let T;
try {
  T = await import(STATIC + 'js/tints-pure.js');
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const CSS = readFileSync(STATIC + 'odea.css', 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
const RESEAU = ['js/network.js', 'js/network-palette.js', 'js/network-timeline.js', 'js/network-monitor.js', 'js/network-panels.js']
  .map((rel) => readFileSync(STATIC + rel, 'utf8')).join('\n');
const SCENE = sceneSource();   // the scene start (network-init.js) and the modules cut out of it

/** The `--scene-*` tokens of the blocks whose selector is exactly `sel`. */
function jetons(sel) {
  const j = {};
  for (const [, s, corps] of CSS.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (s.trim() !== sel) continue;
    for (const [, k, v] of corps.matchAll(/--scene-([\w-]+)\s*:\s*([^;]+);/g)) j[k] = v.trim();
  }
  return j;
}
const SOMBRE = jetons(':root');
const CLAIR = jetons('[data-theme="clair"]');

/** `REPLI_SCENE` of network.js: key -> value. */
const REPLI = (() => {
  const m = RESEAU.match(/const SCENE_FOLD = \{([\s\S]*?)\n\};/);
  assert.ok(m, 'REPLI_SCENE introuvable');
  return Object.fromEntries([...m[1].matchAll(/'?([\w-]+)'?\s*:\s*'([^']*)'/g)].map((x) => [x[1], x[2]]));
})();

cas('les deux thèmes définissent les mêmes jetons de scène', () => {
  assert.ok(Object.keys(SOMBRE).length >= 30, `${Object.keys(SOMBRE).length} jetons sombres`);
  assert.deepEqual(Object.keys(CLAIR).sort(), Object.keys(SOMBRE).sort());
});

cas('chaque jeton lu par la scène a son repli, et chaque repli son jeton', () => {
  const lus = new Set([...RESEAU.matchAll(/v\(['`]([\w-]+)['`]\)|numbers\('([\w-]+)'\)/g)].map((x) => x[1] || x[2]));
  for (let i = 0; i < T.SLOT_COLORS.length; i += 1) lus.add(`depot-${i}`);
  for (const i of [0, 1, 2, 3, 4]) lus.add(`chaleur-${i}`);
  lus.delete('depot-${i}'); lus.delete('chaleur-${i}');
  assert.deepEqual([...lus].filter((k) => !(k in REPLI)), [], 'lu sans repli');
  assert.deepEqual(Object.keys(REPLI).filter((k) => !(k in SOMBRE)), [], 'repli sans jeton');
});

cas('le repli vaut le Halo sombre', () => {
  for (const [k, v] of Object.entries(REPLI)) assert.equal(v.toLowerCase(), SOMBRE[k].toLowerCase(), `--scene-${k}`);
});

cas('les cases de dépôt sombres sont celles du palet partagé (fil = Réseau)', () => {
  assert.deepEqual(T.SLOT_COLORS.map((_, i) => SOMBRE[`depot-${i}`].toLowerCase()), T.SLOT_COLORS);
});

cas('noms de dépôts : ≥ 4,5:1 sur les trois fonds, dans les deux thèmes', () => {
  for (const [nom, j, fonds] of [['sombre', SOMBRE, T.DARK_BACKGROUNDS], ['clair', CLAIR, T.LIGHT_BACKGROUNDS]]) {
    for (let i = 0; i < T.SLOT_COLORS.length; i += 1) {
      for (const f of fonds) {
        const r = T.contrast(j[`depot-${i}`], f);
        assert.ok(r >= 4.5, `${nom} --scene-depot-${i} sur ${f} : ${r.toFixed(2)}`);
      }
    }
  }
});

cas('lueur : trois nombres en sombre, coupée (0) sur la perle', () => {
  assert.equal(SOMBRE.lueur.split(/\s+/).map(Number).filter(Number.isFinite).length, 3);
  assert.equal(Number(CLAIR.lueur), 0);
  assert.equal(SOMBRE.melange, 'additif');
  assert.equal(CLAIR.melange, 'normal');
});

cas('la scène ne garde aucune couleur en dur hors de son repli', () => {
  const sansRepli = RESEAU.replace(/const SCENE_FOLD = \{[\s\S]*?\n\};/, '');
  const trouvees = [...(sansRepli + SCENE).replace(/\/\/.*$|\/\*[\s\S]*?\*\//gm, '').matchAll(/['"]#[0-9a-fA-F]{6}['"]/g)].map((x) => x[0]);
  // the white of vertex-colored materials (the hue comes from the vertices)
  assert.deepEqual(trouvees.filter((c) => c.toLowerCase() !== "'#ffffff'"), []);
});

cas('la scène suit le thème : relit la palette sur `odea:theme`', () => {
  assert.match(SCENE, /addEventListener\('odea:theme',[\s\S]{0,80}forgetPalette\(\)/);
  assert.ok(!/\[data-theme="clair"\]\s*\.ov-scene/.test(CSS), 'la scène ne force plus le sombre en clair');
});

const EDITORIAL_SOMBRE = jetons(':root[data-theme="sombre"][data-palette="editorial"]');
const EDITORIAL_CLAIR = jetons(':root[data-theme="clair"][data-palette="editorial"]');

cas('editorial dark & light scene palettes define all scene tokens with obsidian vs alabaster grounds', () => {
  assert.deepEqual(Object.keys(EDITORIAL_SOMBRE).sort(), Object.keys(SOMBRE).sort());
  assert.deepEqual(Object.keys(EDITORIAL_CLAIR).sort(), Object.keys(CLAIR).sort());
  assert.equal(EDITORIAL_SOMBRE.fond.toLowerCase(), '#0d0e10');
  assert.equal(EDITORIAL_CLAIR.fond.toLowerCase(), '#f4f1ea');
  assert.equal(EDITORIAL_SOMBRE['fil-actif'].toLowerCase(), '#b9b6ff');
  assert.equal(EDITORIAL_CLAIR['fil-actif'].toLowerCase(), '#4a45c4');
  assert.equal(EDITORIAL_SOMBRE.melange, 'additif');
  assert.equal(EDITORIAL_CLAIR.melange, 'normal');
  assert.equal(Number(EDITORIAL_CLAIR.lueur), 0);
  assert.equal(EDITORIAL_SOMBRE.lueur.split(/\s+/).map(Number).filter(Number.isFinite).length, 3);
});

cas('editorial repository palettes have 7 distinct tones looped across 14 slots, >= 4.5:1 contrast, and never collide with human gold/bronze', () => {
  const darkGrounds = ['#0d0e10', '#15171b', '#20242a'];
  const lightGrounds = ['#f4f1ea', '#fbf9f4'];
  for (const [name, tokens, grounds, human1, human2] of [
    ['editorial-dark', EDITORIAL_SOMBRE, darkGrounds, '#f3d48a', '#e0a93f'],
    ['editorial-light', EDITORIAL_CLAIR, lightGrounds, '#8f6f33', '#8f6f33'],
  ]) {
    assert.equal(tokens['humain-1'].toLowerCase(), human1, `${name} human ring`);
    assert.equal(tokens['humain-2'].toLowerCase(), human2, `${name} human links`);
    assert.equal(tokens['invite-1'].toLowerCase(), human1, `${name} guest human ring`);
    assert.equal(tokens['invite-2'].toLowerCase(), human2, `${name} guest human links`);
    const repos = T.SLOT_COLORS.map((_, i) => tokens[`depot-${i}`].toLowerCase());
    assert.equal(new Set(repos).size, 7, `${name} distinct repo colors: ${new Set(repos).size}`);
    for (let i = 0; i < 7; i += 1) assert.equal(repos[i], repos[i + 7], `${name} slot ${i} loops to ${i + 7}`);
    for (const [i, col] of repos.entries()) {
      assert.notEqual(col, human1, `${name} depot-${i} must not collide with human gold/bronze`);
      assert.notEqual(col, human2, `${name} depot-${i} must not collide with human gold/bronze`);
      for (const bg of grounds) {
        const r = T.contrast(col, bg);
        assert.ok(r >= 4.5, `${name} --scene-depot-${i} (${col}) on ${bg}: ${r.toFixed(2)}`);
      }
    }
    assert.notEqual(tokens.equipe.toLowerCase(), human1, `${name} team ring must not use human gold/bronze`);
    assert.notEqual(tokens['fil-actif'].toLowerCase(), human1, `${name} active thread/org must not use human gold/bronze`);
  }
});

cas('editorial light scene styles labels with paper backing for alabaster legibility', () => {
  for (const sel of [
    ':root[data-theme="clair"][data-palette="editorial"] .ov-grid .glabel',
    ':root[data-theme="clair"][data-palette="editorial"] .ov-grid .glabel.depot',
    ':root[data-theme="clair"][data-palette="editorial"] .ov-grid .glabel.humain',
    ':root[data-theme="clair"][data-palette="editorial"] .ov-grid .glabel.fil',
  ]) {
    assert.ok(CSS.includes(sel), `missing light editorial label rule: ${sel}`);
  }
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
