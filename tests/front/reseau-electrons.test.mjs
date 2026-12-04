// Pure unit tests (the human's decision): "electrons" travel on the session–thread
// lines, both ways — from the session to the thread when it sends, from the thread to
// the session when a message is delivered to it. network-pure.js imports nothing
// (neither DOM nor network):
//  1. a delivery (a thread receipt moving forward) only makes an electron if it
//     brings a message from someone else, seen since the view was opened; a re-read
//     receipt (server margin) does not count twice;
//  2. each electron stays visible at least the duration of one trip (~3 s); a burst
//     goes out as staggered electrons, never as a single flash;
//  3. a message from a session absent from the graph re-reads the graph at once
//     (debounced), and its electron waits for the new line.
//
// COMMAND (from the repository root):
//   node tests/front/reseau-electrons.test.mjs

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

// --- 1. deliveries ---------------------------------------------------------
const msg = (id, fil, qui) => ({ id, thread_id: fil, qui });
const liv = (qui, fil, upto) => ({ qui, thread_id: fil, upto });

cas('une livraison apporte les messages des autres depuis le dernier reçu', () => {
  const e = R.createDeliveries(100);
  R.recordMessages(e, [msg(101, 88, 'A'), msg(102, 88, 'B'), msg(103, 90, 'A')]);
  assert.deepEqual(R.recordDeliveries(e, [liv('B', 88, 102)]),
    [{ qui: 'B', thread_id: 88, n: 1 }]);       // 101 from A; 102 is its own
  R.recordMessages(e, [msg(104, 88, 'A'), msg(105, 88, null)]);   // null: a human
  assert.deepEqual(R.recordDeliveries(e, [liv('B', 88, 105)]),
    [{ qui: 'B', thread_id: 88, n: 2 }]);
});

cas('un reçu relu (marge du serveur) ou qui ne couvre que les siens : rien', () => {
  const e = R.createDeliveries(100);
  R.recordMessages(e, [msg(101, 88, 'A'), msg(102, 88, 'B')]);
  assert.equal(R.recordDeliveries(e, [liv('B', 88, 102)]).length, 1);
  assert.deepEqual(R.recordDeliveries(e, [liv('B', 88, 102)]), []);
  assert.deepEqual(R.recordDeliveries(e, [liv('A', 88, 101)]), []);   // its own message
});

cas('avant l\'ouverture de la vue, rien n\'est rejoué', () => {
  const e = R.createDeliveries(100);
  assert.deepEqual(R.recordDeliveries(e, [liv('B', 88, 99)]), []);
  assert.deepEqual(R.recordDeliveries(e, [liv('B', 88, 100)]), []);
});

cas('la mémoire des messages reste bornée', () => {
  const e = R.createDeliveries(0);
  R.recordMessages(e, Array.from({ length: 5000 }, (_, i) => msg(i + 1, 88, 'A')));
  assert.ok(e.msgs.get(88).length <= R.ELECTRONS.memoire);
});

// --- 2. electron scheduling --------------------------------------
const O = R.ELECTRONS;

cas('un électron reste visible toute la durée de son trajet (>= 3 s)', () => {
  assert.ok(O.dureeMs >= 3000);
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }], 1000);
  assert.equal(R.advance(f, 1000).length, 1);
  assert.equal(R.advance(f, 1000 + O.dureeMs - 1).length, 1);
  assert.equal(R.advance(f, 1000 + O.dureeMs).length, 0);
  assert.equal(f.electrons.length, 0, 'le fini est retiré');
});

cas('une rafale sur un trait : des électrons décalés, pas un seul éclair', () => {
  const f = R.createQueue();
  R.schedule(f, [1, 2, 3].map(() => ({ lien: 'L', sens: 'envoi' })), 0);
  const debuts = f.electrons.map((x) => x.debut);
  assert.deepEqual(debuts, [0, O.ecartMs, 2 * O.ecartMs]);
  // halfway through the first one, all three are en route or waiting, distinct
  const a = R.advance(f, O.ecartMs * 2);
  assert.equal(a.length, 3);
  assert.equal(new Set(a.map((x) => x.p.toFixed(3))).size, 3);
});

cas('l\'électron suivant attend le précédent même d\'un sondage à l\'autre', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }], 0);
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }], 100);
  assert.equal(f.electrons[1].debut, O.ecartMs);
});

