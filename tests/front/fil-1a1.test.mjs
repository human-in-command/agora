// Pure unit tests: the 1-1 thread between liaisons in the interface
// (one-to-one-thread-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/fil-1a1.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/one-to-one-thread-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const fil = (id, extra) => ({ id, scope: 'team', team_visibility: 'team', refers_to: null, ...extra });
const cache = (id, sous) => fil(id, { team_visibility: 'participants', refers_to: sous });

cas('estCache : seul un fil d’équipe à visibilité participants', () => {
  assert.equal(P.isHidden(cache(2, 1)), true);
  assert.equal(P.isHidden(fil(1)), false);
  assert.equal(P.isHidden({ id: 3, scope: 'personal', team_visibility: null }), false);
});

cas('rangerSousAnnonce : le 1-1 suit le fil de son annonce, marqué « sous »', () => {
  const r = P.fileUnderAnnouncement([cache(5, 1), fil(4), fil(1)]);
  assert.deepEqual(r.map((t) => [t.id, !!t.sous]), [[4, false], [1, false], [5, true]]);
});

cas('rangerSousAnnonce : plusieurs 1-1 sous la même annonce gardent leur ordre', () => {
  const r = P.fileUnderAnnouncement([cache(6, 1), cache(5, 1), fil(1)]);
  assert.deepEqual(r.map((t) => t.id), [1, 6, 5]);
});

cas('rangerSousAnnonce : annonce absente de la liste, le 1-1 reste à sa place', () => {
  const r = P.fileUnderAnnouncement([cache(5, 99), fil(4)]);
  assert.deepEqual(r.map((t) => [t.id, !!t.sous]), [[5, false], [4, false]]);
});

cas('rangerSousAnnonce : un fil ordinaire qui renvoie à un autre ne bouge pas', () => {
  const r = P.fileUnderAnnouncement([fil(5, { refers_to: 1 }), fil(1)]);
  assert.deepEqual(r.map((t) => t.id), [5, 1]);
});

cas('rangerSousAnnonce : ne modifie pas les objets reçus', () => {
  const t = cache(5, 1);
  P.fileUnderAnnouncement([t, fil(1)]);
  assert.equal(t.sous, undefined);
});

cas('ligneVisibilite : « Visible de : … » pour un fil caché, rien sinon', () => {
  assert.equal(P.visibilityLine({ ...cache(5, 1), visible_to: ['Essai', 'Clara'] }),
    'Visible de : Essai, Clara');
  assert.equal(P.visibilityLine({ ...cache(5, 1), visible_to: [] }), 'Visible de : personne');
  assert.equal(P.visibilityLine(fil(1)), null);
});

cas('libelleOuvrir : « Ouvrir à <équipe> »', () => {
  assert.equal(P.openLabel({ team: { name: 'Recette' } }), 'Ouvrir à Recette');
  assert.equal(P.openLabel({ team: null }), 'Ouvrir à l’équipe');
});

// -- the open thread, the message first ------------------------------------------------

cas('chronologique : pages de la plus récente à la plus vieille → un seul fil, du plus ancien au plus récent', () => {
  const pages = [{ items: [{ id: 5 }, { id: 6 }] }, { items: [{ id: 3 }, { id: 4 }] }, { items: [{ id: 1 }] }];
  assert.deepEqual(P.chronological(pages).map((m) => m.id), [1, 3, 4, 5, 6]);
  assert.equal(pages[0].items[0].id, 5, 'les pages reçues ne bougent pas');
  assert.deepEqual(P.chronological([{ items: [] }, null]), []);
});

cas('auBas : la fin lue à 80 px près, sinon non', () => {
  assert.equal(P.atBottom(920, 500, 1500), true);
  assert.equal(P.atBottom(900, 500, 1500), false);
  assert.equal(P.atBottom(0, 600, 400), true, 'un fil plus court que la fenêtre est au bas');
  assert.equal(P.atBottom(0, 500, 520, 10), false);
});

cas('hautApresAjout : les messages plus anciens ajoutés en haut ne déplacent pas la lecture', () => {
  assert.equal(P.topAfterAppend(0, 2000, 3500), 1500);
  assert.equal(P.topAfterAppend(40, 2000, 2000), 40);
  assert.equal(P.topAfterAppend(40, 2000, 1800), 40, 'jamais vers le haut');
});

cas('initiales : deux lettres des deux premiers mots, ou d’un mot seul', () => {
  assert.equal(P.initials('Expert UX UI Agora'), 'EU');
  assert.equal(P.initials('nexus'), 'NE');
  assert.equal(P.initials('Clara'), 'CL');
  assert.equal(P.initials('ops-control-claude'), 'OC');
  assert.equal(P.initials('Lot 613'), 'L6');
  assert.equal(P.initials('élise'), 'ÉL');
  assert.equal(P.initials(''), '?');
  assert.equal(P.initials(null), '?');
});

cas('libelleQui : singulier et pluriel', () => {
  assert.equal(P.whoLabel(1), '1 participant');
  assert.equal(P.whoLabel(3), '3 participants');
  assert.equal(P.whoLabel(0), '0 participant');
});

cas('libelleNouveaux : le repère des messages arrivés pendant qu’on lit plus haut', () => {
  assert.equal(P.newOnesLabel(1), '1 nouveau message');
  assert.equal(P.newOnesLabel(4), '4 nouveaux messages');
});

cas('guestsLabel : counts only active and to_activate, ignores expired and revoked, handles all and tout', () => {
  assert.equal(P.guestsLabel([]), null);
  assert.equal(P.guestsLabel([{ name: 'Old', state: 'expired', history: 'all' }, { name: 'Rev', state: 'revoked', history: 'tout' }]), null);
  const res = P.guestsLabel([
    { name: 'ActiveGuest', state: 'active', history: 'all' },
    { name: 'PendingGuest', state: 'to_activate', history: 'tout' },
    { name: 'ExpiredGuest', state: 'expired', history: 'since' },
    { name: 'RevokedGuest', state: 'revoked', history: 'all' },
  ]);
  assert.ok(res);
  assert.equal(res.entres, 1);
  assert.match(res.texte, /1 invité/);
  assert.match(res.texte, /1 code en attente/);
  assert.match(res.title, /ActiveGuest — entré, lit tout l'historique/);
  assert.match(res.title, /PendingGuest — code pas encore utilisé, lit tout l'historique/);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
