// Pure unit tests: shared activity in the Network view and on the availability card
// (share-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/partage.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/share-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const RECETTE = { team: { id: 9, name: 'Recette', organization: 'Essai' }, visibility: 'team' };
const UN_A_UN = { team: { id: 9, name: 'Recette', organization: 'Essai' }, visibility: 'participants' };
const EQ = { id: 9, name: 'Recette', organization: 'Essai' };
const sess = (code, extra) => ({ sess: { code, repo: 'sentinel-control', liaison: [], ...extra }, x: 0, y: 0, z: 0 });
const fil = (id, extra) => ({ fil: { id, state: 'ouvert', partage: null, ...extra }, x: 10, y: 0, z: 0 });

cas('libelleEquipe : « Organisation › Équipe »', () => {
  assert.equal(P.teamLabel(RECETTE), 'Essai › Recette');
  assert.equal(P.teamLabel(null), '');
  assert.equal(P.teamLabel({ team: { id: 3, name: 'Data', organization: null } }), 'Data');
});

cas('estLiaison : une session qui tient une mise à disposition', () => {
  assert.equal(P.isLiaison({ liaison: [EQ] }), true);
  assert.equal(P.isLiaison({ liaison: [] }), false);
  assert.equal(P.isLiaison({}), false);
  assert.equal(P.isLiaison(null), false);
});

cas('groupesEquipe : la liaison et les fils partagés ouverts, par équipe', () => {
  const nodes = [sess('liaiz', { liaison: [EQ] }), sess('trav1'), fil(1, { partage: RECETTE }),
    fil(2, { partage: UN_A_UN }), fil(3, { partage: RECETTE, state: 'ferme' }), fil(4)];
  const g = P.teamGroups(nodes);
  assert.deepEqual([...g.keys()], [9]);
  const e = g.get(9);
  assert.equal(e.libelle, 'Essai › Recette');
  assert.deepEqual(e.noeuds.map((x) => (x.sess ? x.sess.code : x.fil.id)), ['liaiz', 1, 2]);
  assert.equal(e.cx, (0 + 10 + 10) / 3);
});

cas('groupesEquipe : sans mise à disposition, aucun anneau (rien ne change chez Clara)', () => {
  assert.equal(P.teamGroups([sess('a'), sess('b'), fil(1), fil(2)]).size, 0);
  assert.equal(P.teamGroups([]).size, 0);
});

cas('groupesEquipe : les nœuds pas encore placés ne comptent pas', () => {
  const pas = { sess: { code: 'x', liaison: [EQ] } };
  assert.equal(P.teamGroups([pas]).size, 0);
});

cas('horsDepot : une liaison n’entre pas dans l’enveloppe de son dépôt', () => {
  assert.equal(P.outsideRepo(sess('liaiz', { liaison: [EQ] })), true);
  assert.equal(P.outsideRepo(sess('trav1')), false);
});

cas('liensDuFil : les traits de mes sessions vers un fil (boule d’un message externe)', () => {
  const cles = ['t5|s:liaison@sentinel#liaiz', 't5|h:clara@sentinel', 't55|s:x@y#abcde', 't6|s:liaison@sentinel#liaiz'];
  assert.deepEqual(P.threadLinks(cles, 5), ['t5|s:liaison@sentinel#liaiz']);
  assert.deepEqual(P.threadLinks(cles, 7), []);
});

cas('qui : nom et propriétaire, jamais la machine', () => {
  assert.equal(P.who({ name: 'essai-claude', owner: 'Essai' }), 'essai-claude (Essai)');
  assert.equal(P.who({ name: 'Essai', owner: 'Essai' }), 'Essai');
  assert.equal(P.who(null), '—');
});

cas('etatActivite : les quatre états d’une annonce', () => {
  assert.equal(P.activityState('open'), 'à prendre');
  assert.equal(P.activityState('taken'), 'prise');
  assert.equal(P.activityState('released'), 'rendue');
  assert.equal(P.activityState('revoked'), 'rendue au retrait');
  assert.equal(P.activityState('autre'), 'autre');
});

cas('phraseActivite : qui a lancé, qui a pris', () => {
  const lancee = { role: 'announcer', state: 'taken', author: { name: 'liaison', owner: 'Clara' },
    taker: { name: 'essai-claude', owner: 'Essai' } };
  assert.equal(P.activitySentence(lancee), 'Lancée par ton agent · prise par essai-claude (Essai)');
  assert.equal(P.activitySentence({ ...lancee, state: 'open', taker: null }), 'Lancée par ton agent · personne ne l’a prise');
  const prise = { role: 'taker', state: 'released', author: { name: 'essai-claude', owner: 'Essai' },
    taker: { name: 'liaison', owner: 'Clara' } };
  assert.equal(P.activitySentence(prise), 'Annonce de essai-claude (Essai) · prise par ton agent');
});

cas('titreActivite : « Activité Essai › Recette »', () => {
  assert.equal(P.activityTitle({ team: EQ }), 'Activité Essai › Recette');
  assert.equal(P.activityTitle({ team: { id: 1, name: 'Data' } }), 'Activité Data');
});

if (echecs) { console.error(`ROUGE — ${echecs}/${n} cas en échec`); process.exit(1); }
console.log(`VERT — ${n} cas`);
