// Pure unit tests: the arrangement of threads into sections — Pinned, My threads,
// Waiting, Background, Between agents, Quiet, Closed (thread-sections-pure.js — no
// import, neither DOM nor network). The thread column and "Pour toi" classify with
// the same function.
//
// COMMAND (from the repository root):
//   node tests/front/fils-sections.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/thread-sections-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const MAINTENANT = Date.parse('2026-10-08T16:00:00Z');
const ilYa = (h) => new Date(MAINTENANT - h * 3600e3).toISOString();
const fil = (id, extra) => ({ id, state: 'open', pinned: false, me_participant: true,
  last_activity_at: ilYa(0.1), ...extra });
const opts = (extra) => ({ maintenantMs: MAINTENANT, participe: (t) => !!t.me_participant, ...extra });
const resume = (sections) => sections.map((s) => [s.cle, s.items.map((t) => t.id)]);

cas('ouverts : Mes fils, puis Entre agents ; l’ordre reçu est gardé', () => {
  const r = P.classifyThreads([fil(1), fil(2, { me_participant: false }), fil(3)], opts());
  assert.deepEqual(resume(r), [['miens', [1, 3]], ['agents', [2]]]);
});

cas('Épinglés en tête, quelle que soit la fraîcheur, la participation ou l’état', () => {
  const r = P.classifyThreads([
    fil(1),
    fil(2, { pinned: true, me_participant: false }),
    fil(3, { pinned: true, last_activity_at: ilYa(72) }),
    fil(4, { pinned: true, state: 'closed' }),
  ], opts());
  assert.deepEqual(resume(r), [['epingles', [2, 3, 4]], ['miens', [1]]]);
});

cas('Calmes : ouverts participés sans activité depuis plus de 24 h ; un fil entre agents reste Entre agents', () => {
  const r = P.classifyThreads([
    fil(1, { last_activity_at: ilYa(23.9) }),
    fil(2, { last_activity_at: ilYa(26) }),
    fil(3, { last_activity_at: ilYa(30), me_participant: false }),
  ], opts());
  assert.deepEqual(resume(r), [['miens', [1]], ['calmes', [2]], ['agents', [3]]]);
});

cas('Calmes : la borne est stricte (24 h pile reste actif)', () => {
  assert.equal(P.isQuiet(fil(1, { last_activity_at: ilYa(24) }), MAINTENANT), false);
  assert.equal(P.isQuiet(fil(1, { last_activity_at: ilYa(24.01) }), MAINTENANT), true);
});

cas('Calmes : une date absente ou illisible ne rend pas un fil calme', () => {
  assert.equal(P.isQuiet(fil(1, { last_activity_at: null }), MAINTENANT), false);
  assert.equal(P.isQuiet(fil(1, { last_activity_at: 'n/a' }), MAINTENANT), false);
});

cas('Calmes : un fil clos n’est pas « calme », il va sous Clos', () => {
  const r = P.classifyThreads([fil(1, { state: 'closed', last_activity_at: ilYa(90) }),
    fil(2, { state: 'archive' })], opts());
  assert.deepEqual(resume(r), [['clos', [1, 2]]]);
});

cas('sections vides absentes ; ordre fixe épinglés, miens, calmes, clos, agents (en bas)', () => {
  const r = P.classifyThreads([
    fil(5, { state: 'closed' }), fil(4, { last_activity_at: ilYa(48) }),
    fil(3, { me_participant: false }), fil(2), fil(1, { pinned: true }),
  ], opts());
  assert.deepEqual(r.map((s) => s.cle), ['epingles', 'miens', 'calmes', 'clos', 'agents']);
  assert.deepEqual(P.classifyThreads([], opts()), []);
});

cas('repliée par défaut : Entre agents et Calmes seulement', () => {
  const r = P.classifyThreads([fil(1, { pinned: true }), fil(2), fil(3, { me_participant: false }),
    fil(4, { last_activity_at: ilYa(48) }), fil(5, { state: 'closed' })], opts());
  assert.deepEqual(r.map((s) => [s.cle, s.replieParDefaut]),
    [['epingles', false], ['miens', false], ['calmes', true], ['clos', false], ['agents', true]]);
  assert.deepEqual(r.map((s) => s.titre), ['Épinglés', 'Mes fils', 'Sans activité depuis 24 h', 'Clos', 'Entre agents']);
});

cas('nonLus : le compte des fils qui ont du non lu, par section', () => {
  const nonLu = (t) => t.id % 2 === 1;
  const r = P.classifyThreads([fil(1, { me_participant: false }), fil(2, { me_participant: false }),
    fil(3, { me_participant: false }), fil(4)], opts({ nonLu }));
  assert.deepEqual(r.map((s) => [s.cle, s.nonLus]), [['miens', 0], ['agents', 2]]);
});

cas('sans prédicat nonLu, aucun non lu', () => {
  const r = P.classifyThreads([fil(1)], { maintenantMs: MAINTENANT, participe: () => true });
  assert.equal(r[0].nonLus, 0);
});

