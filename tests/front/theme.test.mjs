// Pure unit tests: the theme and palette tokens of odea.css, the choice of theme /
// palette / 3D style (theme-pure.js), the WCAG contrast >= 4.5:1 of all text in all
// palettes (sideral, emeraude, cyan, forge, clair), the session hues in light mode
// (tints-pure.js), the Mermaid variables and the pruning of network-style.js. Reads
// files; neither DOM, nor server, nor browser.
//
// COMMAND (from the repository root):
//   node tests/front/theme.test.mjs

import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
let P; let T; let R;
try {
  P = await import(STATIC + 'js/theme-pure.js');
  T = await import(STATIC + 'js/tints-pure.js');
  R = await import(STATIC + 'js/network-style.js');
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- reading the tokens --------------------------------------------------------

// Every non-vendor stylesheet under web/ (odea.css, css/*.css, and any new
// directory such as passerelle/) is held to the same token and color rules.
function collectStylesheets(dir, relBase = '') {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const rel = relBase ? `${relBase}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      if (rel === 'vendor') continue;
      out.push(...collectStylesheets(path.join(dir, entry.name), rel));
    } else if (entry.isFile() && entry.name.endsWith('.css')) {
      out.push(rel);
    }
  }
  return out;
}

const ALL_CSS_FILES = collectStylesheets(STATIC);
const FEUILLES = existsSync(STATIC + 'css')
  ? readdirSync(STATIC + 'css').filter((f) => f.endsWith('.css')).sort() : [];
const CSS = [STATIC + 'odea.css', ...FEUILLES.map((f) => STATIC + 'css/' + f)]
  .map((f) => readFileSync(f, 'utf8')).join('\n').replace(/\/\*[\s\S]*?\*\//g, '');
const ESTJETONS = /^\s*(?:--[\w-]+\s*:[^;]*;\s*|color-scheme\s*:[^;]*;\s*)*$/;

/** Only theme and palette selectors may exempt hardcoded colors from the scan. */
function isThemeTokenSelector(sel) {
  return /^(?::root|\[data-(?:theme|palette)(?:="[^"]+")?\])(?:\[data-(?:theme|palette)="[^"]+"\])*(?:\s+#view-reseau)?$/.test(sel.trim());
}

/** The token blocks: theme and palette rules whose body only has custom properties. */
function blocs(cssText = CSS) {
  const out = [];
  const re = /([^{}]+)\{([^{}]*)\}/g;
  let m;
  while ((m = re.exec(cssText))) {
    const selectors = m[1].split(',').map((sel) => sel.trim());
    if (selectors.every(isThemeTokenSelector) && ESTJETONS.test(m[2]) && /--[\w-]+\s*:/.test(m[2])) {
      out.push({ sel: m[1].trim(), corps: m[2], debut: m.index, fin: re.lastIndex });
    }
  }
  return out;
}

cas('theme token exemption accepts theme selectors only', () => {
  assert.equal(isThemeTokenSelector(':root[data-theme="clair"][data-palette="forge"]'), true);
  assert.equal(isThemeTokenSelector('[data-theme="clair"] #view-reseau'), true);
  assert.equal(isThemeTokenSelector('.trv'), false);
  assert.equal(isThemeTokenSelector('.card'), false);
});

function jetonsDe(motifSel) {
  const j = {};
  for (const b of blocs()) {
    if (!b.sel.split(',').some((s) => motifSel.test(s.trim()))) continue;
    for (const [, k, v] of b.corps.matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) j[k] = v.trim();
  }
  return j;
}

const SOMBRE = jetonsDe(/^:root$/);
const CLAIR = { ...SOMBRE, ...jetonsDe(/^\[data-theme="clair"\]$/) };
const EMERAUDE = { ...SOMBRE, ...jetonsDe(/^:root\[data-theme="sombre"\]\[data-palette="emeraude"\]$/) };
const FORGE = { ...SOMBRE, ...jetonsDe(/^:root\[data-theme="sombre"\]\[data-palette="forge"\]$/) };
const OBSIDIENNE = { ...SOMBRE, ...jetonsDe(/^:root\[data-theme="sombre"\]\[data-palette="obsidienne"\]$/) };
const NOCTURNE = { ...SOMBRE, ...jetonsDe(/^:root\[data-theme="sombre"\]\[data-palette="nocturne"\]$/) };
const EDITORIAL_SOMBRE = { ...SOMBRE, ...jetonsDe(/^:root\[data-theme="sombre"\]\[data-palette="editorial"\]$/) };
const EMERAUDE_CLAIR = { ...CLAIR, ...jetonsDe(/^:root\[data-theme="clair"\]\[data-palette="emeraude"\]$/) };
const FORGE_CLAIR = { ...CLAIR, ...jetonsDe(/^:root\[data-theme="clair"\]\[data-palette="forge"\]$/) };
const OBSIDIENNE_CLAIR = { ...CLAIR, ...jetonsDe(/^:root\[data-theme="clair"\]\[data-palette="obsidienne"\]$/) };
const NOCTURNE_CLAIR = { ...CLAIR, ...jetonsDe(/^:root\[data-theme="clair"\]\[data-palette="nocturne"\]$/) };
const EDITORIAL_CLAIR = { ...CLAIR, ...jetonsDe(/^:root\[data-theme="clair"\]\[data-palette="editorial"\]$/) };

const TOUTES_PALETTES = [
  ['sideral', SOMBRE],
  ['emeraude', EMERAUDE],
  ['forge', FORGE],
  ['obsidienne', OBSIDIENNE],
  ['nocturne', NOCTURNE],
  ['editorial', EDITORIAL_SOMBRE],
  ['clair', CLAIR],
  ['emeraude-clair', EMERAUDE_CLAIR],
  ['forge-clair', FORGE_CLAIR],
  ['obsidienne-clair', OBSIDIENNE_CLAIR],
  ['nocturne-clair', NOCTURNE_CLAIR],
  ['editorial-clair', EDITORIAL_CLAIR],
];

const hex6 = (v) => {
  const h = v.replace('#', '');
  return '#' + (h.length === 3 ? [...h].map((c) => c + c).join('') : h).toLowerCase();
};

// -- no hardcoded color outside the token blocks ---------------------

function findHardcodedColors(cssText) {
  let reste = cssText.replace(/\/\*[\s\S]*?\*\//g, '');
  for (const b of blocs(reste).reverse()) reste = reste.slice(0, b.debut) + reste.slice(b.fin);
  reste = reste.replace(/url\((["'])data:image\/svg\+xml,[\s\S]*?\1\)/g, 'url()');
  const hexOrFn = [...reste.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/g)].map((x) => x[0]);
  const named = [...reste.matchAll(/:\s*[^;{}]*\b(white|black|red|blue|green|gray|grey)\b/g)].map((x) => x[1]);
  return { hexOrFn, named };
}

cas('stylesheet scan accepts token-only colors and refuses hardcoded colors', () => {
  assert.ok(ALL_CSS_FILES.includes('passerelle/passerelle.css'), 'non-css/ stylesheets are included');
  assert.deepEqual(
    findHardcodedColors(':root { --accent: #123456; } .btn { color: var(--accent); }'),
    { hexOrFn: [], named: [] },
  );
  assert.deepEqual(
    findHardcodedColors('.btn { color: #123456; background: white; }'),
    { hexOrFn: ['#123456'], named: ['white'] },
  );
});

cas('every stylesheet : aucune couleur en dur hors des blocs de jetons', () => {
  for (const rel of ALL_CSS_FILES) {
    const raw = readFileSync(path.join(STATIC, rel), 'utf8');
    const { hexOrFn, named } = findHardcodedColors(raw);
    assert.deepEqual(hexOrFn, [], `${rel}: hardcoded hex/rgb/hsl color(s) outside token blocks`);
    assert.deepEqual(named, [], `${rel}: hardcoded named color(s) outside token blocks`);
  }
});

cas('odea.css : chaque var(--x) utilisée est un jeton défini', () => {
  const definis = new Set([...CSS.matchAll(/(--[\w-]+)\s*:/g)].map((x) => x[1]));
  // set inline by the JS (session hues, viewer, Network)
  for (const k of ['--sess', '--sess-light', '--video-veil']) definis.add(k);
  const inconnus = [...new Set([...CSS.matchAll(/var\((--[\w-]+)/g)].map((x) => x[1]))].filter((k) => !definis.has(k));
  // tokens set by other modules: tolerated if they have a fallback
  const sansRepli = inconnus.filter((k) => !new RegExp(`var\\(${k}\\s*,`).test(CSS));
  assert.deepEqual(sansRepli, []);
});

cas('odea.css : aucun clip-path sur les cartes de la palette Forge', () => {
  const iDa = CSS.indexOf('.ov-grid .glabel');
  assert.ok(iDa >= 0, 'section DA 2026 introuvable');
  assert.ok(!/clip-path\s*:/.test(CSS.slice(iDa)), 'pas de clip-path dans les habillages de palettes');
});

cas('Mermaid : variables lues des jetons, valides sur toutes les palettes', () => {
  for (const [nom, j] of TOUTES_PALETTES) {
    const clair = nom === 'clair' || nom.endsWith('-clair');
    const v = P.mermaidVariables(j, clair);
    assert.equal(v.darkMode, !clair, nom);
    const tv = v.themeVariables;
    assert.equal(tv.background, j.bg, nom);
    assert.equal(tv.primary, j['panel-2'], nom);
    assert.equal(tv.primaryTextColor, j.text, nom);
    assert.equal(tv.primaryBorderColor, j.faint, nom);
    assert.equal(tv.secondary, j.panel, nom);
    assert.equal(tv.noteBorderColor, j.warn, nom);
    assert.equal(tv.labelBoxBorderColor, j.accent, nom);
    assert.equal(tv.taskTextClickableColor, j.tool, nom);
    assert.equal(tv.critBorderColor, j.bad, nom);
    assert.equal(tv.sequenceNumberColor, j.bg, nom);
    assert.equal(tv.sectionBkgColor, `rgba(${j['panel-2-rgb']},.55)`, nom);
    for (const [k, x] of Object.entries(tv)) {
      if (k === 'fontFamily' || k === 'fontSize') continue;
      assert.ok(/^(#[0-9a-f]{6}|rgba\([\d, ]+,\s*\.\d+\))$/i.test(x), `${nom} ${k} = ${x} : pas une couleur lisible par mermaid`);
    }
  }
});

// -- choice of theme, palettes and 3D style --------------------------------

cas('choix : trois valeurs, tout le reste vaut « système »', () => {
  assert.deepEqual(P.CHOICES, ['sombre', 'clair', 'systeme']);
  for (const c of P.CHOICES) assert.equal(P.normalizeChoice(c), c);
  for (const x of [null, undefined, '', 'Clair', 'dark', 42, {}]) assert.equal(P.normalizeChoice(x), 'systeme');
});

cas('thème effectif : le choix manuel prime, « système » suit la préférence', () => {
  assert.equal(P.effectiveTheme('sombre', true), 'sombre');
  assert.equal(P.effectiveTheme('clair', false), 'clair');
  assert.equal(P.effectiveTheme('systeme', true), 'clair');
  assert.equal(P.effectiveTheme('systeme', false), 'sombre');
  assert.equal(P.effectiveTheme('nimporte', true), 'clair');
});

cas('mémoire thème : lit et écrit, et ne jette jamais (stockage absent ou refusé)', () => {
  const m = new Map();
  const st = { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
  assert.equal(P.readChoice(st), 'systeme');
  assert.equal(P.writeChoice(st, 'clair'), true);
  assert.equal(m.get(P.KEY), 'clair');
  assert.equal(P.readChoice(st), 'clair');
  assert.equal(P.writeChoice(st, 'systeme'), true);
  assert.equal(m.has(P.KEY), false, '« système » efface la clé');
  const refuse = { getItem() { throw new Error('SecurityError'); }, setItem() { throw new Error('QuotaExceeded'); }, removeItem() { throw new Error('x'); } };
  assert.equal(P.readChoice(refuse), 'systeme');
  assert.equal(P.writeChoice(refuse, 'clair'), false);
  assert.equal(P.readChoice(null), 'systeme');
  assert.equal(P.writeChoice(undefined, 'clair'), false);
});

cas('palettes : six valeurs, tout le reste vaut « editorial », mémoire sans erreur', () => {
  assert.equal(P.PALETTE_KEY, 'odea.palette');
  assert.equal(P.PALETTE_DEFAUT, 'editorial');
  assert.deepEqual(P.PALETTES, ['editorial', 'sideral', 'emeraude', 'forge', 'obsidienne', 'nocturne']);
  assert.deepEqual(P.DUAL_PALETTES, P.PALETTES);
  for (const p of P.PALETTES) assert.equal(P.supportsLightPalette(p), true, `light mode supported for ${p}`);
  for (const p of P.PALETTES) assert.equal(P.normalizePalette(p), p);
  for (const x of [null, undefined, '', 'Forge', 'cyan', 'pcb', 'h', 42, {}]) assert.equal(P.normalizePalette(x), 'editorial');
  const m = new Map();
  const st = { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
  assert.equal(P.readPalette(st), 'editorial');
  assert.equal(P.writePalette(st, 'nocturne'), true);
  assert.equal(m.get(P.PALETTE_KEY), 'nocturne');
  assert.equal(P.readPalette(st), 'nocturne');
  assert.equal(P.writePalette(st, 'sideral'), true);
  assert.equal(m.get(P.PALETTE_KEY), 'sideral');
  assert.equal(P.readPalette(st), 'sideral');
  assert.equal(P.writePalette(st, 'editorial'), true);
  assert.equal(m.has(P.PALETTE_KEY), false, 'défaut « editorial » efface la clé');
  const refuse = { getItem() { throw new Error('SecurityError'); }, setItem() { throw new Error('QuotaExceeded'); }, removeItem() { throw new Error('x'); } };
  assert.equal(P.readPalette(refuse), 'editorial');
  assert.equal(P.writePalette(refuse, 'obsidienne'), false);
  assert.equal(P.readPalette(null), 'editorial');
  assert.equal(P.writePalette(undefined, 'emeraude'), false);
});

cas('styles 3D : trois valeurs (g, i, j), tout le reste vaut « g », mémoire sans erreur', () => {
  assert.equal(P.STYLE_3D_KEY, 'odea.style3d');
  assert.deepEqual(P.STYLES_3D, ['g', 'i', 'j']);
  for (const s of P.STYLES_3D) assert.equal(P.normalizeStyle3d(s), s);
  for (const x of [null, undefined, '', 'a', 'd', 'e', 'f', 'h', 'G', 42, {}]) assert.equal(P.normalizeStyle3d(x), 'g');
  const m = new Map();
  const st = { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
  assert.equal(P.readStyle3d(st), 'g');
  assert.equal(P.writeStyle3d(st, 'i'), true);
  assert.equal(m.get(P.STYLE_3D_KEY), 'i');
  assert.equal(P.readStyle3d(st), 'i');
  assert.equal(P.writeStyle3d(st, 'g'), true);
  assert.equal(m.has(P.STYLE_3D_KEY), false, 'défaut « g » efface la clé');
  const refuse = { getItem() { throw new Error('SecurityError'); }, setItem() { throw new Error('QuotaExceeded'); }, removeItem() { throw new Error('x'); } };
  assert.equal(P.readStyle3d(refuse), 'g');
  assert.equal(P.writeStyle3d(refuse, 'j'), false);
  assert.equal(P.readStyle3d(null), 'g');
  assert.equal(P.writeStyle3d(undefined, 'i'), false);
});

cas('network-style.js : DA dynamique (g, i, j seulement) et pistes écartées élaguées', () => {
  assert.equal(R.currentTrack(), 'g');
  assert.equal(R.DA.piste, 'g');
  assert.equal(R.DA.unite, 'fendu');
  assert.equal(R.DA.gardeFut, true);
  assert.equal(R.vault(), 0.22);
  // Simulation of document.documentElement.dataset.style3d to check the Proxy on the fly
  const prevDoc = globalThis.document;
  try {
    globalThis.document = { documentElement: { dataset: { style3d: 'i' } } };
    assert.equal(R.currentTrack(), 'i');
    assert.equal(R.DA.piste, 'i');
    assert.equal(R.DA.unite, 'feuillets');
    assert.equal(R.DA.ile, 'barriere');
    assert.equal(R.vault(), 0.26);
    globalThis.document.documentElement.dataset.style3d = 'j';
    assert.equal(R.currentTrack(), 'j');
    assert.equal(R.DA.unite, 'prisme');
    assert.equal(R.DA.gardeFut, true);
    assert.equal(R.vault(), 0);
    assert.equal(R.DA.sol, 'aucun');
    globalThis.document.documentElement.dataset.sol = 'points';
    assert.equal(R.DA.sol, 'points');
    globalThis.document.documentElement.dataset.style3d = 'h';
    assert.equal(R.currentTrack(), 'g', 'h écarté retombe sur g');
  } finally {
    if (prevDoc === undefined) delete globalThis.document; else globalThis.document = prevDoc;
  }
  const srcDa = readFileSync(STATIC + 'js/network-style.js', 'utf8');
  for (const mort of ['tracePiste', 'dessinerPuce', 'dessinerBus', "'capsule'", "'monolithe'", "'strates'", "'orbe'", "'puce'"]) {
    assert.ok(!srcDa.includes(mort), `code mort restant dans network-style.js : ${mort}`);
  }
});

cas('le script d’avant rendu lit les mêmes clés et pose les mêmes attributs', () => {
  const src = readFileSync(STATIC + 'js/theme-boot.js', 'utf8');
  assert.ok(src.includes(`'${P.KEY}'`), 'clé de stockage thème');
  assert.ok(src.includes(`'${P.PALETTE_KEY}'`), 'clé de stockage palette');
  assert.ok(src.includes(`'${P.STYLE_3D_KEY}'`), 'clé de stockage style 3D');
  assert.ok(src.includes('dataset.theme'), 'attribut data-theme');
  assert.ok(src.includes('dataset.palette'), 'attribut data-palette');
  assert.ok(src.includes('dataset.style3d'), 'attribut data-style3d');
  assert.ok(src.includes('prefers-color-scheme: light'), 'préférence système');
  assert.ok(!/\bexport\b|\bimport\b/.test(src), 'script classique (exécuté avant le premier rendu)');
  const html = readFileSync(STATIC + 'index.html', 'utf8');
  const iCss = html.indexOf('/static/odea.css'); const iAvant = html.indexOf('/static/js/theme-boot.js');
  const iBody = html.indexOf('<body');
  assert.ok(iAvant > iCss && iAvant < iBody, 'dans <head>, après la feuille');
  assert.ok(!/theme-avant\.js"[^>]*\b(defer|async|type="module")/.test(html), 'ni defer, ni async, ni module');
});

// -- contrast of all text in all palettes --------------------

const FONDS = ['bg', 'panel', 'panel-2'];
// 3D Network: the scene follows the theme with its own tokens (`--scene-*`); its rules
// (legend, labels, tools, tooltips) have their check in reseau-palette.test.mjs.
const SCENE_SEL = /\.g(legend|label|tip|tool)\b|float-tooltip|graph-|scene-/;
/** The tokens carried by `color:` outside the scene: text. */
const TEXTES = [...new Set([...CSS.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
  .filter((r) => !SCENE_SEL.test(r[1]))
  .flatMap((r) => [...r[2].matchAll(/(?<![\w-])color\s*:\s*var\(--([\w-]+)/g)].map((x) => x[1])))]
  .filter((k) => !['sess', 'sess-light', 'on-accent', 'new-pill-fg'].includes(k));
const SCENE = new Set();

function rapport(nom, j) {
  const lignes = [];
  for (const t of TEXTES) {
    if (!j[t] || !j[t].startsWith('#')) continue;
    if (SCENE.has(t)) continue;
    for (const f of FONDS) lignes.push([t, f, T.contrast(hex6(j[t]), hex6(j[f]))]);
  }
  for (const f of ['accent', 'warn']) lignes.push(['on-accent', f, T.contrast(hex6(j['on-accent']), hex6(j[f]))]);
  lignes.push(['new-pill-fg', 'new-pill-bg', T.contrast(hex6(j['new-pill-fg']), hex6(j['new-pill-bg']))]);
  return lignes;
}

cas('les jetons de texte relevés couvrent l’essentiel', () => {
  for (const k of ['text', 'muted', 'faint', 'accent', 'tool', 'live', 'warn', 'bad']) assert.ok(TEXTES.includes(k), k);
});

for (const [nom, j] of TOUTES_PALETTES) {
  cas(`contraste ≥ 4,5:1 sur tout texte, palette ${nom}`, () => {
    const bas = rapport(nom, j).filter(([, , r]) => r < 4.5).map(([t, f, r]) => `--${t} sur --${f} : ${r.toFixed(2)}`);
    assert.deepEqual(bas, []);
  });
}

// -- the series of the charts -----------------------------------------------------

// Machado, Oliveira & Fernandes (2009), full severity, on linear RGB.
const DICHROMACY = {
  protan: [[0.152286, 1.052583, -0.204868], [0.114503, 0.786281, 0.099216], [-0.003882, -0.048116, 1.051998]],
  deutan: [[0.367322, 0.860646, -0.227968], [0.280085, 0.672501, 0.047413], [-0.011820, 0.042940, 0.968881]],
};
const SERIES = ['chart-1', 'chart-2', 'chart-3', 'chart-4', 'chart-5', 'chart-6', 'chart-other'];

/** The color as a color-blind reader sees it. */
function seenBy(kind, hex) {
  const rgb = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return '#' + DICHROMACY[kind].map((row) => Math.max(0, Math.min(1, row.reduce((a, k, i) => a + k * rgb[i], 0))))
    .map((c) => Math.round(255 * (c <= 0.0031308 ? 12.92 * c : 1.055 * c ** (1 / 2.4) - 0.055)).toString(16).padStart(2, '0')).join('');
}

/** How far apart two colors look (OKLab, x 100). */
function apart(a, b) {
  const [x, y] = [T.oklab(a), T.oklab(b)];
  return 100 * Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
}

cas('charts: every palette has its own series, told apart by color-blind readers too', () => {
  for (const pal of ['emeraude', 'forge', 'obsidienne', 'nocturne', 'editorial']) {
    for (const theme of ['sombre', 'clair']) {
      const own = jetonsDe(new RegExp(`^:root\\[data-theme="${theme}"\\]\\[data-palette="${pal}"\\]$`));
      assert.deepEqual(SERIES.filter((k) => !(k in own)), [], `${pal} ${theme}`);
    }
  }
  for (const [nom, j] of TOUTES_PALETTES) {
    for (const k of SERIES) {
      for (const f of ['bg', 'panel']) {
        const r = T.contrast(hex6(j[k]), hex6(j[f]));
        assert.ok(r >= 3, `${nom}: --${k} on --${f} ${r.toFixed(2)} < 3`);
      }
    }
    SERIES.forEach((a, i) => SERIES.slice(i + 1).forEach((b) => {
      const [x, y] = [hex6(j[a]), hex6(j[b])];
      assert.ok(apart(x, y) >= 10, `${nom}: --${a} and --${b} look alike`);
      for (const kind of ['protan', 'deutan']) {
        assert.ok(apart(seenBy(kind, x), seenBy(kind, y)) >= 8, `${nom}: --${a} and --${b} look alike (${kind})`);
      }
    }));
  }
});

cas('charts: no series wears gold, it is the human\'s', () => {
  for (const [nom, j] of TOUTES_PALETTES) {
    for (const k of SERIES) {
      const [, a, b] = T.oklab(hex6(j[k]));
      const hue = (Math.atan2(b, a) * 180 / Math.PI + 360) % 360;
      assert.ok(Math.hypot(a, b) < 0.04 || hue < 65 || hue > 105, `${nom}: --${k} is a gold (${Math.round(hue)}°)`);
    }
  }
});

cas('les palettes sombres surchargent chacune leurs jetons de fond, texte et accent', () => {
  const requis = ['bg', 'panel', 'panel-2', 'line', 'text', 'muted', 'faint', 'accent', 'accent-rgb', 'accent-2', 'accent-2-rgb', 'on-accent', 'scene-fond'];
  for (const pal of ['emeraude', 'forge', 'obsidienne', 'nocturne', 'editorial']) {
    const bloc = jetonsDe(new RegExp(`^:root\\[data-theme="sombre"\\]\\[data-palette="${pal}"\\]$`));
    const manquants = requis.filter((k) => !(k in bloc));
    assert.deepEqual(manquants, [], `palette ${pal}`);
  }
});

cas('all light palettes override their surface, text, accent, and scene ground tokens', () => {
  const required = ['bg', 'panel', 'panel-2', 'line', 'text', 'muted', 'faint', 'accent', 'accent-rgb', 'accent-2', 'accent-2-rgb', 'on-accent', 'scene-fond'];
  for (const pal of ['emeraude', 'forge', 'obsidienne', 'nocturne', 'editorial']) {
    const block = jetonsDe(new RegExp(`^:root\\[data-theme="clair"\\]\\[data-palette="${pal}"\\]$`));
    const missing = required.filter((k) => !(k in block));
    assert.deepEqual(missing, [], `light palette ${pal}`);
  }
});

cas('les deux thèmes (sombre / clair) définissent les mêmes jetons de texte et de fond', () => {
  const clairSeul = jetonsDe(/^\[data-theme="clair"\]$/);
  const manquants = [...TEXTES, ...FONDS, 'line', 'on-accent', 'new-pill-bg', 'new-pill-fg', 'new-pill-border', 'new-pill-shadow',
    'work-diamond', 'work-diamond-edge', 'work-diamond-shadow', 'accent-rgb', 'bad-rgb', 'warn-rgb', 'live-rgb', 'shadow-rgb']
    .filter((k) => !SCENE.has(k) && !(k in clairSeul));
  assert.deepEqual(manquants, []);
});

cas('inverted new pill and faceted silver activity diamond tokens hold across all palettes', () => {
  for (const [nom, j] of TOUTES_PALETTES) {
    const ratio = T.contrast(hex6(j['new-pill-fg']), hex6(j['new-pill-bg']));
    assert.ok(ratio >= 7.0, `${nom}: --new-pill-fg on --new-pill-bg contrast ${ratio.toFixed(2)} < 7.0 (WCAG AAA)`);
    assert.match(j['work-diamond'], /^linear-gradient\(/, `${nom}: --work-diamond must be a two-tone faceted gradient`);
    assert.ok(j['work-diamond-edge'] && j['work-diamond-edge'].startsWith('#'), `${nom}: --work-diamond-edge hex color`);
    assert.match(j['work-diamond-shadow'], /^drop-shadow\(/, `${nom}: --work-diamond-shadow drop-shadow filter`);
  }
  assert.ok(!/\.nouveau[^{]*\{[^}]*--or-jonc/.test(CSS), 'no glossy metallic gradient on .nouveau pills');
  assert.ok(!/\.nouveau[^{]*\{[^}]*--ed-bead-shadow/.test(CSS), 'no specular bead shadow on .nouveau pills');
});

// -- session hues and Mermaid in light mode --------------------------------

cas('tints-pure : les fonds de chaque thème sont ceux d’odea.css', () => {
  assert.deepEqual(T.DARK_BACKGROUNDS, FONDS.map((f) => hex6(SOMBRE[f])));
  assert.deepEqual(T.LIGHT_BACKGROUNDS, FONDS.map((f) => hex6(CLAIR[f])));
  assert.deepEqual(T.BACKGROUNDS, T.DARK_BACKGROUNDS);
});

cas('teintes en clair : ≥ 4,5:1 sur les fonds clairs, toutes cases, douze nuances', () => {
  for (let slot = 0; slot < T.SLOT_COLORS.length; slot += 1) {
    const t = T.createTints((i) => `repli${i}`, T.LIGHT_BACKGROUNDS);
    t.poser({ slots: { r: slot }, takeovers: {} });
    const vus = [];
    for (let k = 0; k < 12; k += 1) {
      const c = t.couleur(`s${k}`, 'r');
      vus.push(c);
      for (const f of T.LIGHT_BACKGROUNDS) assert.ok(T.contrast(c, f) >= 4.5 - 1e-9, `case ${slot} nuance ${k} ${c} sur ${f}`);
      assert.ok(T.contrast(c, hex6(CLAIR.text)) >= 1.5, `${c} se confond avec le texte`);
    }
    assert.equal(new Set(vus).size, 12, `case ${slot} : nuances distinctes`);
    assert.ok(Math.abs(T.tintOk(vus[0]) - T.tintOk(T.SLOT_COLORS[slot])) < 8, `case ${slot} : même famille`);
  }
});

// All slots: in light mode, the lightness range that holds 4.5:1 is narrow; the 3rd
// and 4th shades of a slot squeeze there around 0.038 (the former palette already fell
// to 0.039 on green). Perception threshold: ~0.02.
cas('teintes en clair : les quatre premières sessions d’un dépôt restent séparables', () => {
  for (let slot = 0; slot < T.SLOT_COLORS.length; slot += 1) {
    const t = T.createTints((i) => `r${i}`, T.LIGHT_BACKGROUNDS);
    t.poser({ slots: { lien: slot }, takeovers: {} });
    const cols = ['a', 'b', 'c', 'd'].map((c) => t.couleur(c, 'lien'));
    for (let i = 0; i < cols.length; i += 1) for (let k = i + 1; k < cols.length; k += 1) assert.ok(T.gap(cols[i], cols[k]) >= 0.035, `case ${slot} : ${cols[i]} / ${cols[k]}`);
  }
});

cas('teintes : le thème sombre ne change pas (même résultat avec ou sans fonds explicites)', () => {
  const a = T.createTints((i) => `r${i}`); const b = T.createTints((i) => `r${i}`, T.DARK_BACKGROUNDS);
  a.poser({ slots: { x: 5, y: 0 } }); b.poser({ slots: { x: 5, y: 0 } });
  for (const c of ['1', '2', '3']) { assert.equal(a.couleur(c, 'x'), b.couleur(c, 'x')); assert.equal(a.couleur('y' + c, 'y'), b.couleur('y' + c, 'y')); }
});

cas('repli des sessions sans dépôt : ajusté au thème, ≥ 4,5:1 dans les deux', () => {
  for (const fonds of [T.DARK_BACKGROUNDS, T.LIGHT_BACKGROUNDS]) {
    for (let i = 0; i < 20; i += 1) {
      const c = T.sessionFold(i, fonds);
      assert.match(c, /^#[0-9a-f]{6}$/);
      for (const f of fonds) assert.ok(T.contrast(c, f) >= 4.5 - 1e-9, `repli ${i} ${c} sur ${f}`);
    }
  }
  assert.equal(T.sessionFold(0, T.DARK_BACKGROUNDS), '#7dd0f5', 'le sombre garde la palette d’avant');
});

cas('Mermaid en clair : texte des nœuds et des notes ≥ 4,5:1, mode clair', () => {
  const v = P.mermaidVariables(CLAIR, true);
  assert.equal(v.darkMode, false);
  const tv = v.themeVariables;
  for (const [txt, fond] of [['primaryTextColor', 'primary'], ['secondaryTextColor', 'secondary'], ['noteTextColor', 'noteBkgColor'],
    ['actorTextColor', 'actorBkg'], ['taskTextColor', 'taskBkgColor'], ['textColor', 'background'], ['labelTextColor', 'labelBoxBkg']]) {
    assert.ok(T.contrast(hex6(tv[txt]), hex6(tv[fond])) >= 4.5, `${txt} sur ${fond}`);
  }
  assert.equal(tv.background, CLAIR.bg);
});

// -- Halo skin on all palettes -------------------------------

/** A color `#rrggbb` or `rgba(r,g,b,a)` as [r, g, b, a]. */
function rgba(v) {
  const s = v.trim();
  if (s.startsWith('#')) { const h = hex6(s).slice(1); return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).concat(1); }
  const m = s.match(/^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)\s*(?:,\s*([\d.]+)\s*)?\)$/);
  assert.ok(m, `couleur illisible : ${v}`);
  return [+m[1], +m[2], +m[3], m[4] == null ? 1 : +m[4]];
}
const versHex = (c) => '#' + c.slice(0, 3).map((x) => Math.round(x).toString(16).padStart(2, '0')).join('');
/** Opaque background, then veils on top (alpha): the composed color. */
function compose(fond, ...voiles) {
  let c = rgba(fond).slice(0, 3);
  for (const v of voiles) { const [r, g, b, a] = rgba(v); c = [c[0] * (1 - a) + r * a, c[1] * (1 - a) + g * a, c[2] * (1 - a) + b * a]; }
  return versHex(c);
}
/** The composed backgrounds of the skin, on which text sits. */
function fondsHalo(j) {
  return {
    // the aurora behind the page, its three halos stacked at their strongest (upper bound)
    aurore: compose(j.bg, j['aurore-1'], j['aurore-2'], j['aurore-3']),
    // the user's bubble: panel tinted with both ends of the gradient
    bulle: compose(j.panel, j['bubble-1'], j['bubble-2']),
    // the header and the tab bar: panel under a reflection
    barre: compose(j.panel, j['glass-reflection']),
  };
}
const FONDS_HALO = ['aurore', 'bulle', 'barre'];
const CSS_BRUT = readFileSync(STATIC + 'odea.css', 'utf8');
const iHalo = CSS_BRUT.indexOf('===== Halo dressing =====');
const HALO = iHalo < 0 ? '' : CSS_BRUT.slice(iHalo);

