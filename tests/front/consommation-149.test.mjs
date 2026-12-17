// the pure part of the Consumption screen (toggle of the Sessions view) — the
// filters, the pie slices (the human's choice), the geometry of the arcs and the
// formats.
//
// COMMAND (from the repository root):
//   node tests/front/consommation-149.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/usage-pure.js', import.meta.url));
let P;
try {
  P = await import(chemin);
} catch (e) {
  console.error(`usage-pure.js ne se charge pas : ${e.message}`);
  process.exit(1);
}

let ok = 0;
function cas(nom, f) {
  try { f(); ok += 1; }
  catch (e) { console.error(`✗ ${nom}\n  ${e.message}`); process.exitCode = 1; }
}

// -- grouping, colors, pie slices --
const PARTS = (groupes) => P.pieShares(groupes,
  P.assignSlots(null, groupes.map((g) => g.key)), (k) => `nom ${k}`);

cas('groupes : les jetons s’ajoutent, le plus gros d’abord, l’inconnu ne fait pas un groupe', () => {
  const g = P.groupRows([{ d: 'a', tokens: 1 }, { d: 'b', tokens: 5 }, { d: 'a', tokens: 2 }, { d: '', tokens: 9 }],
    (r) => r.d);
  assert.deepEqual(g.map((x) => [x.key, x.tokens, x.sessions]), [['b', 5, 1], ['a', 3, 2]]);
});

cas('couleurs : une courbe garde la sienne quand le classement bouge', () => {
  const un = P.assignSlots(null, ['a', 'b', 'c']);
  assert.deepEqual([...un], [['a', 1], ['b', 2], ['c', 3]]);
  const deux = P.assignSlots(un, ['c', 'd', 'a']);
  assert.equal(deux.get('a'), 1);
  assert.equal(deux.get('c'), 3);
  assert.equal(deux.get('d'), 2);            // the one b let go of
});

cas('colors: one that left comes back with its own, unless a bigger one wears it', () => {
  const held = new Map([['a', 1], ['b', 2], ['c', 2]]);
  assert.deepEqual([...P.assignSlots(held, ['b', 'a'])], [['b', 2], ['a', 1]]);
  assert.deepEqual([...P.assignSlots(held, ['c', 'b'])], [['c', 2], ['b', 1]]);
});

cas('colors: a known provider keeps its own, an unknown one gets one too', () => {
  const m = P.providerSlots(['acme', 'zai', 'google']);
  assert.deepEqual([m.get('google'), m.get('zai')], [1, 4]);
  assert.ok(m.get('acme') && ![1, 4].includes(m.get('acme')));
  assert.equal(P.providerSlots(['google']).get('google'), P.providerSlots(['google', 'acme']).get('google'));
});

cas('colors: the biggest providers get one, known or not, never the same twice', () => {
  const keys = ['mistral', 'local', 'anthropic', 'xai', 'kilo', 'openrouter', 'google', 'cursor'];
  const m = P.providerSlots(keys);
  assert.deepEqual([...m.keys()].sort(), keys.slice(0, P.CHART_SLOTS).sort());
  assert.equal(new Set(m.values()).size, P.CHART_SLOTS);
  assert.deepEqual([m.get('anthropic'), m.get('mistral')], [3, 6]);
});

cas('legend: what the chart shows, the biggest first, the grey named last', () => {
  const slots = new Map([['a', 1], ['b', 2], ['idle', 3]]);
  const bars = [{ parts: [{ key: 'a', value: 5 }, { key: null, value: 90 }] }, { parts: [{ key: 'b', value: 9 }] }];
  assert.deepEqual(P.legendEntries(bars, slots), [{ key: 'b', slot: 2 }, { key: 'a', slot: 1 }, { key: null, slot: 0 }]);
  assert.deepEqual(P.legendEntries([{ parts: [{ key: 'a', value: 5 }] }], slots), [{ key: 'a', slot: 1 }]);
  assert.deepEqual(P.legendEntries([], slots), []);
});

