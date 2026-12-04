// Pure unit tests: "Pour toi" as cards — title and body of a question, option and its
// impact, order of the stack and "later", progress, and the finger gesture (a swipe
// never counts as a click).
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-cartes-611.test.mjs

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

// -- title and body ----------------------------------------------------------

cas('une première ligne courte suivie d’un corps fait le titre', () => {
  const t = P.questionTitle('Terminer les sessions ?\n\n**Le problème** : quatre mécanismes.');
  assert.equal(t.titre, 'Terminer les sessions ?');
  assert.equal(t.corps, '**Le problème** : quatre mécanismes.');
});

cas('une question d’une ligne : le titre seul, corps vide', () => {
  assert.deepEqual(P.questionTitle('  Comment j’enrôle le P52 ?  '), { titre: 'Comment j’enrôle le P52 ?', corps: '' });
});

cas('le titre se lit en texte simple (titre Markdown, gras)', () => {
  assert.equal(P.questionTitle('## **Partage** : que vois-tu ?\nla suite').titre, 'Partage : que vois-tu ?');
});

cas('une première ligne trop longue reste dans le corps', () => {
  const long = 'x'.repeat(P.TITLE_MAX + 1);
  assert.deepEqual(P.questionTitle(`${long}\nsuite`), { titre: null, corps: `${long}\nsuite` });
});

cas('une ligne de structure ne fait pas un titre', () => {
  for (const s of ['- un\n- deux', '| a | b |\n|---|---|', '```\ncode\n```', '> citation\nsuite', '1. un\n2. deux']) {
    assert.equal(P.questionTitle(s).titre, null, s);
  }
});

cas('contenu vide ou absent', () => {
  assert.deepEqual(P.questionTitle(null), { titre: null, corps: '' });
});

// -- options -------------------------------------------------------------------

cas('« choix — impact » se coupe au tiret cadratin', () => {
  assert.deepEqual(P.splitOption('Oui, tout le plan — Sessions d’abord ; filet de 30 j'),
    { titre: 'Oui, tout le plan', detail: 'Sessions d’abord ; filet de 30 j' });
});

cas('le demi-cadratin coupe aussi ; seule la première coupure compte', () => {
  assert.deepEqual(P.splitOption('Garder – b — c'), { titre: 'Garder', detail: 'b — c' });
});

cas('un choix qui n’est qu’un repère : l’impact devient le libellé', () => {
  assert.deepEqual(P.splitOption('A — figer = un état : lecture seule'),
    { titre: 'figer = un état : lecture seule', detail: null });
  assert.deepEqual(P.splitOption('2) — garder'), { titre: 'garder', detail: null });
  assert.deepEqual(P.splitOption('Oui — tout'), { titre: 'Oui', detail: 'tout' });
});

cas('sans tiret entouré d’espaces, le texte seul', () => {
  assert.deepEqual(P.splitOption('Rien ne s’affiche'), { titre: 'Rien ne s’affiche', detail: null });
  assert.deepEqual(P.splitOption('Wi-Fi—stable'), { titre: 'Wi-Fi—stable', detail: null });
  assert.deepEqual(P.splitOption('Choix — '), { titre: 'Choix —', detail: null });
});

// -- the stack ---------------------------------------------------------------

// the age is read from the timestamp (`age_min` no longer goes in the body) —
// `ageMin` minutes before a reference instant.
const DEPART = Date.parse('2026-10-20T10:00:00Z');
const q = (id, ageMin) => ({ request_id: id,
  created_at: new Date(DEPART - ageMin * 60000).toISOString() });

cas('la plus ancienne d’abord, « plus tard » en fin dans l’ordre des gestes', () => {
  const o = P.stackOrder([q(1, 5), q(2, 60), q(3, 30), q(4, 90)], [4, 2]);
  assert.deepEqual(o.aTrancher.map((x) => x.request_id), [3, 1]);
  assert.deepEqual(o.tard.map((x) => x.request_id), [4, 2]);
});

cas('à âge égal, le plus petit id d’abord ; un horodatage absent passe en tête', () => {
  const o = P.stackOrder([q(7, 10), q(5, 10), { request_id: 9 }], []);
  assert.deepEqual(o.aTrancher.map((x) => x.request_id), [9, 5, 7]);
});

