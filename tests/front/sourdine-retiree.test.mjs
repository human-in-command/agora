// Pure unit tests: the mute of a thread disappears, "leaving the thread" replaces it.
// No interface module reads a mute field any more (`muted_at` of participants,
// `sans_depot.sourdines` of messages, `muted_thread_ids` of Network sessions): the
// server no longer sends them, a leftover would display a state that no longer
// exists. Source reading only, neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/sourdine-retiree.test.mjs

import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const dossier = fileURLToPath(new URL('../../sentinel_agora/v2/static/js/', import.meta.url));

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const sources = readdirSync(dossier).filter((f) => f.endsWith('.js'))
  .map((f) => [f, readFileSync(dossier + f, 'utf8')]);

cas('des modules sont lus', () => assert.ok(sources.length > 20, `${sources.length} modules`));

// The server fields, and what the interface displayed ("en sourdine", the 'sourdine'
// label); history comments may name it.
for (const champ of ['muted_at', 'muted_thread_ids', '.sourdines', 'en sourdine', "'sourdine'"]) {
  cas(`aucun module ne lit « ${champ} »`, () => {
    const avec = sources.filter(([, s]) => s.toLowerCase().includes(champ)).map(([f]) => f);
    assert.deepEqual(avec, []);
  });
}

cas('Réseau ne trace plus de lien « muted »', () => {
  const [, s] = sources.find(([f]) => f === 'network-scene.js');
  assert.ok(!/\bl\.muted\b|\bo\.muted\b|muted:/.test(s));
});

if (echecs) { console.error(`${echecs}/${n} cas en échec`); process.exit(1); }
console.log(`ok ${n} cas`);
