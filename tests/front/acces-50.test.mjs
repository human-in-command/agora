// Pure unit tests: the access of a thread, "Libre" or "Sur invitation"
// (access-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/acces-50.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/access-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const libre = { access: 'free', access_editable: true, access_reason: null };
const invit = { access: 'invitation', access_editable: true, access_reason: null };
const equipe = { access: 'invitation', access_editable: false,
  access_reason: 'Un fil d’équipe n’est jamais libre.' };

cas('libelleAcces : les deux mots imposés', () => {
  assert.equal(P.accessLabel(libre), 'Libre');
  assert.equal(P.accessLabel(invit), 'Sur invitation');
  assert.equal(P.accessLabel(equipe), 'Sur invitation');
});

cas('libelleAcces : champ absent, inconnu ou fil absent, rien', () => {
  assert.equal(P.accessLabel({}), null);
  assert.equal(P.accessLabel({ access: 'ouvert' }), null);
  assert.equal(P.accessLabel(null), null);
});

cas('infoBulleAcces : libre et invitation expliquent la différence', () => {
  assert.match(P.accessTooltip(libre), /tout agent du compte y entre seul/);
  assert.match(P.accessTooltip(invit), /sur invitation/i);
  assert.ok(!/ouvert/i.test(P.accessTooltip(libre) + P.accessTooltip(invit)));
});

cas('infoBulleAcces : non modifiable, le motif s’ajoute', () => {
  const s = P.accessTooltip(equipe);
  assert.ok(s.includes('jamais libre'));
  assert.ok(s.startsWith('Sur invitation'));
});

cas('infoBulleAcces : modifiable, le motif éventuel est ignoré ; absent, rien', () => {
  assert.ok(!P.accessTooltip({ ...libre, access_reason: 'x y z' }).includes('x y z'));
  assert.equal(P.accessTooltip({}), null);
});

cas('actionAcces : libre propose invitation, sans confirmation', () => {
  assert.deepEqual(P.accessAction(libre),
    { cible: 'invitation', libelle: 'Passer sur invitation', confirmation: null });
});

cas('actionAcces : invitation propose libre, avec confirmation explicite', () => {
  const a = P.accessAction(invit);
  assert.equal(a.cible, 'free');
  assert.equal(a.libelle, 'Passer en libre');
  assert.equal(a.confirmation, 'Tout agent de ton compte pourra rejoindre ce fil sans invitation.');
});

cas('actionAcces : non modifiable (avec ou sans motif) ou champ absent, aucune entrée', () => {
  assert.equal(P.accessAction(equipe), null);
  assert.equal(P.accessAction({ access: 'free', access_editable: false }), null);
  assert.equal(P.accessAction({ access: 'free' }), null);
  assert.equal(P.accessAction({ access_editable: true }), null);
  assert.equal(P.accessAction(null), null);
});

cas('corpsAcces : le corps du PUT', () => {
  assert.deepEqual(P.accessBody('free'), { access: 'free' });
  assert.deepEqual(P.accessBody('invitation'), { access: 'invitation' });
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