cas('la carte du dessus reste tant qu’elle est à trancher', () => {
  assert.equal(P.currentItem([3, 1], 1), 1);
  assert.equal(P.currentItem([3, 1], 8), 3);
  assert.equal(P.currentItem([], 1), null);
});

cas('« suivante » boucle', () => {
  assert.equal(P.following([3, 1, 6], 1), 6);
  assert.equal(P.following([3, 1, 6], 6), 3);
  assert.equal(P.following([3], 3), 3);
});

cas('après un retrait, la carte d’après prend la place', () => {
  assert.equal(P.afterWithdrawal([3, 1, 6], 1), 6);
  assert.equal(P.afterWithdrawal([3, 1, 6], 6), 3);
  assert.equal(P.afterWithdrawal([3], 3), null);
});

cas('plus tard, ramener, oublier les questions parties', () => {
  assert.deepEqual(P.later([2, 4], 2), [4, 2]);
  assert.deepEqual(P.bringBackLate([4, 2], 4), [2]);
  assert.deepEqual(P.keepAlive([4, 2, 9], [2, 4]), [4, 2]);
});

// -- progress ------------------------------------------------------------------

cas('segments : faites, à trancher (le dessus marqué), plus tard', () => {
  assert.deepEqual(P.progressValue(2, 3, 1, 0).segments, ['fait', 'fait', 'ici', '', '', 'tard']);
  assert.deepEqual(P.progressValue(0, 0, 0, -1).segments, []);
});

cas('trop de segments : une barre continue', () => {
  assert.deepEqual(P.progressValue(4, P.MAX_SEGMENTS, 0, 0), { part: 4 / (4 + P.MAX_SEGMENTS) });
});

// -- the finger gesture ------------------------------------------------------

cas('un appui immobile est un toucher', () => {
  assert.equal(P.classifyGesture(3, -4, 5), 'clic');
});

cas('un glissé franc à gauche : plus tard ; vers le haut : suivante', () => {
  assert.equal(P.classifyGesture(-120, 20, 122), 'tard');
  assert.equal(P.classifyGesture(10, -140, 141), 'suivante');
});

cas('un glissé court ne vaut ni geste ni clic', () => {
  assert.equal(P.classifyGesture(-40, 0, 40), 'rien');
  assert.equal(P.classifyGesture(120, 0, 120), 'rien');
  assert.equal(P.classifyGesture(0, 120, 120), 'rien');
});

cas('un doigt qui a glissé puis est revenu ne vaut pas un clic', () => {
  assert.equal(P.classifyGesture(1, 1, 60), 'rien');
});

// -- texts -----------------------------------------------------------------------

cas('qui attend : un, deux, beaucoup ; le retard', () => {
  assert.equal(P.whoWaits(['Expert Agora']), 'Expert Agora attend ta réponse.');
  assert.equal(P.whoWaits(['A', 'B', 'A']), 'A et B attendent ta réponse.');
  assert.equal(P.whoWaits(['A', 'B', 'C', 'D', 'E']), 'A, B et 3 autres attendent ta réponse.');
  assert.equal(P.whoWaits(['A'], 1), 'A attend ta réponse. Une est en retard.');
  assert.equal(P.whoWaits(['A', 'B'], 2), 'A et B attendent ta réponse. 2 sont en retard.');
  assert.equal(P.whoWaits([]), '');
});

cas('initiales', () => {
  assert.equal(P.initials('Expert Agora'), 'EA');
  assert.equal(P.initials('sentinel-control · jaket'), 'SC');
  assert.equal(P.initials('mabor'), 'MA');
  assert.equal(P.initials('Écrivain'), 'ÉC');
  assert.equal(P.initials(''), '?');
});

cas('le reste, en comptes', () => {
  assert.equal(P.remainderSummary({ documents: 1, fils: 16 }), '1 document modifié · 16 fils');
  assert.equal(P.remainderSummary({ acces: 2, demandes: 1, sessions: 1, fils: 1 }),
    '2 alertes d’accès · 1 demande · 1 session à voir · 1 fil');
  assert.equal(P.remainderSummary({}), '');
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
