// Pure unit tests: the full-screen image viewer — the list of the images of a thread
// and navigation, zoom bounds, zoom around a point (wheel, pinch, double tap),
// movement limited to the image, the decision of a swipe gesture.
//
// COMMAND (from the repository root):
//   node tests/front/visionneuse.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/viewer-pure.js', import.meta.url));
let V;
try { V = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const proche = (a, b, eps = 1e-6) => assert.ok(Math.abs(a - b) < eps, `${a} ≉ ${b}`);

const img = (id, created_at, extra = {}) => ({ id, name: `i${id}.png`, type: 'image/png', created_at, ...extra });

// -- the list and navigation -------------------------------------------------------------

cas('la liste est triée de la plus ancienne à la plus récente, sans doublon', () => {
  const l = V.mergeImages([img(3, '2026-10-02T10:00:00Z')],
    [img(1, '2026-10-01T10:00:00Z'), img(2, '2026-10-01T10:00:00Z'), img(3, '2026-10-02T10:00:00Z')]);
  assert.deepEqual(l.map((x) => x.id), [1, 2, 3]);
});

cas('une image revue complète l’ancienne sans perdre ses champs', () => {
  const l = V.mergeImages([img(1, '2026-10-01T10:00:00Z', { message_id: 9 })],
    [img(1, '2026-10-01T10:00:00Z', { auteur: { name: 'clara' } })]);
  assert.equal(l.length, 1);
  assert.equal(l[0].message_id, 9);
  assert.equal(l[0].auteur.name, 'clara');
});

cas('seules les images entrent dans la liste', () => {
  const l = V.mergeImages([], [img(1, '2026-10-01T10:00:00Z'),
    { id: 2, name: 'a.pdf', type: 'application/pdf', created_at: '2026-10-01T10:00:00Z' },
    { id: 3, name: 'a.zip', type: 'application/zip', created_at: '2026-10-01T10:00:00Z' }]);
  assert.deepEqual(l.map((x) => x.id), [1]);
});

cas('la liste d’origine n’est pas modifiée', () => {
  const a = [img(2, '2026-10-02T10:00:00Z')];
  V.mergeImages(a, [img(1, '2026-10-01T10:00:00Z')]);
  assert.equal(a.length, 1);
});

cas('indexDe : la place d’une image, -1 si absente', () => {
  const l = [img(4, 'a'), img(7, 'b')];
  assert.equal(V.indexById(l, 7), 1);
  assert.equal(V.indexById(l, 5), -1);
});

cas('voisin : suivante et précédente, pas de bouclage aux bords', () => {
  assert.equal(V.neighbor(0, 3, 1), 1);
  assert.equal(V.neighbor(1, 3, -1), 0);
  assert.equal(V.neighbor(2, 3, 1), null);
  assert.equal(V.neighbor(0, 3, -1), null);
  assert.equal(V.neighbor(0, 1, 1), null);
  assert.equal(V.neighbor(-1, 3, 1), null);
});

cas('compteur : « 2 / 5 », rien pour une image seule', () => {
  assert.equal(V.counter(1, 5), '2 / 5');
  assert.equal(V.counter(0, 1), '');
  assert.equal(V.counter(-1, 4), '');
});

// -- zoom (the floor: 100 % = fitted, "−" goes below)

cas('borner : entre le plancher (25 % de l’ajusté) et le maximum', () => {
  assert.equal(V.clamp(0.5), 0.5); // under fitted, above the floor: kept
  assert.equal(V.clamp(0.1), V.ZOOM_MIN);
  assert.equal(V.clamp(1), 1);
  assert.equal(V.clamp(3), 3);
  assert.equal(V.clamp(99), V.ZOOM_MAX);
  assert.equal(V.clamp(NaN), V.ZOOM_MIN);
});

cas('basculerZoom : double appui agrandit, un second revient à l’ajusté', () => {
  assert.equal(V.toggleZoom(1), V.ZOOM_DOUBLE);
  assert.equal(V.toggleZoom(1.02), V.ZOOM_DOUBLE);
  assert.equal(V.toggleZoom(2.5), 1);
  assert.equal(V.toggleZoom(5), 1);
  assert.equal(V.toggleZoom(0.5), 1); // from the reduced image, back to fitted
});

cas('zoomMolette : vers le haut agrandit, vers le bas réduit — sous l’ajusté, jusqu’au plancher', () => {
  assert.ok(V.wheelZoom(2, -100, 0) > 2);
  assert.ok(V.wheelZoom(2, 100, 0) < 2);
  assert.ok(V.wheelZoom(1, 100, 0) < 1, 'la molette descend sous l’ajusté');
  assert.ok(V.wheelZoom(1, 100, 0) >= V.ZOOM_MIN);
  assert.equal(V.wheelZoom(1, 1e9, 0), V.ZOOM_MIN);
  assert.equal(V.wheelZoom(V.ZOOM_MAX, -500, 0), V.ZOOM_MAX);
  // "lines" mode (some wheels) weighs more than pixel mode
  assert.ok(V.wheelZoom(2, -3, 1) > V.wheelZoom(2, -3, 0));
});

// -- fitted size and movement ----------------------------------------------------------

cas('tailleAjustee : l’image tient dans la vue, proportions gardées', () => {
  const t = V.fittedSize(2000, 1000, 400, 800);
  proche(t.w, 400); proche(t.h, 200);
  const t2 = V.fittedSize(1000, 2000, 400, 800);
  proche(t2.w, 400); proche(t2.h, 800);
});

cas('tailleAjustee : une petite image n’est pas étirée au-delà de deux fois', () => {
  const t = V.fittedSize(50, 50, 800, 800);
  proche(t.w, 100); proche(t.h, 100);
});

cas('tailleAjustee : dimensions inconnues, pas de NaN', () => {
  const t = V.fittedSize(0, 0, 400, 800);
  assert.ok(Number.isFinite(t.w) && Number.isFinite(t.h));
});

// -- maximum zoom: at least 2 times the real size --------------------------

cas('zoomMax : max(6, 2 / échelle de l’image ajustée)', () => {
  // 3644 × 600 board on a 390 px phone: scale ≈ 0.107 → ≈ 18.7
  const t = V.fittedSize(3644, 600, 390, 800);
  proche(V.zoomMax(t, 3644), 2 / (390 / 3644));
  assert.ok(V.zoomMax(t, 3644) > V.ZOOM_MAX);
  // fitted at 2 × the real size reaches 2 / 2 = 1 → the floor of 6 applies
  assert.equal(V.zoomMax(V.fittedSize(50, 50, 800, 800), 50), V.ZOOM_MAX);
  // image about the size of the view: 2 / 1 = 2 → 6
  assert.equal(V.zoomMax(V.fittedSize(400, 300, 400, 800), 400), V.ZOOM_MAX);
});

cas('zoomMax : dimensions inconnues ou nulles, le plancher', () => {
  assert.equal(V.zoomMax({ w: 400, h: 800 }, 0), V.ZOOM_MAX);
  assert.equal(V.zoomMax({ w: 0, h: 0 }, 3000), V.ZOOM_MAX);
  assert.equal(V.zoomMax(null, 3000), V.ZOOM_MAX);
});

cas('tailleAjustee : porte le zoom maximal de l’image', () => {
  const t = V.fittedSize(3644, 600, 390, 800);
  proche(t.max, 2 * 3644 / 390);
  assert.equal(V.fittedSize(0, 0, 400, 800).max, V.ZOOM_MAX);
});

cas('borner : prend le maximum donné', () => {
  assert.equal(V.clamp(15, 18), 15);
  assert.equal(V.clamp(99, 18), 18);
  assert.equal(V.clamp(99), V.ZOOM_MAX);
});

cas('zoomerAutour, limiter, pincer : vont jusqu’à 2 × la taille réelle, pas plus', () => {
  const t = V.fittedSize(3644, 600, 390, 800);
  const vue = { w: 390, h: 800 };
  const e = V.zoomAround({ z: 1, x: 0, y: 0 }, 99, { x: 0, y: 0 }, t, vue);
  proche(e.z, t.max);
  proche(t.w * e.z, 2 * 3644); // displayed width = 2 × the real width
  proche(V.limitTo({ z: 99, x: 0, y: 0 }, t, vue).z, t.max);
  const p = V.pinch({ z: 1, x: 0, y: 0, d: 10, m: { x: 0, y: 0 } }, 1000, { x: 0, y: 0 }, t, vue);
  proche(p.z, t.max);
});

cas('zoomMolette : franchit 6 sur une grande image, s’arrête au maximum', () => {
  const t = V.fittedSize(3644, 600, 390, 800);
  assert.ok(V.wheelZoom(V.ZOOM_MAX, -300, 0, t.max) > V.ZOOM_MAX);
  proche(V.wheelZoom(t.max, -500, 0, t.max), t.max);
});

cas('basculerZoom : double appui garde ses valeurs, jamais au-delà de la borne', () => {
  assert.equal(V.toggleZoom(1, 18), V.ZOOM_DOUBLE);
  assert.equal(V.toggleZoom(5, 18), 1);
  assert.equal(V.toggleZoom(1, 2), 2); // bound lower than 2.5
  assert.equal(V.toggleZoom(1), V.ZOOM_DOUBLE);
});

cas('limiter : image ajustée, aucun déplacement', () => {
  assert.deepEqual(V.limitTo({ z: 1, x: 40, y: -30 }, { w: 400, h: 200 }, { w: 400, h: 800 }),
    { z: 1, x: 0, y: 0 });
});

cas('limiter : zoomée, le bord de l’image ne passe pas le bord de la vue', () => {
  const taille = { w: 400, h: 200 }; const vue = { w: 400, h: 800 };
  // at ×3: 1200 wide for 400 of view → ±400; height 600 < 800 → 0
  const e = V.limitTo({ z: 3, x: 900, y: 50 }, taille, vue);
  assert.equal(e.x, 400);
  assert.equal(e.y, 0);
  assert.equal(V.limitTo({ z: 3, x: -900, y: 0 }, taille, vue).x, -400);
  assert.equal(V.limitTo({ z: 3, x: 120, y: 0 }, taille, vue).x, 120);
});

cas('limiter : borne aussi le zoom', () => {
  assert.equal(V.limitTo({ z: 50, x: 0, y: 0 }, { w: 100, h: 100 }, { w: 100, h: 100 }).z, V.ZOOM_MAX);
});

cas('zoomerAutour : le point sous le doigt ne bouge pas', () => {
  const taille = { w: 800, h: 600 }; const vue = { w: 800, h: 600 };
  const e0 = { z: 1, x: 0, y: 0 };
  // focus at (200, 100) from the center; zoom ×2 → the image slides by (-200, -100)
  const e1 = V.zoomAround(e0, 2, { x: 200, y: 100 }, taille, vue);
  assert.equal(e1.z, 2);
  proche(e1.x, -200); proche(e1.y, -100);
});

cas('zoomerAutour : revenir à ×1 recentre l’image', () => {
  const taille = { w: 800, h: 600 }; const vue = { w: 800, h: 600 };
  const e = V.zoomAround({ z: 3, x: -300, y: -200 }, 1, { x: 100, y: 50 }, taille, vue);
  assert.deepEqual(e, { z: 1, x: 0, y: 0 });
});

cas('zoomerAutour : le zoom demandé est borné', () => {
  const taille = { w: 800, h: 600 };
  assert.equal(V.zoomAround({ z: 1, x: 0, y: 0 }, 99, { x: 0, y: 0 }, taille, taille).z, V.ZOOM_MAX);
});

cas('pincer : deux doigts qui s’écartent agrandissent, autour du milieu', () => {
  const taille = { w: 800, h: 600 };
  const dep = { z: 1, x: 0, y: 0, d: 100, m: { x: 100, y: 0 } };
  const e = V.pinch(dep, 200, { x: 100, y: 0 }, taille, taille);
  assert.equal(e.z, 2);
  proche(e.x, -100); proche(e.y, 0);
});

cas('pincer : le milieu qui se déplace emmène l’image', () => {
  const taille = { w: 800, h: 600 };
  const dep = { z: 2, x: 0, y: 0, d: 100, m: { x: 0, y: 0 } };
  const e = V.pinch(dep, 100, { x: 50, y: 20 }, taille, taille);
  assert.equal(e.z, 2);
  proche(e.x, 50); proche(e.y, 20);
});

cas('pincer : deux doigts confondus, pas de division par zéro', () => {
  const taille = { w: 800, h: 600 };
  const e = V.pinch({ z: 2, x: 0, y: 0, d: 0, m: { x: 0, y: 0 } }, 50, { x: 0, y: 0 }, taille, taille);
  assert.ok(Number.isFinite(e.z) && Number.isFinite(e.x));
});

// -- gestures ------------------------------------------------------------------------------

cas('doubleAppui : deux appuis proches dans le temps et l’espace', () => {
  const a = { t: 1000, x: 100, y: 100 };
  assert.equal(V.doubleTap(a, { t: 1200, x: 105, y: 98 }), true);
  assert.equal(V.doubleTap(a, { t: 1500, x: 100, y: 100 }), false);
  assert.equal(V.doubleTap(a, { t: 1100, x: 200, y: 100 }), false);
  assert.equal(V.doubleTap(null, { t: 1100, x: 200, y: 100 }), false);
});

cas('decision : glisser vers le bas ferme', () => {
  assert.equal(V.decision(5, 140, { w: 400, h: 800 }), 'fermer');
});

cas('decision : glisser vers le haut ne ferme pas', () => {
  assert.equal(V.decision(0, -300, { w: 400, h: 800 }), 'rien');
});

cas('decision : balayage vers la gauche = image suivante, vers la droite = précédente', () => {
  assert.equal(V.decision(-120, 10, { w: 400, h: 800 }), 'suivant');
  assert.equal(V.decision(120, -10, { w: 400, h: 800 }), 'precedent');
});

cas('decision : un petit mouvement n’est pas un geste', () => {
  assert.equal(V.decision(20, 15, { w: 400, h: 800 }), 'rien');
});

cas('decision : le sens dominant l’emporte', () => {
  assert.equal(V.decision(-100, 180, { w: 400, h: 800 }), 'fermer');
  assert.equal(V.decision(-200, 90, { w: 400, h: 800 }), 'suivant');
});

cas('estClicDehors : hors du rectangle de l’image', () => {
  const taille = { w: 400, h: 200 }; const vue = { w: 400, h: 800 };
  const e = { z: 1, x: 0, y: 0 };
  assert.equal(V.isInImage({ x: 200, y: 400 }, e, taille, vue), true);
  assert.equal(V.isInImage({ x: 200, y: 100 }, e, taille, vue), false); // above the image
  assert.equal(V.isInImage({ x: 200, y: 700 }, e, taille, vue), false);
  // zoomed, the image covers more
  assert.equal(V.isInImage({ x: 200, y: 150 }, { z: 3, x: 0, y: 0 }, taille, vue), true);
});

cas('distance et milieu de deux doigts', () => {
  proche(V.distance({ x: 0, y: 0 }, { x: 3, y: 4 }), 5);
  assert.deepEqual(V.middle({ x: 0, y: 10 }, { x: 10, y: 20 }), { x: 5, y: 15 });
});

cas('legende : nom, auteur et date, sans trou', () => {
  assert.equal(V.caption({ name: 'a.png' }, 'Clara', '09/10 14:02'), 'a.png · Clara · 09/10 14:02');
  assert.equal(V.caption({ name: 'a.png' }, '', '09/10 14:02'), 'a.png · 09/10 14:02');
  assert.equal(V.caption({ name: 'a.png' }, '', ''), 'a.png');
});

cas('libelleReponse : message porteur connu ou non', () => {
  assert.equal(V.answerPossible({ message_id: 12 }), true);
  assert.equal(V.answerPossible({}), false);
  assert.equal(V.answerPossible(null), false);
});

console.log(`${n - echecs}/${n} cas verts`);
if (echecs) process.exit(1);
