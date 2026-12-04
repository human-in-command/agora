// Pure unit tests: an attachment fits on one line in the thread
// ("1 image : capture.png"); lone attachments of the same author that follow each
// other make only one ("3 images : a.png, b.png, c.png"); `display: "grand"`
// (server v67) keeps the former preview.
//
// COMMAND (from the repository root):
//   node tests/front/ligne-636.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let P;
try {
  P = await import(js('attachments-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const clara = { handle: 'clara@agora', agent_type: 'human' };
const expert = { handle: 'sentinel-control-claude@sentinel', session_code: 'cugul' };
const png = (id, nom) => ({ id, name: nom, type: 'image/png', size: 74000, archived: false });
const porteur = (p, fil = 140) => `1 pièce jointe : ${p.name} (72 Ko, ${p.type}) — \`agora piece ${fil} ${p.id}\``;
let seq = 11000;
function msg(author, piece, { t = '2026-10-10T13:44:54Z', content, ...autres } = {}) {
  seq += 1;
  return { id: seq, thread_id: 140, kind: 'message', author, created_at: t, attachment: piece,
    content: content !== undefined ? content : (piece ? porteur(piece) : 'texte'), ...autres };
}

cas('affichage : « grand » seulement s’il est dit, sur le message ou la pièce', () => {
  assert.equal(P.displayOf({}), 'inline');
  assert.equal(P.displayOf({ display: null }), 'inline');
  assert.equal(P.displayOf({ display: 'inline' }), 'inline');
  assert.equal(P.displayOf({ display: 'large' }), 'large');
  assert.equal(P.displayOf({ attachment: { display: 'large' } }), 'large');
  assert.equal(P.displayOf({ display: 'énorme' }), 'inline');
  assert.equal(P.displayOf(null), 'inline');
});

cas('le genre d’une ligne', () => {
  assert.equal(P.lineKind(png(1, 'a.png')), 'image');
  assert.equal(P.lineKind({ type: 'application/pdf' }), 'pdf');
  assert.equal(P.lineKind({ type: 'application/zip' }), 'archive');
  assert.equal(P.lineKind({ type: 'text/plain' }), 'texte');
});

cas('le libellé : « 1 image : capture.png », pluriel, genres mêlés', () => {
  assert.equal(P.lineLabel([png(1, 'capture.png')]), '1 image : capture.png');
  assert.equal(P.lineLabel([png(1, 'a.png'), png(2, 'b.png'), png(3, 'c.png')]), '3 images : a.png, b.png, c.png');
  assert.equal(P.lineHead([{ type: 'application/pdf' }]), '1 PDF');
  assert.equal(P.lineHead([{ type: 'application/pdf' }, { type: 'application/pdf' }]), '2 PDF');
  assert.equal(P.lineHead([{ type: 'application/zip' }]), '1 archive');
  assert.equal(P.lineHead([png(1, 'a.png'), { type: 'application/pdf' }]), '2 fichiers');
});

cas('pièce seule : la ligne des agents ne compte pas comme texte', () => {
  assert.equal(P.singleAttachment(msg(clara, png(96, 'capture.png'))), true);
  assert.equal(P.singleAttachment(msg(expert, png(93, '634-marge.png'))), true);
});

cas('pas seule : texte autour, réponse, résumé, archivée, masquée, effacée, en grand', () => {
  const p = png(5, 'x.png');
  assert.equal(P.singleAttachment(msg(clara, p, { content: `${porteur(p)}\nRegarde ça` })), false);
  assert.equal(P.singleAttachment(msg(clara, p, { reply_to: 10 })), false);
  assert.equal(P.singleAttachment(msg(clara, p, { summary: 'r' })), false);
  assert.equal(P.singleAttachment(msg(clara, { ...p, archived: true })), false);
  assert.equal(P.singleAttachment(msg(clara, p, { hidden: true })), false);
  assert.equal(P.singleAttachment(msg(clara, p, { deleted: true })), false);
  assert.equal(P.singleAttachment(msg(clara, p, { display: 'large' })), false);
  assert.equal(P.singleAttachment(msg(clara, null)), false);
  assert.equal(P.singleAttachment({ kind: 'system', attachment: p }), false);
});

cas('trois captures collées d’un coup : une seule suite', () => {
  const a = msg(clara, png(1, 'a.png'), { t: '2026-10-10T13:44:54Z' });
  const b = msg(clara, png(2, 'b.png'), { t: '2026-10-10T13:44:56Z' });
  const c = msg(clara, png(3, 'c.png'), { t: '2026-10-10T13:45:01Z' });
  assert.equal(P.continuationOf(a, b), true);
  assert.equal(P.continuationOf(b, c), true);
});

cas('image puis commentaire, en alternance — rien ne se regroupe', () => {
  const l = [msg(expert, png(93, '634-marge.png')), msg(expert, null, { content: '**Maquette**' }),
    msg(expert, png(94, '634-commenter.png')), msg(expert, null, { content: 'Tu sélectionnes…' })];
  assert.equal(P.continuationOf(l[0], l[1]), false);
  assert.equal(P.continuationOf(l[1], l[2]), false);
  assert.equal(P.continuationOf(l[2], l[3]), false);
});

cas('auteurs différents, sessions différentes, écart de plus de 10 min : pas de suite', () => {
  const a = msg(clara, png(1, 'a.png'));
  assert.equal(P.continuationOf(a, msg(expert, png(2, 'b.png'))), false);
  const e1 = msg(expert, png(3, 'c.png'));
  assert.equal(P.continuationOf(e1, msg({ ...expert, session_code: 'higur' }, png(4, 'd.png'))), false);
  assert.equal(P.continuationOf(a, msg(clara, png(5, 'e.png'), { t: '2026-10-10T13:55:00Z' })), false);
  assert.equal(P.continuationOf(a, msg(clara, png(6, 'f.png'), { t: '2026-10-10T13:54:54Z' })), true);
});

cas('une pièce en grand coupe la suite', () => {
  const a = msg(clara, png(1, 'a.png'));
  const b = msg(clara, png(2, 'b.png'), { display: 'large' });
  const c = msg(clara, png(3, 'c.png'));
  assert.equal(P.continuationOf(a, b), false);
  assert.equal(P.continuationOf(b, c), false);
});

cas('le dépôt d’une pièce : `affichage` en paramètre de requête, seulement s’il est choisi', () => {
  assert.equal(P.depositPath(140, 'a b.png'), '/api/v3/ui/threads/140/attachments?name=a%20b.png');
  assert.equal(P.depositPath(140, 'a.png', 'large'), '/api/v3/ui/threads/140/attachments?name=a.png&display=large');
  assert.equal(P.depositPath(140, 'a.png', 'inline'), '/api/v3/ui/threads/140/attachments?name=a.png&display=inline');
  assert.equal(P.depositPath(140, 'a.png', 'autre'), '/api/v3/ui/threads/140/attachments?name=a.png');
});

cas('la préférence lue : ligne, grand, sinon rien', () => {
  assert.equal(P.readDisplay({ display: 'large' }), 'large');
  assert.equal(P.readDisplay({ display: 'inline' }), 'inline');
  assert.equal(P.readDisplay({ display: null }), null);
  assert.equal(P.readDisplay(null), null);
});

if (echecs) { console.error(`${echecs}/${n} cas en échec`); process.exit(1); }
console.log(`${n} cas, tous verts`);
