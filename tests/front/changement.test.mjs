// Pure unit tests: after a successful action, the page updates without reloading.
// `api()` (core.js) emits "agora:change" with the scope of the action, read in a
// pure table (change-pure.js — no import, neither DOM nor network); each view
// decides, through the same table, whether it re-reads itself.
//
// COMMAND (from the repository root):
//   node tests/front/changement.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/change-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const p = (m, chemin_, corps) => P.actionScope(m, chemin_, corps);
// The views re-read for a scope, sorted (order does not matter).
const vues = (portee, ctx) => [...P.affectedViews(portee, ctx)].sort();
const FILS = { vue: 'threads', filOuvert: 7 };

cas('une lecture ne change rien', () => {
  assert.equal(p('GET', '/api/threads/7'), null);
  assert.equal(p('get', '/api/v3/ui/for-you'), null);
});

cas('parcourir un poste (POST de lecture) ne change rien', () => {
  assert.equal(p('POST', '/api/ui/postes/parcourir', { machine: 'm' }), null);
});

cas('marquer, démarquer : colonne Fils et Pour toi, pas la page du fil', () => {
  for (const m of ['PUT', 'DELETE', 'POST']) {
    const x = p(m, '/api/v3/ui/threads/12/pin', { kind: 'attente', note: 'VPN' });
    assert.ok(x, m);
    assert.equal(x.fils, true);
    assert.equal(x.pourtoi, true);
    assert.equal(x.fil, null);
  }
});

cas('quitter, se joindre : liste, Pour toi et ce fil', () => {
  for (const g of ['leave', 'join']) {
    const x = p('POST', `/api/v3/ui/threads/12/${g}`, {});
    assert.deepEqual([x.fils, x.pourtoi, x.fil], [true, true, 12], g);
  }
});

cas('fermer, rouvrir, renommer, poser ou confirmer le but : liste, Pour toi et ce fil', () => {
  for (const g of ['close', 'reopen', 'rename', 'goal', 'goal/confirm']) {
    const x = p('POST', `/api/v3/admin/threads/30/${g}`, {});
    assert.deepEqual([x.fils, x.pourtoi, x.fil], [true, true, 30], g);
  }
});

cas('inviter, ajouter, retirer, lancer : ce fil, la liste, Pour toi (demandes d’entrée)', () => {
  for (const s of ['/api/v3/ui/threads/5/participants', '/api/v3/ui/threads/5/participants/removal',
    '/api/v3/ui/threads/5/launch']) {
    const x = p('POST', s, { participant: 'a@b#c' });
    assert.equal(x.fil, 5, s);
    assert.equal(x.fils, true, s);
    assert.equal(x.pourtoi, true, s);
  }
  assert.equal(p('POST', '/api/v3/ui/threads/5/launch', {}).sessions, true);
});

cas('ouvrir à l’équipe : ce fil et la liste', () => {
  const x = p('POST', '/api/v3/ui/threads/9/open-to-team', { confirm: true });
  assert.deepEqual([x.fil, x.fils], [9, true]);
});

cas('créer un fil : liste, Pour toi, Réseau', () => {
  const x = p('POST', '/api/v3/ui/threads', { subject: 'x' });
  assert.deepEqual([x.fils, x.pourtoi, x.reseau], [true, true, true]);
});

cas('ignorer une demande d’entrée, clore une demande de compactage : Pour toi seul', () => {
  for (const c of ['/api/v3/ui/join-requests/4/dismiss', '/api/v3/ui/join-requests/4/reject',
    '/api/v3/ui/actions/8/close']) {
    const x = p('POST', c, {});
    assert.equal(x.pourtoi, true, c);
    assert.equal(x.fils, false, c);
    assert.equal(x.fil, null, c);
  }
});

