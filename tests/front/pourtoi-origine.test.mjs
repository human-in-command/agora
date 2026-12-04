// Pure unit tests: "Pour toi" says who asks the question or request (name of the
// session, then address and repository in small) and renders a pending enrollment
// request (for-you-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-origine.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/for-you-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- the author of a card --------------------------------------------------

cas('un agent à soi : le rôle en clair, adresse complète et dépôt en petit', () => {
  const a = P.cardAuthor({ handle: 'forge-demo-claude@sentinel', session_code: 'zuduc',
    session_role: 'devops', repo: 'forge-demo' });
  assert.equal(a.nom, 'devops');
  assert.equal(a.adresse, 'forge-demo-claude@sentinel#zuduc');
  assert.equal(a.depot, 'forge-demo');
});

cas('sans rôle, le code nomme la session', () => {
  const a = P.cardAuthor({ handle: 'x-claude@sentinel', session_code: 'k4f2' });
  assert.equal(a.nom, 'k4f2');
  assert.equal(a.adresse, 'x-claude@sentinel#k4f2');
});

cas('un agent d’autrui : sans machine ni dépôt, rien n’est réinventé', () => {
  const a = P.cardAuthor({ handle: 'forge-demo-claude', session_code: 'zuduc',
    session_role: 'devops', repo: null });
  assert.equal(a.nom, 'devops');
  assert.equal(a.adresse, 'forge-demo-claude#zuduc');
  assert.equal(a.depot, null);
  assert.ok(!a.adresse.includes('@'));
});

cas('sans session : le nom de l’agent, l’adresse est le handle', () => {
  const a = P.cardAuthor({ handle: 'forge-demo-claude@sentinel' });
  assert.equal(a.nom, 'forge-demo-claude');
  assert.equal(a.adresse, 'forge-demo-claude@sentinel');
});

cas('sans rien : « un agent », pas d’adresse', () => {
  const a = P.cardAuthor({ handle: '' });
  assert.equal(a.nom, 'un agent');
  assert.equal(a.adresse, '');
  assert.equal(a.depot, null);
});

cas('la petite ligne : l’adresse seule (le dépôt est en en-tête)', () => {
  assert.equal(P.smallLine({ nom: 'a', adresse: 'a@m#c', depot: 'dep' }), 'a@m#c');
  assert.equal(P.smallLine({ nom: 'a', adresse: 'a#c', depot: null }), 'a#c');
  assert.equal(P.smallLine({ nom: 'a', adresse: '', depot: null }), '');
});

cas('l’en-tête : le nom, puis le dépôt s’il y en a un', () => {
  assert.deepEqual(P.cardHead('Expert Agora', { nom: 'x', adresse: 'a', depot: 'sentinel-control' }),
    { nom: 'Expert Agora', depot: 'sentinel-control' });
  assert.deepEqual(P.cardHead('Expert Agora', { nom: 'x', adresse: 'a', depot: null }),
    { nom: 'Expert Agora', depot: null });
  assert.deepEqual(P.cardHead('', { depot: 'd' }), { nom: 'un agent', depot: 'd' });
});

cas('auteurDeQuestion lit les champs serveur d’une question', () => {
  const a = P.questionAuthor({ author_handle: 'x@m', author_session_code: 'c1',
    author_session_role: 'scribe', author_repo: 'dep' });
  assert.deepEqual(a, { nom: 'scribe', adresse: 'x@m#c1', depot: 'dep' });
  assert.equal(P.questionAuthor({ author_handle: null }).nom, 'un agent');
});

cas('auteurDeDemande lit une demande d’entrée', () => {
  const a = P.requestAuthor({ agent: 'x-claude', who: 'x-claude@m', session_role: 'ops',
    session_code: 'zz', ref: 'x-claude@m#zz', repository: 'dep' });
  assert.deepEqual(a, { nom: 'ops', adresse: 'x-claude@m#zz', depot: 'dep' });
  const autrui = P.requestAuthor({ agent: 'x-claude', who: 'x-claude', session_role: null,
    session_code: 'zz', ref: 'x-claude#zz', repository: null });
  assert.deepEqual(autrui, { nom: 'zz', adresse: 'x-claude#zz', depot: null });
});

// -- an enrollment request -------------------------------------------------

// no more age nor countdown in the body — the absolute timestamp is enough, the age
// is computed client-side.
const ENROL = { user_code: 'ABC-234', machine: 'laptop-de-x', kind: 'machine',
  requested_ip: '203.0.113.9', requested_at: '2026-10-08T14:40:00Z',
  expires_at: '2026-10-08T15:10:00Z' };
const MONTRE = Date.parse('2026-10-08T15:00:00Z');

cas('la ligne d’enrôlement dit machine, type, IP, code, âge', () => {
  const t = P.enrollmentText(ENROL, MONTRE);
  assert.match(t, /laptop-de-x/);
  assert.match(t, /203\.0\.113\.9/);
  assert.match(t, /ABC-234/);
  assert.match(t, /20 min/);
});

cas('une application se dit application ; IP absente : « adresse inconnue »', () => {
  assert.match(P.enrollmentText({ ...ENROL, kind: 'application' }, MONTRE), /application/);
  assert.match(P.enrollmentText({ ...ENROL, requested_ip: null }, MONTRE), /adresse inconnue/);
});

cas('le rappel d’approbation est le même partout', () => {
  assert.match(P.ENROLLMENT_REMINDER, /n’approuve que le code affiché sur ta machine/i);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