cas('les deux sens et deux traits ne s\'attendent pas', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }, { lien: 'L', sens: 'livraison' },
    { lien: 'M', sens: 'envoi' }], 0);
  assert.deepEqual(f.electrons.map((x) => x.debut), [0, 0, 0]);
});

cas('deux temps — la livraison part quand l\'envoi de son fil arrive', () => {
  const f = R.createQueue();
  R.schedule(f, [
    { lien: 'S', fil: 1, sens: 'livraison' }, // listed before: waits all the same
    { lien: 'A', fil: 1, sens: 'envoi' },
    { lien: 'S', fil: 1, sens: 'livraison' },
    { lien: 'H', fil: 1, sens: 'livraison' },
    { lien: 'T', fil: 2, sens: 'livraison' }, // no sending on thread 2
  ], 1000);
  const d = (lien) => f.electrons.filter((x) => x.lien === lien).map((x) => x.debut);
  assert.deepEqual(d('A'), [1000]);
  assert.deepEqual(d('S'), [1000 + O.dureeMs, 1000 + O.dureeMs + O.ecartMs]);
  assert.deepEqual(d('H'), [1000 + O.dureeMs]);
  assert.deepEqual(d('T'), [1000]);
  // the send touches the thread (p = 1) at the moment the delivery leaves it (p = 1)
  const t = 1000 + O.dureeMs;
  assert.equal(R.advance(f, t).find((x) => x.lien === 'S').p, 1);
});

cas('envoi : de la session (0) vers le fil (1) ; livraison : l\'inverse', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }, { lien: 'M', sens: 'livraison' }], 0);
  const [e1, l1] = R.advance(f, 1);
  assert.ok(e1.p < 0.05 && l1.p > 0.95);
  const [e2, l2] = R.advance(f, O.dureeMs - 1);
  assert.ok(e2.p > 0.95 && l2.p < 0.05);
  const [e3] = R.advance(f, O.dureeMs / 2);
  assert.ok(Math.abs(e3.p - 0.5) < 1e-9);
});

cas('la traînée suit l\'électron, du côté d\'où il vient', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }, { lien: 'M', sens: 'livraison' }], 0);
  const [e, l] = R.advance(f, O.dureeMs / 2);
  assert.equal(e.trainee.length, O.trainee);
  assert.ok(e.trainee.every((p) => p < e.p));
  assert.ok(l.trainee.every((p) => p > l.p));
  assert.ok(e.trainee.every((p) => p >= 0 && p <= 1));
});

cas('mouvement réduit : immobile au milieu du trait, visible la même durée', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi' }], 0);
  const [a] = R.advance(f, 10, { reduit: true });
  assert.equal(a.p, 0.5);
  assert.deepEqual(a.trainee, []);
  assert.equal(R.advance(f, O.dureeMs - 1, { reduit: true }).length, 1);
});

cas('une très longue rafale est bornée dans le temps', () => {
  const f = R.createQueue();
  R.schedule(f, Array.from({ length: 200 }, () => ({ lien: 'L', sens: 'envoi' })), 0);
  assert.ok(Math.max(...f.electrons.map((x) => x.debut)) <= O.attenteMaxMs);
  assert.ok(f.electrons.length <= O.parLienMax);
});

cas('l\'électron garde ce que l\'appelant lui donne (couleur)', () => {
  const f = R.createQueue();
  R.schedule(f, [{ lien: 'L', sens: 'envoi', couleur: '#abc' }], 0);
  assert.equal(R.advance(f, 0)[0].couleur, '#abc');
});

// --- 3. re-read and wait for the line -------------------------------------
cas('un trait absent relit le graphe, une fois par anti-rebond', () => {
  const r = R.createReread();
  assert.equal(R.mustReread(r, true, 0), true);
  assert.equal(R.mustReread(r, true, 1000), false);
  assert.equal(R.mustReread(r, true, O.relectureMs), true);
  assert.equal(R.mustReread(r, false, 10 * O.relectureMs), false);
});

cas('l\'électron d\'un trait absent attend le nouveau graphe, puis expire', () => {
  const att = R.createWaiter();
  R.retain(att, [{ code: 'x', sens: 'envoi' }, { code: 'y', sens: 'envoi' }], 0);
  const resoudre = (e) => (e.code === 'x' ? 't88|s:x' : null);
  assert.deepEqual(R.takeBack(att, resoudre, 10), [{ code: 'x', sens: 'envoi', lien: 't88|s:x' }]);
  assert.deepEqual(R.takeBack(att, resoudre, 20), []);       // x is gone
  assert.deepEqual(R.takeBack(att, (e) => 't|' + e.code, O.attenteTraitMs + 1), []);   // y has expired
});