cas('répondre, clore une question : Pour toi et le fil ouvert, quel qu’il soit', () => {
  for (const c of ['/api/v3/ui/answer', '/api/v3/ui/question/77/close']) {
    const x = p('POST', c, { request_id: 77 });
    assert.equal(x.pourtoi, true, c);
    assert.equal(x.fil, '*', c);
  }
});

cas('écrire un message : son fil (corps), la liste (activité), Pour toi', () => {
  const x = p('POST', '/api/v3/ui/message', { thread_id: 41, content: 'x' });
  assert.deepEqual([x.fil, x.fils, x.pourtoi], [41, true, true]);
  assert.equal(p('POST', '/api/v3/ui/message', {}).fil, '*');
});

cas('joindre une pièce : son fil (route), la liste, Pour toi', () => {
  const x = p('POST', '/api/v3/ui/threads/41/attachments?nom=capture.png');
  assert.deepEqual(x, { fils: true, pourtoi: true, sessions: false, reseau: false, fil: 41 });
  assert.deepEqual(vues(x, { vue: 'threads', filOuvert: 41 }), ['fil', 'liste', 'pourtoi']);
  assert.equal(p('GET', '/api/v3/threads/41/attachments/3'), null);
});

cas('supprimer un document ou une pièce : son fil, la liste, Pour toi', () => {
  for (const c of ['v3/ui/threads/41/documents/12', 'v3/ui/threads/41/attachments/3']) {
    const x = p('DELETE', `/api/${c}`);
    assert.deepEqual(x, { fils: true, pourtoi: true, sessions: false, reseau: false, fil: 41 }, c);
    assert.deepEqual(vues(x, { vue: 'threads', filOuvert: 41 }), ['fil', 'liste', 'pourtoi'], c);
  }
});

cas('supprimer un message : son fil', () => {
  const x = p('DELETE', '/api/v3/threads/3/messages/99?reason=doublon');
  assert.equal(x.fil, 3);
});

cas('prendre, rendre une annonce : le fil ouvert', () => {
  assert.equal(p('POST', '/api/v3/ui/requests/12/take').fil, '*');
  assert.equal(p('POST', '/api/v3/ui/requests/12/release').fil, '*');
});

cas('terminer, renommer, relayer une session : Sessions, Réseau, fil ouvert, Pour toi', () => {
  for (const c of ['/api/v3/ui/sessions/3/terminate', '/api/v3/ui/sessions/terminate',
    '/api/v3/ui/sessions/3/role', '/api/v3/ui/sessions/3/handoffs', '/api/v3/ui/sessions/handoffs']) {
    const x = p('POST', c, {});
    assert.equal(x.sessions, true, c);
    assert.equal(x.fil, '*', c);
    assert.equal(x.pourtoi, true, c);
  }
});

cas('couleur d’un dépôt : Réseau seul', () => {
  const x = p('PUT', '/api/v3/ui/network/color', { repo: 'r', slot: 1 });
  assert.deepEqual([x.reseau, x.fils, x.pourtoi, x.fil], [true, false, false, null]);
});

cas('écrans qui se relisent eux-mêmes (Personnes, enrôlements…) : aucune portée commune', () => {
  assert.equal(p('POST', '/api/ui/organizations', { name: 'x' }), null);
  assert.equal(p('PATCH', '/api/admin/presets/3', {}), null);
});

cas('approuver ou refuser un enrôlement : Pour toi seul (l’alerte tombe)', () => {
  for (const g of ['approve', 'deny']) {
    const x = p('POST', `/api/v3/admin/enrollments/AB-12/${g}`, {});
    assert.deepEqual([x.pourtoi, x.fils, x.sessions, x.reseau, x.fil], [true, false, false, false, null], g);
  }
  assert.equal(p('GET', '/api/v3/admin/enrollments', null), null);
});

