// Pure unit tests: the thread line of the human's "J'ai fini" says "a fini avec",
// that of an archiving stays "a archivé". Twin of `domain/events.py::_document`.
// Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/fini-681.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let E; let D;
try {
  E = await import(js('events-pure.js'));
  D = await import(js('documents-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const TITRE = 'Réagir à un message par un émoji';
const ligne = (data) => ({ id: 1, kind: 'system', event: 'document', event_data: data, content: 'texte du serveur' });
const FINI = { archive_doc: 'archiver', document: 168, fini: true, par: 'humain', qui: 'Clara', titre: TITRE, travail: true };
const ARCHIVE = { archive_doc: 'archiver', document: 168, par: 'humain', qui: 'Clara', titre: TITRE, travail: true };

cas('« J’ai fini » : « Clara a fini avec « … » »', () => {
  assert.equal(E.eventRendering(ligne(FINI)).texte, `Clara a fini avec « ${TITRE} »`);
});

cas('un archivage sans « J’ai fini » reste « a archivé »', () => {
  assert.equal(E.eventRendering(ligne(ARCHIVE)).texte, `Clara a archivé « ${TITRE} »`);
});

cas('la ligne du « J’ai fini » reste une ligne d’archive (pas un dépôt)', () => {
  assert.equal(D.isArchiveLine(ligne(FINI)), true);
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