cas('couleurs : jamais plus que ce qui se distingue, jamais deux fois la même', () => {
  const m = P.assignSlots(null, Array.from({ length: 9 }, (_, i) => `k${i}`));
  assert.equal(m.size, P.CHART_SLOTS);
  assert.equal(new Set(m.values()).size, P.CHART_SLOTS);
});

cas('parts : somme à 1, le reste en « autres »', () => {
  const parts = PARTS(Array.from({ length: 9 }, (_, i) => ({ key: `d${i}`, tokens: 10, sessions: 1 })));
  assert.equal(parts.length, P.CHART_SLOTS + 1);
  assert.equal(parts.at(-1).nom, 'autres');
  assert.equal(parts.at(-1).slot, 0);
  assert.equal(parts.at(-1).n, null);
  assert.ok(Math.abs(parts.reduce((x, p) => x + p.part, 0) - 1) < 1e-9);
});

cas('parts : sans jeton, rien — jamais un camembert vide inventé', () => {
  assert.deepEqual(PARTS([]), []);
  assert.deepEqual(PARTS([{ key: 'a', tokens: 0 }]), []);
});

// -- the bars of the chart --
const CONSO = { since: '2026-12-08T10:00:00Z', step_s: 60, bar_count: 4 };
const LIGNES = [
  { id: 1, provider: 'google', bars: [[0, 10, 0, 0, 0], [2, 5, 5, 80, 0]] },
  { id: 2, provider: 'anthropic', bars: [[2, 1, 2, 3, 4]] },
  { id: 3, provider: 'zai', bars: [[9, 1, 1, 1, 1]] },          // outside the window: ignored
];

cas('barres : une par tranche, empilées, les vides restent vides', () => {
  const b = P.usageBars(CONSO, LIGNES, (s) => s.provider, new Map([['anthropic', 1]]));
  assert.deepEqual(b.map((x) => x.total), [10, 0, 100, 0]);
  assert.deepEqual(b[2].parts, [{ key: 'anthropic', value: 10 }, { key: null, value: 90 }]);
  assert.equal(b[1].from, Date.parse('2026-12-08T10:01:00Z'));
  assert.equal(b[1].to - b[1].from, 60_000);
});

cas('stream: one layer per key that used something, through the real totals', () => {
  const bars = [[4, 0], [10, 30], [0, 0]].map(([a, b]) => ({
    parts: [{ key: 'a', value: a }, { key: null, value: b }].filter((p) => p.value) }));
  const layers = P.streamLayers(bars, ['a', 'idle', null], 50);
  assert.deepEqual(layers.map((l) => l.key), ['a', null]);
  // Every height drawn, control points included, is one of the totals: no overshoot.
  const heights = (d) => new Set([...d.matchAll(/-?[\d.]+ (-?[\d.]+)/g)].map((m) => Number(m[1])));
  assert.deepEqual([...heights(layers[0].edge)].sort((x, y) => x - y), [80, 92, 100]);
  assert.deepEqual([...heights(layers[1].edge)].sort((x, y) => x - y), [20, 92, 100]);
  assert.ok(layers.every((l) => l.area.startsWith(l.edge) && l.area.endsWith('Z')));
});

cas('axe : un sommet rond juste au-dessus', () => {
  assert.equal(P.axisTop(197), 200);
  assert.equal(P.axisTop(213e6), 240e6);
  assert.equal(P.axisTop(0), 1);
});

cas('axe : les heures rondes de Paris', () => {
  const t = P.axisTimes('24h', Date.parse('2026-12-08T09:10:00Z'), Date.parse('2026-12-09T09:10:00Z'));
  assert.equal(new Date(t[0]).toISOString(), '2026-12-08T11:00:00.000Z');     // noon in Paris
  assert.equal(t[1] - t[0], 4 * 3600e3);
});

