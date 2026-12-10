// Pure unit tests: the viewer of an image of a review deck — the order of the images to
// browse (that of the deck's blocks, a live section with an image counts, archived ones
// and deleted files stay out), the "bloc N / M · suivant : …" counter, and the zoom
// floor: "−" goes below the fitted size (100 % = fitted) down to 25 %, the real size of
// an enlarged small image stays reachable, the double tap comes back to fitted.
//
// COMMAND (from the repository root):
//   node tests/front/visionneuse-646.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../web/js/${f}`, import.meta.url));
let T, V;
try {
  T = await import(js('decks-pure.js'));
  V = await import(js('viewer-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const proche = (a, b, eps = 1e-6) => assert.ok(Math.abs(a - b) < eps, `${a} ≉ ${b}`);

const piece = (id, extra = {}) => ({ id, name: `p${id}.png`, type: 'image/png', size: 1, deleted: false, ...extra });
const image = (id, extra = {}) => ({ id, type: 'attachment', archived: false, caption: `légende ${id}`, created_at: 't', author: { name: 'a' }, attachment: piece(id + 100), ...extra });
const texte = (id, extra = {}) => ({ id, type: 'text', archived: false, ...extra });
const section = (id, extra = {}) => ({ id, type: 'section', archived: false, heading: `S ${id}`, ...extra });

// -- the order of the images of a review deck ------------------------------------------------

cas('une section vivante à image compte, à sa place dans l’ordre des blocs', () => {
  const blocs = [image(1), section(2, { attachment: piece(200), caption: 'le contexte' }), texte(3), image(4)];
  const l = T.documentImages(blocs);
  assert.deepEqual(l.map((x) => x.bloc), [1, 2, 4]);
  assert.equal(l[1].id, 200);
  assert.equal(V.imageTitle(l[1]), 'le contexte');
});

cas('une section archivée, un bloc archivé, un fichier supprimé : dehors', () => {
  const blocs = [image(1), section(2, { archived: true, attachment: piece(200) }),
    image(3, { archived: true }), image(4, { attachment: piece(104, { deleted: true }) }), image(5)];
  const l = T.documentImages(blocs);
  assert.deepEqual(l.map((x) => x.bloc), [1, 5]);
});

cas('une section sans image, un PDF : ne coupent pas le parcours', () => {
  const blocs = [section(1), image(2),
    section(3, { attachment: { id: 300, name: 'r.pdf', type: 'application/pdf', deleted: false } }), image(4)];
  const l = T.documentImages(blocs);
  assert.deepEqual(l.map((x) => x.bloc), [2, 4]);
});

cas('le voisin précédent / suivant suit cet ordre, sans boucler', () => {
  const blocs = [image(1), section(2, { attachment: piece(200) }), texte(3), image(4, { archived: true }), image(5)];
  const l = T.documentImages(blocs);
  const ids = l.map((x) => x.bloc); // [1, 2, 5]
  assert.deepEqual(ids, [1, 2, 5]);
  // from the section: next = 5, previous = 1
  assert.equal(V.neighbor(ids.indexOf(2), ids.length, 1), ids.indexOf(5));
  assert.equal(V.neighbor(ids.indexOf(2), ids.length, -1), ids.indexOf(1));
  // at the edges, nothing: the arrows disappear
  assert.equal(V.neighbor(ids.indexOf(1), ids.length, -1), null);
  assert.equal(V.neighbor(ids.indexOf(5), ids.length, 1), null);
  // the rank of the clicked block (an attachment filed twice: we start from the block)
  assert.equal(T.imageRank(l, 2), 1);
  assert.equal(T.imageRank(l, 99), 0);
});

// -- the counter of a review deck ------------------------------------------------------------

cas('compteurAssemblage : « bloc N / M · suivant : titre »', () => {
  assert.equal(V.deckCounter(0, 7, { name: 'suivante.png' }), 'bloc 1 / 7 · suivant : suivante.png');
  assert.equal(V.deckCounter(2, 7, { titre: 'Le contexte', name: 'planche.png' }), 'bloc 3 / 7 · suivant : Le contexte');
  assert.equal(V.deckCounter(6, 7, null), 'bloc 7 / 7');
  // a single image: nothing, like the thread counter
  assert.equal(V.deckCounter(0, 1, null), '');
});

// -- the zoom floor --------------------------------------------------------------------------

cas('borner : 100 % reste l’ajusté, « − » descend jusqu’à 25 %, pas plus bas', () => {
  proche(V.ZOOM_MIN, 0.25);
  assert.equal(V.clamp(1), 1);
  assert.equal(V.clamp(0.5), 0.5);
  assert.equal(V.clamp(0.1), V.ZOOM_MIN);
  assert.equal(V.clamp(NaN), V.ZOOM_MIN);
});

cas('une petite image agrandie pour remplir l’écran retrouve sa taille réelle', () => {
  // 400 px wide, enlarged twice to fill a 1,600 px view: the fitted size (800 px) is at
  // 100 %, the real size (400 px) at 50 % — reached
  const t = V.fittedSize(400, 300, 1600, 900);
  proche(t.w, 800);
  const reel = 400 / t.w;
  proche(reel, 0.5);
  assert.ok(reel >= V.ZOOM_MIN, 'la taille réelle est au-dessus du plancher');
  assert.equal(V.clamp(reel, t.max), reel);
});

cas('zoomMolette et limiter descendent sous 100 % et s’arrêtent au plancher', () => {
  assert.ok(V.wheelZoom(1, 100, 0) < 1, 'la molette dézoome sous l’ajusté');
  assert.ok(V.wheelZoom(1, 100, 0) >= V.ZOOM_MIN);
  proche(V.wheelZoom(1, 1e9, 0), V.ZOOM_MIN);
  const t = { w: 800, h: 600, max: 6 };
  const vue = { w: 1600, h: 900 };
  proche(V.limitTo({ z: 0.5, x: 0, y: 0 }, t, vue).z, 0.5);
  proche(V.limitTo({ z: 0.01, x: 0, y: 0 }, t, vue).z, V.ZOOM_MIN);
  // an image smaller than the view stays centered when reduced
  const e = V.limitTo({ z: 0.5, x: 300, y: 200 }, t, vue);
  proche(e.x, 0); proche(e.y, 0);
});

cas('zoomerAutour dézoome en gardant le foyer, jusqu’au plancher', () => {
  const t = { w: 800, h: 600, max: 6 };
  const vue = { w: 1600, h: 900 };
  const e = V.zoomAround({ z: 1, x: 0, y: 0 }, 0.4, { x: 100, y: 0 }, t, vue);
  proche(e.z, 0.4);
  proche(V.zoomAround({ z: 1, x: 0, y: 0 }, 0.1, { x: 100, y: 0 }, t, vue).z, V.ZOOM_MIN);
});

cas('basculerZoom : depuis l’ajusté agrandit, depuis n’importe quel autre zoom revient à l’ajusté', () => {
  assert.equal(V.toggleZoom(1), V.ZOOM_DOUBLE);
  assert.equal(V.toggleZoom(1.02), V.ZOOM_DOUBLE);
  assert.equal(V.toggleZoom(2.5), 1);
  assert.equal(V.toggleZoom(5), 1);
  assert.equal(V.toggleZoom(0.5), 1, 'un double appui sur une image dézoomée revient à l’ajusté');
  assert.equal(V.toggleZoom(0.3), 1);
});

cas('le titre est la légende, sinon le titre de la section, jamais le nom du fichier ; le compteur ne compte que le document', () => {
  const blocs = [image(1, { caption: '' }), section(2, { attachment: piece(200), caption: '' }), image(3)];
  const l = T.documentImages(blocs);
  assert.equal(l.length, 3);
  assert.equal(l[1].titre, 'S 2');
  assert.equal(V.imageTitle(l[1]), 'S 2');
  assert.equal(l[2].titre, 'légende 3');
  assert.equal(T.imageRank(l, 3), 2);
});

console.log(`\n${n - echecs}/${n} cas OK`);
process.exit(echecs ? 1 : 0);
