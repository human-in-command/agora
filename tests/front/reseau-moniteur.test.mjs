// Pure unit tests: the activity monitor of the Network view on the phone. Everything
// is read from GET /api/ui/overview: the series per line (session–thread,
// human–thread), the `recents` counters, the last messages of each thread (`last3`).
//
// COMMAND (from the repository root):
//   node tests/front/reseau-moniteur.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let R;
try {
  R = await import(fileURLToPath(new URL(dossier + 'network-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const fils = [
  { id: 1, subject: 'Un', series: [1, 0, 2], recent: 2, messages: 3,
    sessions: [{ code: 'aaa', messages: 2, recent: 2, series: [0, 0, 2] }],
    humans: [{ handle: 'clara@agora', messages: 1, recent: 0, series: [1, 0, 0] }] },
  { id: 2, subject: 'Deux', series: [0, 3, 0], recent: 0, messages: 3,
    sessions: [{ code: 'aaa', messages: 1, recent: 0, series: [0, 1, 0] },
               { code: 'bbb', messages: 2, recent: 0, series: [0, 2, 0] }],
    humans: [] },
];

cas('serieActeur : la somme des séries de ses traits, tranche par tranche', () => {
  assert.deepEqual(R.actorSeries(fils, 3, { code: 'aaa' }), [0, 1, 2]);
  assert.deepEqual(R.actorSeries(fils, 3, { code: 'bbb' }), [0, 2, 0]);
  assert.deepEqual(R.actorSeries(fils, 3, { handle: 'clara@agora' }), [1, 0, 0]);
});

cas('serieActeur : null sans trait qui porte de série (place laissée vide)', () => {
  assert.equal(R.actorSeries(fils, 3, { code: 'zzz' }), null);
  const anciens = [{ sessions: [{ code: 'aaa', messages: 4 }], humans: [] }];
  assert.equal(R.actorSeries(anciens, 3, { code: 'aaa' }), null);
  assert.equal(R.actorSeries(null, 3, { code: 'aaa' }), null);
});

cas('filPrincipal : le fil où il a le plus écrit récemment, puis sur la période', () => {
  assert.equal(R.mainThread(fils, { code: 'aaa' }).id, 1);
  assert.equal(R.mainThread(fils, { code: 'bbb' }).id, 2);
  assert.equal(R.mainThread(fils, { handle: 'clara@agora' }).id, 1);
  assert.equal(R.mainThread(fils, { code: 'zzz' }), null);
});

cas('derniereTranche : la dernière tranche qui a parlé, -1 sinon', () => {
  assert.equal(R.lastSlice([0, 2, 0, 1, 0]), 3);
  assert.equal(R.lastSlice([0, 0]), -1);
  assert.equal(R.lastSlice(null), -1);
});

cas('ordreActeurs : récents, puis occupé, puis dernière tranche, puis volume', () => {
  const l = [
    { nom: 'calme', recents: 0, occupe: false, derniere: 2, messages: 50 },
    { nom: 'vif', recents: 3, occupe: false, derniere: 9, messages: 4 },
    { nom: 'tour', recents: 0, occupe: true, derniere: 1, messages: 1 },
    { nom: 'tot', recents: 0, occupe: false, derniere: 8, messages: 2 },
    { nom: 'tres-vif', recents: 7, occupe: false, derniere: 9, messages: 1 },
  ];
  assert.deepEqual(l.slice().sort(R.actorOrder).map((x) => x.nom), ['tres-vif', 'vif', 'tour', 'tot', 'calme']);
});

cas('classerFils : la chaleur d\u2019abord, puis les récents, puis le volume ; copie', () => {
  const t = [{ id: 1, recent: 0, messages: 9 }, { id: 2, recent: 1, messages: 1 },
             { id: 3, recent: 0, messages: 2 }];
  const chaleur = { 1: 0.2, 2: 0.2, 3: 0.9 };
  assert.deepEqual(R.classifyThreads(t, (x) => chaleur[x.id]).map((x) => x.id), [3, 2, 1]);
  assert.deepEqual(t.map((x) => x.id), [1, 2, 3]);
});

cas('niveauChaleur : 0 à 4, borné', () => {
  assert.equal(R.heatLevel(0), 0);
  assert.equal(R.heatLevel(0.1), 0);
  assert.equal(R.heatLevel(0.5), 2);
  assert.equal(R.heatLevel(0.95), 4);
  assert.equal(R.heatLevel(3), 4);
  assert.equal(R.heatLevel(-1), 0);
  assert.equal(R.heatLevel(NaN), 0);
});

cas('enDirect : les derniers messages de tous les fils, du plus récent, bornés', () => {
  const t = [
    { id: 1, subject: 'Un', last3: [{ id: 10, created_at: '2026-10-10T10:00:00.123456Z' },
                                   { id: 12, created_at: '2026-10-10T10:05:00Z' }] },
    { id: 2, subject: 'Deux', last3: [{ id: 11, created_at: '2026-10-10T10:02:00.5Z' }] },
    { id: 3, subject: 'Trois' },
  ];
  const d = R.live(t, 2);
  assert.deepEqual(d.map((x) => x.m.id), [12, 11]);
  assert.equal(d[0].fil.subject, 'Un');
  assert.equal(d[1].fil.id, 2);
  assert.deepEqual(R.live(null, 3), []);
});

cas('enDirect : un même message vu deux fois ne compte qu\u2019une fois', () => {
  const m = { id: 5, created_at: '2026-10-10T10:00:00Z' };
  assert.equal(R.live([{ id: 1, last3: [m, m] }], 5).length, 1);
});

cas('initiales : deux lettres du nom, sans les mots-outils ni la ponctuation', () => {
  assert.equal(R.initials('Expert Agora'), 'EA');
  assert.equal(R.initials('Intégrateur — Thomas'), 'IT');
  assert.equal(R.initials('Lot 616'), 'L6');
  assert.equal(R.initials('Expert UX UI Agora'), 'EU');
  assert.equal(R.initials('clara'), 'CL');
  assert.equal(R.initials('Étude de la scène'), 'ÉS');
  assert.equal(R.initials(''), '?');
  assert.equal(R.initials(null), '?');
});

cas('ageCourt : « 4 min », « 2 h », « 3 j » ; moins d\u2019une minute dit', () => {
  assert.equal(R.shortAge(20), '< 1 min');
  assert.equal(R.shortAge(4 * 60 + 10), '4 min');
  assert.equal(R.shortAge(59 * 60), '59 min');
  assert.equal(R.shortAge(2 * 3600 + 100), '2 h');
  assert.equal(R.shortAge(3 * 86400), '3 j');
  assert.equal(R.shortAge(null), '');
  assert.equal(R.shortAge(-5), '< 1 min');
});

cas('cheminPouls : une ligne de la série à l\u2019échelle commune, plate sans message', () => {
  assert.equal(R.pulsePath([0, 2, 4], 4, 20, 10), 'M0 9 L10 4.5 L20 0');
  assert.equal(R.pulsePath([0, 0], 4, 10, 10), 'M0 9 L10 9');
  // a single point: the line holds the whole width
  assert.equal(R.pulsePath([2], 2, 30, 10), 'M0 0 L30 0');
  assert.equal(R.pulsePath([], 2, 30, 10), '');
});

cas('reperesAxe : début, tiers, deux tiers de la période', () => {
  assert.deepEqual(R.axisMarkers(36), [0, 12, 24]);
  assert.deepEqual(R.axisMarkers(1), [0]);
  assert.deepEqual(R.axisMarkers(0), []);
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