cas('splits: only what tells the rows apart', () => {
  const dims = [{ key: 'provider', of: (r) => r.provider }, { key: 'model', of: (r) => r.model }];
  const keys = (rows) => P.splittingDims(rows, dims).map((d) => d.key);
  assert.deepEqual(keys([{ provider: 'google', model: 'a' }, { provider: 'zai', model: 'b' }]), ['provider', 'model']);
  assert.deepEqual(keys([{ provider: 'google', model: 'a' }, { provider: 'google', model: 'b' }]), ['model']);
  assert.deepEqual(keys([]), []);
});

cas('one bar: who consumed in it, and how much', () => {
  assert.deepEqual(P.rowsInBar(LIGNES, 2).map((r) => [r.id, r.tokens]), [[1, 90], [2, 10]]);
  assert.deepEqual(P.rowsInBar(LIGNES, 1), []);
});

// -- arcsCamembert: one path per slice, noon at the top --
cas('arcs : autant de chemins que de parts, départ à midi', () => {
  const parts = PARTS([{ key: 'a', tokens: 75 }, { key: 'b', tokens: 25 }]);
  const arcs = P.pieArcs(parts);
  assert.equal(arcs.length, 2);
  assert.ok(arcs[0].d.startsWith('M 21 5.08'), arcs[0].d);   // noon, on the circle
  assert.ok(arcs[0].d.includes(' 0 0 1 ') || arcs[0].d.includes(' 0 1 1 '), 'arc mineur ou majeur');
});

cas('arcs : une part seule fait son tour entier (deux demi-cercles)', () => {
  const arcs = P.pieArcs(PARTS([{ key: 'a', tokens: 10 }]));
  assert.equal(arcs.length, 1);
  assert.equal(arcs[0].d.match(/A /g).length, 2);
});

// -- fmtConso: short, in French --
cas('formats : 12, 352 k, 355 M, 2,48 Md', () => {
  assert.equal(P.fmtUsage(12), '12');
  assert.equal(P.fmtUsage(352_000), '352 k');
  assert.equal(P.fmtUsage(354_693_502), '355 M');
  assert.equal(P.fmtUsage(2_475_567_240), '2,48 Md');
  assert.equal(P.fmtUsage(13_000_000_000), '13 Md');
  assert.equal(P.fmtUsage(null), '—');
});

// -- the true geometry, models without effort, distinct colors --
cas('arcs : les parts sont des % du tour — 75 % finit à 9 h, pas à 27°', () => {
  const arcs = P.pieArcs(PARTS([{ key: 'a', tokens: 75 }, { key: 'b', tokens: 25 }]));
  // first slice: from noon (21 5.08) to 9 o'clock (5.08 21), by the large arc
  assert.match(arcs[0].d, /^M 21 5\.08\d* A 15\.9155 15\.9155 0 1 1 5\.08\d* 21(\.0+)?$/, arcs[0].d);
  // second: from 9 o'clock to noon, small arc
  assert.match(arcs[1].d, /^M 5\.08\d* 21(\.0+)? A 15\.9155 15\.9155 0 0 1 21 5\.08/, arcs[1].d);
});

cas('arcs : le tour entier passe par 6 h (deux demi-cercles)', () => {
  const [a] = P.pieArcs(PARTS([{ key: 'a', tokens: 10 }]));
  assert.ok(a.d.includes('21 36.91'), a.d);
});

cas('modèles : l’effort n’est pas un autre modèle', () => {
  assert.equal(P.baseModel('claude-sonnet-5-5-medium'), 'claude-sonnet-5-5');
  assert.equal(P.baseModel('claude-opus-5-5-xhigh'), 'claude-opus-5-5');
  assert.equal(P.baseModel('claude-opus-5-5-fast'), 'claude-opus-5-5-fast');   // a real model
  assert.equal(P.baseModel('GLM-5.3'), 'GLM-5.3');
});

cas('parts : « < 1 % » pour une miette, jamais « 0 % » à côté d’une valeur', () => {
  assert.equal(P.fmtPart(0.004), '< 1 %');
  assert.equal(P.fmtPart(0.47), '47 %');
  assert.equal(P.fmtPart(0), '0 %');
});

console.log(`consumption-149 : ${ok} cas ok`);
