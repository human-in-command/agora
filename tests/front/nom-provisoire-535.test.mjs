// Pure unit tests: the displayed name of a session — its role if set, otherwise
// "repository · code" (e.g. "nomad-control · janeh") instead of the code alone; the
// code alone without a known repository. A single pure function (sessions-pure.js),
// reused by `nomSession` (core.js) and the cards of "Pour toi" (for-you-pure.js).
//
// COMMAND (from the repository root):
//   node tests/front/nom-provisoire-535.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let S; let P;
try {
  S = await import(fileURLToPath(new URL(dossier + 'sessions-pure.js', import.meta.url)));
  P = await import(fileURLToPath(new URL(dossier + 'for-you-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('rôle posé : le rôle seul', () => {
  assert.equal(S.displayName('Nomade', 'janeh', 'nomad-control'), 'Nomade');
});

cas('sans rôle : « dépôt · code »', () => {
  assert.equal(S.displayName(null, 'janeh', 'nomad-control'), 'nomad-control · janeh');
  assert.equal(S.displayName('', 'janeh', 'nomad-control'), 'nomad-control · janeh');
});

cas('sans rôle ni dépôt (absent, vide ou « aucun ») : le code seul', () => {
  assert.equal(S.displayName(null, 'janeh', null), 'janeh');
  assert.equal(S.displayName(null, 'janeh', ''), 'janeh');
  assert.equal(S.displayName(null, 'janeh', 'aucun'), 'janeh');
});

cas('ni rôle ni code : null (l’appelant a son repli)', () => {
  assert.equal(S.displayName(null, null, 'nomad-control'), null);
});

cas('Sessions : le résumé « contexte le plus haut » nomme la session sans rôle par dépôt · code', () => {
  const r = S.openSummary([{ id: 1, role: null, code: 'janeh', repo: 'nomad-control', state: 'listening',
    ended_at: null, metrics: { percent: 60 } }]);
  assert.equal(r.plusHaut.nom, 'nomad-control · janeh');
});

cas('Pour toi : la carte d’une question nomme la session sans rôle par dépôt · code', () => {
  const a = P.questionAuthor({ author_handle: 'nomad-control-claude@p52', author_session_code: 'janeh',
    author_session_role: null, author_repo: 'nomad-control' });
  assert.equal(a.nom, 'nomad-control · janeh');
  const b = P.questionAuthor({ author_handle: 'x@y', author_session_code: 'janeh',
    author_session_role: 'Nomade', author_repo: 'nomad-control' });
  assert.equal(b.nom, 'Nomade');
});

cas('Pour toi : une demande d’entrée aussi (son dépôt est `repository`)', () => {
  const a = P.requestAuthor({ session_code: 'janeh', session_role: null, repository: 'nomad-control', who: 'x' });
  assert.equal(a.nom, 'nomad-control · janeh');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
