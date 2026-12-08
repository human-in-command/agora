// Pure unit tests: screens as real paths — reading the path, converting an old
// `#fils/118` link, intercepted internal links (never the API, `/v2` nor the
// static files), Sessions filter by machine read from the path (paths-pure.js,
// sessions-pure.js — neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/chemins.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../web/js/';
let C; let S;
try {
  C = await import(fileURLToPath(new URL(dossier + 'paths-pure.js', import.meta.url)));
  S = await import(fileURLToPath(new URL(dossier + 'sessions-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('le chemin se lit en segments, la racine en un segment vide', () => {
  assert.deepEqual(C.pathParts('/threads/118'), ['threads', '118']);
  assert.deepEqual(C.pathParts('/'), ['']);
  assert.deepEqual(C.pathParts(''), ['']);
  assert.deepEqual(C.pathParts('/threads/'), ['threads', '']);
  assert.deepEqual(C.pathParts('/document/3/4'), ['document', '3', '4']);
});

cas('un ancien lien #… devient un chemin ; l’invitation reste dans le fragment', () => {
  assert.equal(C.pathFromHash('#threads/118'), '/threads/118');
  assert.equal(C.pathFromHash('#pour-toi'), '/pour-toi');
  assert.equal(C.pathFromHash('#sessions/machine/a%20b'), '/sessions/machine/a%20b');
  assert.equal(C.pathFromHash('#invitation=abc'), null);
  assert.equal(C.pathFromHash('#invitation'), null);
  assert.equal(C.pathFromHash('#'), null);
  assert.equal(C.pathFromHash(''), null);
  assert.equal(C.pathFromHash(undefined), null);
});

cas('former French screen addresses translate to the English ones', () => {
  assert.equal(C.canonicalPath('/fils'), '/threads');
  assert.equal(C.canonicalPath('/fils/118/doc/t5'), '/threads/118/doc/t5');
  assert.equal(C.canonicalPath('/fils/118/fichiers'), '/threads/118/files');
  assert.equal(C.canonicalPath('/pourtoi'), '/');
  assert.equal(C.canonicalPath('/pour-toi'), '/');
  assert.equal(C.canonicalPath('/reseau'), '/network');
  assert.equal(C.canonicalPath('/consommation'), '/usage');
  assert.equal(C.canonicalPath('/postes'), '/machines');
  assert.equal(C.canonicalPath('/enrolements'), '/machines');
  assert.equal(C.canonicalPath('/personnes'), '/people');
  assert.equal(C.canonicalPath('/teams'), '/people');
  assert.equal(C.canonicalPath('/equipes'), '/people');
  assert.equal(C.canonicalPath('/teams/7'), '/people/7');
  assert.equal(C.canonicalPath('/connexions'), '/logins');
  for (const p of ['/', '', '/threads/118', '/machines', '/sessions/machine/x', '/constructor'])
    assert.equal(C.canonicalPath(p), null, p);
});

cas('les anciens bureaux Enrôlements et Jetons des machines mènent à /machines', () => {
  assert.equal(C.canonicalPath('/enrollments'), '/machines');
  assert.equal(C.canonicalPath('/machine-tokens'), '/machines');
  assert.equal(C.canonicalPath('/admin-token'), null);
});

cas('les anciennes adresses de Projets mènent à /projects', () => {
  assert.equal(C.canonicalPath('/depots'), '/projects');
  assert.equal(C.canonicalPath('/repositories'), '/projects');
  assert.equal(C.canonicalPath('/repositories/12'), '/projects/12');
  assert.equal(C.canonicalPath('/projects/12'), null);
});

cas('lien interne : même origine, chemin d’écran seulement', () => {
  const o = 'https://agora.example.com';
  assert.equal(C.innerPath(o + '/threads/3', o), '/threads/3');
  assert.equal(C.innerPath(o + '/', o), '/');
  assert.equal(C.innerPath(o + '/sessions/machine/x?y=1#z', o), '/sessions/machine/x?y=1#z');
  assert.equal(C.innerPath('https://ailleurs.org/fils/3', o), null);
  for (const p of [
    '/api/threads', '/api', '/v2/threads/3/pieces/1', '/static/agora.css', '/sw.js', '/docs',
    '/guest', '/guest/abc', '/passerelle', '/passerelle/abc', '/gateway', '/gateway/1',
    '/healthz', '/readyz', '/metrics',
  ])
    assert.equal(C.innerPath(o + p, o), null, p);
  assert.equal(C.innerPath(o + '/admin-token', o), '/admin-token');
  assert.equal(C.innerPath(o + '/document/3/4', o), '/document/3/4');
  assert.equal(C.innerPath('pas une url', o), null);
});

cas('Sessions : le filtre par machine vit dans le chemin, aller-retour', () => {
  assert.equal(S.machineFromPath('/sessions/machine/sentinel'), 'sentinel');
  assert.equal(S.machineFromPath('/sessions/machine/a%20b'), 'a b');
  assert.equal(S.machineFromPath('/sessions'), null);
  assert.equal(S.machineFromPath('/sessions/machine/'), null);
  assert.equal(S.machineFromPath('/threads/12'), null);
  assert.equal(S.machineFromPath(''), null);
  for (const m of ['sentinel', 'a b', 'é/x']) assert.equal(S.machineFromPath(S.machineSessionsPath(m)), m);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