// --- 4. brightness (the human: "much brighter") ---
// Former values: core 3 px, head at 0.95, first trail 0.44, no halo.
cas('la tête est un cœur plus gros qu\'avant, opaque, avec un halo additif large', () => {
  const t = R.electronLook(0, O.trainee);
  assert.ok(t.coeurPx >= 4, `cœur ${t.coeurPx} px`);
  assert.ok(t.opaciteCoeur >= 0.99 && t.opaciteCoeur <= 1);
  assert.ok(t.haloPx >= 4 * t.coeurPx, `halo ${t.haloPx} px`);
  assert.ok(t.opaciteHalo >= 0.7 && t.opaciteHalo <= 1);
});

cas('la traînée est nettement plus visible qu\'avant (0,44) et décroît vers la queue', () => {
  const a = Array.from({ length: O.trainee + 1 }, (_, k) => R.electronLook(k, O.trainee));
  assert.ok(a[1].opaciteCoeur >= 0.7, `première traînée ${a[1].opaciteCoeur}`);
  for (let k = 1; k <= O.trainee; k++) {
    assert.ok(a[k].opaciteCoeur < a[k - 1].opaciteCoeur);
    assert.ok(a[k].coeurPx < a[k - 1].coeurPx);
    assert.ok(a[k].haloPx < a[k - 1].haloPx);
    assert.ok(a[k].opaciteHalo < a[k - 1].opaciteHalo);
    assert.ok(a[k].opaciteCoeur > 0 && a[k].coeurPx > 0);
  }
  assert.ok(a[O.trainee].opaciteCoeur >= 0.3, 'la queue reste visible');
});

cas('le dernier point de traînée reste plus gros que l\'ancien', () => {
  assert.ok(R.electronLook(O.trainee, O.trainee).coeurPx > 3 * (1 - 0.16 * O.trainee));
});

cas('la durée du trajet et l\'ordonnancement ne changent pas', () => {
  assert.equal(O.dureeMs, 3200);
  assert.equal(O.ecartMs, 650);
  assert.equal(O.trainee, 4);
});

// --- electrons travel up to the human -------------------
// The human: a message arriving in a thread where they take part sends electrons up
// to their node, as to a recipient session. They take part when the graph carries a
// line between their node and the thread (they wrote there, or are a mute member of
// it). Their own message does not come back to them.
const humMsg = (fil, auteur) => ({ thread_id: fil, auteur });
const parts = new Map([['clara@sentinel', new Set([88, 90])]]);

cas('567 : un message dans un fil où l\'humain participe remonte vers lui', () => {
  assert.deepEqual(R.humanDeliveries([humMsg(88, null), humMsg(88, null), humMsg(90, null)], parts),
    [{ hum: 'clara@sentinel', thread_id: 88, n: 2 }, { hum: 'clara@sentinel', thread_id: 90, n: 1 }]);
});

cas('567 : un fil où il ne participe pas : rien', () => {
  assert.deepEqual(R.humanDeliveries([humMsg(91, null)], parts), []);
});

cas('567 : son propre message ne lui revient pas ; celui d\'un autre humain, si', () => {
  assert.deepEqual(R.humanDeliveries([humMsg(88, 'clara@sentinel')], parts), []);
  const deux = new Map([['clara@sentinel', new Set([88])], ['alice@x', new Set([88])]]);
  assert.deepEqual(R.humanDeliveries([humMsg(88, 'alice@x')], deux),
    [{ hum: 'clara@sentinel', thread_id: 88, n: 1 }]);
});

cas('567 : les participations se lisent sur les traits humain–fil du graphe', () => {
  const p = R.humanParticipations([
    { __hum: 'clara@sentinel', __tid: 88 }, { __hum: 'clara@sentinel', __tid: 90 },
    { __tid: 88 },   // line of a session: ignored
  ]);
  assert.deepEqual([...p.get('clara@sentinel')].sort(), [88, 90]);
  assert.equal(p.size, 1);
});

console.log(`${n - echecs}/${n} cas passés`);
if (echecs) process.exit(1);