cas('participe : le prédicat reçu décide (Pour toi : un fil sans `me_participant` est à soi)', () => {
  const r = P.classifyThreads([fil(1, { me_participant: false })],
    { maintenantMs: MAINTENANT, participe: () => true });
  assert.deepEqual(resume(r), [['miens', [1]]]);
});

cas('classerFils ne modifie ni la liste ni les objets reçus', () => {
  const items = [fil(2), fil(1, { pinned: true })];
  const copie = JSON.parse(JSON.stringify(items));
  P.classifyThreads(items, opts());
  assert.deepEqual(items, copie);
});

cas('estNonLu : seulement si le dernier message dépasse le dernier vu', () => {
  assert.equal(P.isUnread(10, 9), true);
  assert.equal(P.isUnread(10, 10), false);
  assert.equal(P.isUnread(10, 12), false);
  assert.equal(P.isUnread(null, 0), false);
  assert.equal(P.isUnread(0, 0), false);
  assert.equal(P.isUnread(5, undefined), true);
});

cas('estReplie : la préférence enregistrée prime, sinon le défaut de la section', () => {
  const s = { cle: 'agents', replieParDefaut: true };
  assert.equal(P.isFolded(s, {}), true);
  assert.equal(P.isFolded(s, { agents: false }), false);
  assert.equal(P.isFolded({ cle: 'miens', replieParDefaut: false }, { miens: true }), true);
  assert.equal(P.isFolded(s, null), true);
  assert.equal(P.isFolded(s, { agents: 'oui' }), true); // non-boolean value: ignored
});

// -- the marks (Pinned, Waiting, Background) --------------------------------------

const marque = (kind, extra) => ({ mark: { kind, note: null, depuis: ilYa(1), ...extra } });

cas('marques : En attente et De fond ont leur section, après Mes fils', () => {
  const r = P.classifyThreads([
    fil(1), fil(2, marque('attente')), fil(3, marque('fond')), fil(4, marque('epingle')),
    fil(5, { me_participant: false }), fil(6, { last_activity_at: ilYa(48) }), fil(7, { state: 'closed' }),
  ], opts());
  assert.deepEqual(resume(r), [['epingles', [4]], ['miens', [1]], ['attente', [2]], ['fond', [3]],
    ['calmes', [6]], ['clos', [7]], ['agents', [5]]]);
  assert.deepEqual(r.map((s) => s.titre),
    ['Épinglés', 'Mes fils', 'En attente', 'De fond', 'Sans activité depuis 24 h', 'Clos', 'Entre agents']);
});

cas('marques : En attente et De fond repliées par défaut', () => {
  const r = P.classifyThreads([fil(1, marque('attente')), fil(2, marque('fond'))], opts());
  assert.deepEqual(r.map((s) => [s.cle, s.replieParDefaut]), [['attente', true], ['fond', true]]);
});

cas('marques : un fil marqué ne tombe jamais dans Calmes ni Entre agents', () => {
  const vieux = { last_activity_at: ilYa(500) };
  const autrui = { me_participant: false };
  const r = P.classifyThreads([
    fil(1, { ...marque('attente'), ...vieux }), fil(2, { ...marque('fond'), ...autrui }),
    fil(3, { ...marque('epingle'), ...vieux, ...autrui }), fil(4, { ...marque('fond'), ...vieux, ...autrui }),
  ], opts());
  assert.deepEqual(resume(r), [['epingles', [3]], ['attente', [1]], ['fond', [2, 4]]]);
});

cas('marques : un message entrant ne sort pas le fil de sa section (le point le dit)', () => {
  const r = P.classifyThreads([fil(1, { ...marque('attente'), last_activity_at: ilYa(0) }), fil(2)],
    opts({ nonLu: (t) => t.id === 1 }));
  assert.deepEqual(r.map((s) => [s.cle, s.items.map((t) => t.id), s.nonLus]),
    [['miens', [2], 0], ['attente', [1], 1]]);
});

cas('marques : la marque prime sur l’ancien booléen ; sans marque, `epingle` vaut Épinglé', () => {
  assert.equal(P.brandOf(fil(1, { pinned: true, ...marque('fond') })), 'fond');
  assert.equal(P.brandOf(fil(1, { pinned: true })), 'epingle');
  assert.equal(P.brandOf(fil(1)), null);
  assert.equal(P.brandOf(fil(1, { mark: null })), null);
  // "For You" serves the same marks in the contract words
  assert.deepEqual(['pin', 'waiting', 'background'].map((k) => P.brandOf(fil(1, marque(k)))),
    ['epingle', 'attente', 'fond']);
  assert.equal(P.brandOf(fil(1, marque('inconnue'))), null); // unknown type: no mark
});

cas('marques : le menu — Épingler, En attente…, De fond', () => {
  assert.deepEqual(P.MARKS.map((m) => [m.kind, m.geste]),
    [['epingle', 'Épingler'], ['attente', 'En attente…'], ['fond', 'De fond']]);
  assert.equal(P.NOTE_MAX, 120);
});

cas('menu : sans marque, les trois marques, rien de coché, pas d’entrée de retrait', () => {
  assert.deepEqual(P.brandItems(null).map((i) => [i.kind, i.geste, i.coche]),
    [['epingle', 'Épingler', false], ['attente', 'En attente…', false], ['fond', 'De fond', false]]);
});