cas('fusion : les booléens s’additionnent, deux fils différents deviennent « * »', () => {
  const a = p('POST', '/api/v3/ui/join-requests/4/dismiss', {});
  const b = p('POST', '/api/v3/ui/threads/5/leave', {});
  const f = P.mergeScopes(a, b);
  assert.deepEqual([f.fils, f.pourtoi, f.fil], [true, true, 5]);
  assert.equal(P.mergeScopes(f, p('POST', '/api/v3/ui/threads/6/join', {})).fil, '*');
  assert.equal(P.mergeScopes(null, b).fil, 5);
  assert.equal(P.mergeScopes(b, null).fil, 5);
});

cas('vues : marquer depuis Fils relit la liste et Pour toi (badge), pas le fil', () => {
  assert.deepEqual(vues(p('PUT', '/api/v3/ui/threads/12/pin', {}), FILS), ['liste', 'pourtoi']);
});

cas('vues : quitter le fil ouvert relit la liste, le fil et Pour toi', () => {
  assert.deepEqual(vues(p('POST', '/api/v3/ui/threads/7/leave', {}), FILS), ['fil', 'liste', 'pourtoi']);
});

cas('vues : un geste sur un autre fil ne relit pas le fil ouvert', () => {
  assert.deepEqual(vues(p('POST', '/api/v3/ui/threads/8/leave', {}), FILS), ['liste', 'pourtoi']);
});

cas('vues : « * » relit le fil ouvert, et rien sans fil ouvert', () => {
  const r = p('POST', '/api/v3/ui/answer', {});
  assert.deepEqual(vues(r, FILS), ['fil', 'pourtoi']);
  assert.deepEqual(vues(r, { vue: 'threads', filOuvert: null }), ['pourtoi']);
});

cas('vues : depuis Pour toi, seul Pour toi se relit (les autres vues se relisent en y allant)', () => {
  assert.deepEqual(vues(p('POST', '/api/v3/ui/threads/7/leave', {}), { vue: 'pourtoi', filOuvert: null }), ['pourtoi']);
  assert.deepEqual(vues(p('POST', '/api/v3/ui/join-requests/4/dismiss', {}), { vue: 'pourtoi' }), ['pourtoi']);
});

cas('vues : Sessions et Réseau ne se relisent que si elles sont affichées', () => {
  const t = p('POST', '/api/v3/ui/sessions/3/terminate', {});
  assert.deepEqual(vues(t, { vue: 'sessions' }), ['pourtoi', 'sessions']);
  assert.deepEqual(vues(t, { vue: 'reseau' }), ['pourtoi', 'reseau']);
  assert.deepEqual(vues(t, FILS), ['fil', 'pourtoi']);
  assert.deepEqual(vues(p('PUT', '/api/v3/ui/network/color', {}), { vue: 'reseau' }), ['reseau']);
  assert.deepEqual(vues(p('PUT', '/api/v3/ui/network/color', {}), FILS), []);
});

cas('vues : une remarque sur un document relit ses remarques', () => {
  const m = p('POST', '/api/v3/ui/message', { thread_id: 41, viewed_doc: 2 });
  assert.deepEqual(vues(m, { vue: 'document', docFil: 41 }), ['document', 'pourtoi']);
  assert.deepEqual(vues(m, { vue: 'document', docFil: 40 }), ['pourtoi']);
});

cas('archiver ou restaurer un document : le fil se relit, pas la liste', () => {
  for (const route of [
    '/api/v3/ui/threads/88/documents/41/archive',
    '/api/v3/ui/threads/88/documents/41/restore',
    '/api/v3/ui/threads/140/decks/6/archive',
    '/api/v3/ui/threads/140/decks/6/restore',
  ]) {
    const x = p('POST', route, undefined);
    assert.equal(x.fil, Number(route.split('/')[5]), route);
    assert.equal(x.fils, false, route);
    assert.equal(x.pourtoi, false, route);
  }
  assert.equal(p('GET', '/api/v3/ui/threads/88/documents/41/archive'), null);
});

cas('vues : pas de portée, pas de vue', () => {
  assert.deepEqual(vues(null, FILS), []);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
