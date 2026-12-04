// Pure unit tests: nothing is deleted any more. A message is masked, an attachment
// archived, only the human erases (mandatory reason); an older server keeps the
// former display. Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/lot-d-565.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const D = await import(js('documents-pure.js'));
const P = await import(js('attachments-pure.js'));

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('un serveur sans le lot D se reconnaît à l’absence des champs', () => {
  assert.equal(D.carriesHide({ id: 1, content: 'x' }), false);
  assert.equal(D.carriesHide({ id: 1, hidden: false }), true);
  assert.equal(D.carriesHide(null), false);
  assert.equal(D.carriesAttachmentArchive({ id: 3, name: 'a.png' }), false);
  assert.equal(D.carriesAttachmentArchive({ id: 3, archived_at: null }), true);
});

cas('les routes : /api, jamais /v2 ; masquer et effacer ne passent pas par DELETE', () => {
  assert.equal(D.hidePath(140, 9, true), '/api/v3/threads/140/messages/9/hide');
  assert.equal(D.hidePath(140, 9, false), '/api/v3/threads/140/messages/9/unhide');
  assert.equal(D.attachmentArchivePath(140, 12, 'archiver'), '/api/v3/ui/threads/140/attachments/12/archiver');
  assert.equal(D.attachmentArchivePath(140, 12, 'restaurer'), '/api/v3/ui/threads/140/attachments/12/restaurer');
  assert.equal(D.erasePath(140, 'message', 9), '/api/v3/ui/threads/140/messages/9/erase');
  assert.equal(D.erasePath(140, 'piece', 12), '/api/v3/ui/threads/140/attachments/12/erase');
  assert.equal(D.erasePath(140, 'document', 133), '/api/v3/ui/threads/140/documents/133/erase');
  assert.deepEqual(D.eraseBody('document', 'x'), { reason: 'x' });
  assert.deepEqual(D.eraseBody('piece', 'x'), { reason: 'x' });
});

cas('la ligne d’un message masqué dit qui et quand', () => {
  assert.equal(D.hiderName('clara@agora', 'clara@agora', 'Clara'), 'Clara');
  assert.equal(D.hiderName('clara@agora', 'claude@sentinel', 'Expert'), 'clara');
  assert.equal(D.hiderName('operateur:sentinel'), 'l’opérateur');
  assert.equal(D.hiderName(null), 'quelqu’un');
  assert.equal(D.hiddenLabel('Clara', '10/10 12:12'), 'Message masqué par Clara · 10/10 12:12');
  assert.equal(D.hiddenLabel('Clara', ''), 'Message masqué par Clara');
});

cas('les pièces archivées sont à part, le filtre les compte', () => {
  const p = D.partitionAttachments([{ id: 1 }, { id: 2, archived_at: '2026-10-10T10:00:00Z' }, { id: 3, archived_at: null }]);
  assert.deepEqual(p.vivantes.map((x) => x.id), [1, 3]);
  assert.deepEqual(p.archivees.map((x) => x.id), [2]);
  assert.equal(D.archivedOnesLabel(2), 'Archivées · 2');
  assert.equal(D.archivedAttachmentLabel('clara@agora', '10/10 12:12'), 'Archivée par clara · 10/10 12:12');
  assert.equal(D.archiveReturn('plan.pdf'), '« plan.pdf » archivée');
  assert.equal(P.archivedLabel({ name: 'a.png' }), 'Pièce archivée · a.png');
  assert.equal(P.archivedLabel({}), 'Pièce archivée');
});

cas('la raison d’un effacement est obligatoire, 500 caractères au plus', () => {
  assert.equal(D.erasureCause(''), null);
  assert.equal(D.erasureCause('   \n '), null);
  assert.equal(D.erasureCause('  un jeton publié  '), 'un jeton publié');
  assert.equal(D.erasureCause('x'.repeat(500)).length, 500);
  assert.equal(D.erasureCause('x'.repeat(501)), null);
});

cas('la fenêtre dit l’irréversible et renvoie au geste qui range', () => {
  const m = D.eraseText('message', '');
  assert.equal(m.titre, 'Effacer définitivement ce message');
  assert.match(m.avis, /^Le contenu/);
  assert.match(m.avis, /ne se défait pas/);
  assert.match(m.avis, /secret/);
  assert.match(m.avis, /masque-le/);
  // An agent's message cannot be masked from the interface: no referral.
  assert.doesNotMatch(D.eraseText('message', '', false).avis, /masque/);
  const p = D.eraseText('piece', 'cle.txt');
  assert.match(p.avis, /^« cle\.txt » : le contenu/);
  assert.match(p.avis, /archive-le/);
  assert.equal(D.eraseText('document', 'Plan').titre, 'Effacer définitivement ce document');
});

cas('422 reason_required et 409 system_line dits en clair, le reste à la boîte d’erreur', () => {
  const e = (status, error) => ({ status, body: { error } });
  assert.match(D.eraseRefusal(e(422, 'reason_required')), /raison est obligatoire/);
  assert.match(D.eraseRefusal(e(409, 'system_line')), /ne s’efface pas/);
  assert.equal(D.eraseRefusal(e(403, 'humain_non_participant')), null);
  assert.equal(D.eraseRefusal(null), null);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