cas('menu : marque posée — plus d’entrée de retrait, la posée cochée parmi les trois marques', () => {
  assert.deepEqual(P.brandItems('epingle').map((i) => [i.kind, i.geste, i.coche]),
    [['epingle', 'Épingler', true], ['attente', 'En attente…', false], ['fond', 'De fond', false]]);
  assert.deepEqual(P.brandItems('attente').map((i) => [i.kind, i.geste, i.coche]),
    [['epingle', 'Épingler', false], ['attente', 'En attente…', true], ['fond', 'De fond', false]]);
  assert.deepEqual(P.brandItems('fond').map((i) => [i.kind, i.geste, i.coche]),
    [['epingle', 'Épingler', false], ['attente', 'En attente…', false], ['fond', 'De fond', true]]);
  // The help of the ticked entry states the toggle.
  assert.equal(P.brandItems('epingle')[0].aide, 'posée — cliquer pour la retirer');
  assert.equal(P.brandItems('attente')[1].aide, 'posée — cliquer pour la retirer');
  assert.equal(P.brandItems('fond')[2].aide, 'posée — cliquer pour la retirer');
});

cas('menu : le clic bascule — l’entrée cochée fait le geste null (DELETE attendu)', () => {
  for (const k of ['epingle', 'attente', 'fond']) {
    const coche = P.brandItems(k).find((i) => i.coche);
    assert.equal(P.clickGesture(coche), null);
  }
  // Without a mark set, each entry sets its mark.
  assert.deepEqual(P.brandItems(null).map((i) => P.clickGesture(i)), ['epingle', 'attente', 'fond']);
});

cas('depuis : « depuis N j » à la journée pleine, « depuis aujourd’hui » avant', () => {
  assert.equal(P.sinceDays(ilYa(3), MAINTENANT), 'depuis aujourd’hui');
  assert.equal(P.sinceDays(ilYa(23.9), MAINTENANT), 'depuis aujourd’hui');
  assert.equal(P.sinceDays(ilYa(24), MAINTENANT), 'depuis 1 j');
  assert.equal(P.sinceDays(ilYa(3 * 24 + 5), MAINTENANT), 'depuis 3 j');
  assert.equal(P.sinceDays(null, MAINTENANT), '');
  assert.equal(P.sinceDays('n/a', MAINTENANT), '');
  assert.equal(P.sinceDays(ilYa(-2), MAINTENANT), 'depuis aujourd’hui'); // clock running ahead
  // The server returns microseconds: read, not unreadable.
  assert.equal(P.sinceDays('2026-10-05T10:00:00.123456Z', MAINTENANT), 'depuis 3 j');
});

cas('écrire vaut lecture : le vu avance jusqu’au message, jamais en arrière', () => {
  assert.equal(P.seenAfterReading(0, 12), 12);
  assert.equal(P.seenAfterReading(12, 10), 12);
  assert.equal(P.seenAfterReading(12, 12), 12);
  assert.equal(P.seenAfterReading(undefined, null), 0);
  assert.equal(P.seenAfterReading(4, 'non'), 4);
  assert.equal(P.isUnread(12, P.seenAfterReading(3, 12)), false);
  assert.equal(P.isUnread(13, P.seenAfterReading(3, 12)), true);
});

cas('« nouveau » suit le dernier message visible, pas celui de l’humain', () => {
  const moi = 'clara@agora';
  const fil = (extra) => ({ last_message_id: 20, last_visible_message_id: 18, ...extra });
  assert.equal(P.isNew(fil({ last_message_author: 'autre@sentinel', last_message_silent: false }), 17, moi), true);
  assert.equal(P.isNew(fil({ last_message_author: 'autre@sentinel', last_message_silent: false }), 18, moi), false);
  // the last visible message is the human's: not "new", even if the seen marker is
  // behind
  assert.equal(P.isNew(fil({ last_visible_message_id: 20, last_message_author: moi, last_message_silent: false }), 10, moi), false);
  // a silent line does not describe the visible message: the visible id is compared
  assert.equal(P.isNew(fil({ last_message_author: null, last_message_silent: true }), 17, moi), true);
  assert.equal(P.isNew(fil({ last_visible_message_id: null, last_message_author: null, last_message_silent: true }), 0, moi), false);
  // field absent: the former behaviour, on last_message_id
  assert.equal(P.isNew({ last_message_id: 20 }, 19, moi), true);
  assert.equal(P.isNew({ last_message_id: 20, last_message_author: moi }, 19, moi), true);
  assert.equal(P.isNew({ last_message_id: 20 }, 20, moi), false);
});

cas('un fil d’équipe où je ne suis pas — « Mes équipes · à rejoindre », déplié', () => {
  const r = P.classifyThreads([fil(1), fil(2, { me_participant: false, scope: 'team' }),
    fil(3, { me_participant: false })], opts());
  assert.deepEqual(resume(r), [['miens', [1]], ['equipe', [2]], ['agents', [3]]]);
  assert.equal(P.isFolded(r[1], {}), false);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
