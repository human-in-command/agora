// Pure unit tests: "Pour toi" as cards, the user's feedback — the whole question on
// desktop, an unfold that stays on the phone, a re-read that only redraws the part
// that changed, and the login alert without "(undefined)".
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-628.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let P, C;
try {
  P = await import(js('for-you-pure.js'));
  C = await import(js('logins-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- the body of a question ------------------------------------------------------

cas('au bureau, la question est entière, même longue ou dépliée', () => {
  assert.equal(P.bodyMode(false, false, true), 'entier');
  assert.equal(P.bodyMode(false, true, true), 'entier');
});

cas('au téléphone, un corps qui déborde se replie ; sinon entier', () => {
  assert.equal(P.bodyMode(true, false, true), 'replie');
  assert.equal(P.bodyMode(true, false, false), 'entier');
});

cas('au téléphone, un dépli ouvert le reste, qu’il déborde ou non', () => {
  assert.equal(P.bodyMode(true, true, true), 'deplie');
  assert.equal(P.bodyMode(true, true, false), 'deplie');
});

// -- the parts of the view --------------------------------------------------------

const q = (id, age) => ({ request_id: id, content: `Question ${id}`, options: ['oui', 'non'], age_min: age });
const fil = (id, quand, extrait) => ({ thread_id: id, subject: `fil ${id}`, last_activity_at: quand,
  excerpts: [{ excerpt: extrait, age_min: 3 }] });
const base = () => ({ questions: [q(1, 10), q(2, 4)], threads: [fil(7, '2026-10-10T10:00:00Z', 'bonjour')],
  documents: [], compactions: [], context_sessions: [] });

cas('un fil qui bouge ne change que la part des fils', () => {
  const a = P.forYouParts(base(), new Set());
  const d = base();
  d.threads = [fil(7, '2026-10-10T10:05:00Z', 'nouveau message')];
  const b = P.forYouParts(d, new Set());
  assert.equal(b.haut, a.haut);
  assert.notEqual(b.fils, a.fils);
});

cas('les âges qui passent ne changent rien', () => {
  const a = P.forYouParts(base(), new Set());
  const d = base();
  d.questions = [q(1, 11), q(2, 5)];
  d.threads[0].excerpts[0].age_min = 9;
  assert.deepEqual(P.forYouParts(d, new Set()), a);
});

cas('un bloc d\'assemblage tranché change la part du haut', () => {
  const avec = (n) => ({ ...base(), decks: [{ id: 5, thread_id: 7, to_review: n, activity_at: '2026-10-20T08:00:00Z' }] });
  const a = P.forYouParts(avec(3), new Set());
  assert.notEqual(P.forYouParts(avec(2), new Set()).haut, a.haut);
  assert.equal(P.forYouParts(avec(3), new Set()).haut, a.haut);
});

cas('une question nouvelle change la part du haut, pas celle des fils', () => {
  const a = P.forYouParts(base(), new Set());
  const d = base();
  d.questions.push(q(3, 0));
  const b = P.forYouParts(d, new Set());
  assert.notEqual(b.haut, a.haut);
  assert.equal(b.fils, a.fils);
});

cas('une question répondue ici ne compte plus', () => {
  const d = base();
  const seule = { ...d, questions: [q(2, 4)] };
  assert.equal(P.forYouParts(d, new Set([1])).haut, P.forYouParts(seule, new Set()).haut);
});

cas('une jauge sous le seuil ne change rien ; au-delà, le haut change', () => {
  const a = P.forYouParts(base(), new Set());
  const sous = { ...base(), context_sessions: [{ session_id: 5, metrics: { percent: 40 } }] };
  assert.equal(P.forYouParts(sous, new Set()).haut, a.haut);
  const sur = { ...base(), context_sessions: [{ session_id: 5, metrics: { percent: 95 } }] };
  assert.notEqual(P.forYouParts(sur, new Set()).haut, a.haut);
});

cas('des données absentes rendent deux parts vides, sans erreur', () => {
  const v = P.forYouParts(null, null);
  assert.equal(typeof v.haut, 'string');
  assert.equal(v.fils, '[]');
});

// -- the rest, on the phone ------------------------------------------------------

cas('« Le reste » sans les fils est vide : « Tes fils » est juste dessous', () => {
  assert.equal(P.remainderSummary({ acces: 0, demandes: 0, sessions: 0, documents: 0 }), '');
  assert.equal(P.remainderSummary({ acces: 1, demandes: 0, sessions: 0, documents: 2 }),
    '1 alerte d’accès · 2 documents modifiés');
});

// -- the login alert -------------------------------------------------------------------

cas('alerte : origine absente, ni « (undefined) » ni parenthèses vides', () => {
  const t = C.alertText({ ip: '82.64.10.1', browser: 'curl/8.5.0' });
  assert.equal(t, 'Connexion depuis une adresse jamais vue : 82.64.10.1, curl/8.5.0.');
});

cas('alerte : origine nulle, navigateur absent', () => {
  assert.equal(C.alertText({ ip: '10.0.0.4', origin: null, browser: null }),
    'Connexion depuis une adresse jamais vue : 10.0.0.4.');
});

cas('alerte : adresse absente, origine connue', () => {
  assert.equal(C.alertText({ origin: 'lan' }),
    'Connexion depuis une adresse jamais vue : adresse inconnue (réseau local).');
});

cas('alerte : rien du tout, jamais « undefined » ni « null »', () => {
  for (const l of [{}, null, undefined, { ip: null, origin: undefined, browser: '' }]) {
    assert.doesNotMatch(C.alertText(l), /undefined|null/);
  }
});

cas('alerte complète : inchangée', () => {
  assert.equal(C.alertText({ ip: '82.64.10.1', origin: 'public', browser: 'curl/8.5.0' }),
    'Connexion depuis une adresse jamais vue : 82.64.10.1 (Internet), curl/8.5.0.');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