/** The rules (selector, body) of a piece of stylesheet, @media included. */
const regles = (txt) => [...txt.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
  .map((r) => ({ sel: r[1].trim(), corps: r[2] }));
/** The layers of a `background:` (commas outside parentheses). */
function couches(v) {
  const out = []; let prof = 0; let cur = '';
  for (const ch of v) {
    if (ch === '(') prof += 1; else if (ch === ')') prof -= 1;
    if (ch === ',' && prof === 0) { out.push(cur.trim()); cur = ''; } else cur += ch;
  }
  out.push(cur.trim());
  return out;
}

cas('Geist: font files in web/fonts, declared in @font-face, served by Go server', () => {
  const staticGo = readFileSync(STATIC + '../server/internal/adapters/httpapi/static.go', 'utf8');
  assert.ok(staticGo.includes('"/static/fonts/"'), '/static/fonts/ served by static.go');
  for (const [famille, fichier] of [['Geist', 'Geist-VF.woff2'], ['Geist Mono', 'GeistMono-VF.woff2']]) {
    assert.ok(readFileSync(STATIC + 'fonts/' + fichier).length > 10000, fichier);
    const re = new RegExp(`@font-face\\s*\\{[^}]*font-family:\\s*'${famille}'[^}]*url\\('/static/fonts/${fichier}'\\)\\s*format\\('woff2'\\)`);
    assert.ok(re.test(CSS), `@font-face ${famille}`);
  }
  const licence = readFileSync(STATIC + 'fonts/OFL-Geist.txt', 'utf8');
  assert.ok(licence.includes('Geist') && licence.includes('SIL OPEN FONT LICENSE Version 1.1'), 'licence OFL de Geist');
  for (const [style, fichier] of [['normal', 'Fraunces.ttf'], ['italic', 'Fraunces-Italic.ttf']]) {
    assert.ok(readFileSync(STATIC + 'fonts/' + fichier).length > 10000, fichier);
    const re = new RegExp(`@font-face\\s*\\{[^}]*font-family:\\s*'Fraunces'[^}]*font-style:\\s*${style}[^}]*url\\('/static/fonts/${fichier}'\\)\\s*format\\('truetype'\\)`);
    assert.ok(re.test(CSS), `@font-face Fraunces ${style}`);
  }
  const licenceF = readFileSync(STATIC + 'fonts/OFL-Fraunces.txt', 'utf8');
  assert.ok(licenceF.includes('Fraunces') && licenceF.includes('SIL OPEN FONT LICENSE Version 1.1'), 'licence OFL de Fraunces');
  assert.ok(!/@import|url\(\s*['"]?(https?:)?\/\//i.test(CSS), 'aucune ressource distante');
});

cas('Geist en tête des familles, IBM Plex en repli', () => {
  assert.match(SOMBRE.sans, /^'Geist',\s*'IBM Plex Sans'/);
  assert.match(SOMBRE.mono, /^'Geist Mono',\s*'IBM Plex Mono'/);
});

for (const [nom, j] of TOUTES_PALETTES) {
  cas(`habillage ${nom} : tout texte ≥ 4,5:1 sur l’aurore, la bulle de l’utilisateur et les barres`, () => {
    const f = fondsHalo(j);
    const bas = [];
    for (const t of TEXTES) {
      if (!j[t] || !j[t].startsWith('#')) continue;
      for (const k of FONDS_HALO) { const r = T.contrast(hex6(j[t]), f[k]); if (r < 4.5) bas.push(`--${t} sur ${k} : ${r.toFixed(2)}`); }
    }
    assert.deepEqual(bas, []);
  });
  cas(`habillage ${nom} : texte des boutons ≥ 4,5:1 sur chaque arrêt du dégradé`, () => {
    for (const k of ['grad-1', 'grad-2', 'grad-3', 'accent-2']) {
      const r = T.contrast(hex6(j['on-accent']), hex6(j[k]));
      assert.ok(r >= 4.5, `--on-accent sur --${k} : ${r.toFixed(2)}`);
    }
  });
  cas(`habillage ${nom} : le titre en dégradé ≥ 4,5:1 sur la page et l’aurore`, () => {
    const f = fondsHalo(j);
    for (const k of ['title-2', 'title-3']) {
      for (const fond of [hex6(j.bg), f.aurore]) {
        const r = T.contrast(hex6(j[k]), fond);
        assert.ok(r >= 4.5, `--${k} sur ${fond} : ${r.toFixed(2)}`);
      }
    }
  });
}

cas('waves of the Network view (3D scene): >= 4.5:1 on the scene ground, and never gold', () => {
  for (const [nom, j] of TOUTES_PALETTES) {
    const wave = hex6(j['scene-wave']);
    const r = T.contrast(wave, hex6(j['scene-fond']));
    assert.ok(r >= 4.5, `${nom} --scene-wave : ${r.toFixed(2)}`);
    // gold is the human's: yellow to orange hues, unless almost grey
    const [, a, b] = T.oklab(wave);
    const hue = (Math.atan2(b, a) * 180 / Math.PI + 360) % 360;
    assert.ok(Math.hypot(a, b) < 0.03 || hue < 40 || hue > 115, `${nom} --scene-wave ${wave} is gold (hue ${hue.toFixed(0)})`);
  }
});

cas('repository names (3D scene): >= 4.5:1 on all three grounds across all dark and light palettes', () => {
  for (const [nom, j] of TOUTES_PALETTES) {
    const fonds = FONDS.map((f) => hex6(j[f]));
    for (let i = 0; i < T.SLOT_COLORS.length; i += 1) {
      for (const f of fonds) {
        const r = T.contrast(hex6(j[`scene-depot-${i}`]), f);
        assert.ok(r >= 4.5, `${nom} --scene-depot-${i} sur ${f} : ${r.toFixed(2)}`);
      }
    }
  }
});

cas('texte sur fond opaque : aucun backdrop-filter, les surfaces à texte finissent sur un jeton opaque', () => {
  assert.ok(HALO.length > 0, 'section du lot 3 introuvable');
  assert.ok(!/backdrop-filter/.test(CSS), 'le verre est un décor : pas de surface transparente sous du texte');
  const OPAQUES = /^var\(--(bg|panel|panel-2)\)$/;
  const SURFACES = ['.top', '.top .nav', '.msg-body', '.msg.mine .msg-body', '.cmp-text', '.card', '.pt-fil', '.menu-pop', '.thread-col .composer'];
  for (const { sel, corps } of regles(HALO)) {
    const s = sel.split(',').map((x) => x.trim()).filter((x) => SURFACES.includes(x.replace(/^\[data-theme="clair"\]\s+/, '')));
    if (!s.length) continue;
    for (const [, v] of corps.matchAll(/(?<![\w-])background\s*:\s*([^;]+)/g)) {
      const c = couches(v);
      assert.match(c[c.length - 1], OPAQUES, `${sel} : dernière couche « ${c[c.length - 1]} »`);
    }
  }
});

cas('mobile : onglets en bas, sous le pouce — fixés, zone sûre, cibles de 44 px', () => {
  const mob = [...HALO.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/@media\s*\(max-width:\s*640px\)\s*\{((?:[^{}]*\{[^{}]*\})*)[^{}]*\}/g)].map((m) => m[1]).join('\n');
  const r = regles(mob);
  const decl = (sel, prop) => r.filter((x) => x.sel.split(',').map((s) => s.trim()).includes(sel))
    .map((x) => (x.corps.match(new RegExp(`(?<![\\w-])${prop}\\s*:\\s*([^;]+)`)) || [])[1]).filter(Boolean).pop();
  assert.equal(decl('.top .nav', 'position'), 'fixed');
  assert.match(decl('.top .nav', 'bottom') || '', /env\(safe-area-inset-bottom\)/);
  assert.ok(parseFloat(decl('.top .nav .tab', 'min-height')) >= 44, 'cible de 44 px');
  assert.match(decl('#app', 'padding-bottom') || '', /env\(safe-area-inset-bottom\)/, 'la page s’arrête au-dessus de la barre');
});

// GH #3: an opacity below 1 on text lowers its contrast under what the token tests
// measure (--muted × 0.6 fails in every palette). On the Machines screen and its inventory
// lines, no rule that carries text may lower it; a disabled control may, and so may the
// listed decorations without text.
cas('Machines screen: no opacity below 1 on text (#view-postes, .inv-, .dp-)', () => {
  const SCOPE = /#view-postes|\.inv-|\.dp-/;
  const ALLOWED = /:disabled|\[aria-disabled/;
  const NO_TEXT = ['::before', '::after', '.mc-ic'];
  const offenders = [];
  for (const { sel, corps } of regles(CSS)) {
    if (!SCOPE.test(sel)) continue;
    for (const [, v] of corps.matchAll(/(?<![\w-])opacity\s*:\s*([\d.]+)/g)) {
      if (Number(v) >= 1) continue;
      const parts = sel.split(',').map((x) => x.trim()).filter((x) => SCOPE.test(x)
        && !ALLOWED.test(x) && !NO_TEXT.some((d) => x.endsWith(d)));
      if (parts.length) offenders.push(`${parts.join(', ')} { opacity: ${v} }`);
    }
  }
  assert.deepEqual(offenders, [], 'text keeps full opacity: use color: var(--muted) and a non-colour cue');
});

// The contrast table, for the report: node tests/front/theme.test.mjs --rapport
if (process.argv.includes('--rapport')) {
  for (const [nom, j] of TOUTES_PALETTES) {
    const f = fondsHalo(j);
    console.log(`\n| ${nom}, habillage | jeton | aurore ${f.aurore} | bulle ${f.bulle} | barre ${f.barre} |\n|---|---|---|---|---|`);
    let min = Infinity;
    for (const t of TEXTES) {
      if (!j[t] || !j[t].startsWith('#')) continue;
      const rs = FONDS_HALO.map((k) => T.contrast(hex6(j[t]), f[k]));
      min = Math.min(min, ...rs);
      console.log(`| | --${t} | ${rs.map((x) => x.toFixed(2)).join(' | ')} |`);
    }
    const boutons = ['grad-1', 'grad-2', 'grad-3', 'accent-2'].map((k) => `--${k} ${T.contrast(hex6(j['on-accent']), hex6(j[k])).toFixed(2)}`);
    console.log(`texte des boutons (--on-accent) : ${boutons.join(', ')}`);
    console.log(`pire contraste ${nom}, habillage : ${min.toFixed(2)}:1`);
  }
}
if (process.argv.includes('--rapport')) {
  for (const [nom, j] of TOUTES_PALETTES) {
    const parTexte = new Map();
    for (const [t, f, r] of rapport(nom, j)) { if (!parTexte.has(t)) parTexte.set(t, {}); parTexte.get(t)[f] = r; }
    console.log(`\n| ${nom} | jeton | bg | panel | panel-2 | accent | warn |\n|---|---|---|---|---|---|---|`);
    for (const [t, rs] of parTexte) {
      const c = (f) => (rs[f] == null ? '' : rs[f].toFixed(2));
      console.log(`| | --${t} \`${t === 'on-accent' ? j['on-accent'] : j[t]}\` | ${c('bg')} | ${c('panel')} | ${c('panel-2')} | ${c('accent')} | ${c('warn')} |`);
    }
    const min = Math.min(...rapport(nom, j).map((x) => x[2]));
    console.log(`pire contraste ${nom} : ${min.toFixed(2)}:1`);
  }
}

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
