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
// -- the last hour against the same hour of the days before --
const HEURE = [{ provider: 'anthropic', tokens: [90, 40, 60, 50, 0] }, { provider: 'google', tokens: [10, 0, 0, 0, 0] }];
cas('the last hour is unusual only beyond what every day showed', () => {
  assert.deepEqual(P.lastHourPace(HEURE, 4), { tokens: 100, days: 4, kind: 'more' });
  assert.equal(P.lastHourPace([{ tokens: [60, 50, 60, 40] }], 3).kind, 'same');
  assert.equal(P.lastHourPace([{ tokens: [40, 50, 60, 40] }], 3).kind, 'same');
  assert.equal(P.lastHourPace([{ tokens: [39, 50, 60, 40] }], 3).kind, 'less');
});
cas('an hour that is usually empty is unusual as soon as it is not', () => {
  assert.equal(P.lastHourPace([HEURE[1]], 4).kind, 'more');
});
cas('too few days, or nothing at all: nothing is said', () => {
  assert.equal(P.lastHourPace(HEURE, 2), null);
  assert.equal(P.lastHourPace([], 6), null);
  assert.equal(P.lastHourPace(HEURE, undefined), null);
});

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
  assert.deepEqual(b[2].sessions, [{ id: 1, value: 90 }, { id: 2, value: 10 }]);
  assert.equal(b[1].from, Date.parse('2026-12-08T10:01:00Z'));
  assert.equal(b[1].to - b[1].from, 60_000);
});

cas('pics : ceux qui dépassent, et la session qui pèse le plus', () => {
  const barre = (total, id = 1) => ({ total, sessions: total ? [{ id, value: total * 0.8 }, { id: 99, value: total * 0.2 }] : [] });
  const bars = [10, 12, 60, 11, 0, 10, 13, 40, 12].map((v, i) => barre(v, i));
  assert.deepEqual(P.spikes(bars).map((x) => [x.index, x.id, x.part]), [[2, 2, 0.8], [7, 7, 0.8]]);
  assert.deepEqual(P.spikes([10, 12, 60].map((v) => barre(v))), [], 'trop peu de barres pour parler de pic');
});

cas('lissage : il suit le rythme, et se tait quand presque tout est vide', () => {
  assert.deepEqual(P.smooth([5, 5, 5, 5]), [5, 5, 5, 5]);
  assert.deepEqual(P.smooth([0, 0, 9, 0, 0]), []);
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

cas('découpe : par fournisseur, sauf s’il n’en reste qu’un', () => {
  assert.equal(P.defaultSplit([{ provider: 'google' }, { provider: 'zai' }]), 'provider');
  assert.equal(P.defaultSplit([{ provider: 'google' }, { provider: 'google' }]), 'session');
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
