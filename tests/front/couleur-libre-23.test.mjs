// the free color of a repository. It wins over the preset slot everywhere the slot
// was used; the 4.5:1 contrast holds as for a slot (hue kept, lightness corrected
// as little as possible), including for a very dark or very light color chosen by
// the human; the scene computes its variant for each theme, at 5:1 like its
// tokens; choosing a slot again comes back to the palette.
//
// COMMAND (from the repository root):
//   node tests/front/couleur-libre-23.test.mjs
import assert from 'node:assert/strict';

const js = (f) => import(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const T = await js('tints-pure.js');
const S = await js('sessions-pure.js');
const D = await js('departure-pure.js');

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

const pire = (c, fonds) => Math.min(...fonds.map((f) => T.contrast(c, f)));
// Colors a human can pick in the selector: the extremes first.
const EXTREMES = ['#000000', '#ffffff', '#0a0a0a', '#f8f8f8', '#101820', '#fffff0', '#ffff00',
  '#0000ff', '#00ffff', '#ff00ff', '#ff0000', '#00ff00', '#202060', '#e0ffe0'];
const AU_HASARD = Array.from({ length: 40 }, (_, i) =>
  `#${((i * 2654435761) >>> 8 & 0xffffff).toString(16).padStart(6, '0')}`);
const FAMILLE = (hex) => Math.hypot(...T.oklab(hex).slice(1)) > 0.04;   // enough chroma for a hue

// -- the base of a repository ------------------------------------------------------

cas('couleur libre : #rrggbb seulement, en minuscules', () => {
  assert.equal(T.freeColor('#A0B1C2'), '#a0b1c2');
  for (const v of [null, undefined, '', 'rouge', '#abc', '#a0b1c2ff', 'a0b1c2', '#g0b1c2', 3]) {
    assert.equal(T.freeColor(v), null, String(v));
  }
});

cas('la base d’un dépôt : la couleur libre l’emporte sur la case', () => {
  assert.equal(T.repoBase({ slot: 3, hex: '#C0FFEE' }), '#c0ffee');
  assert.equal(T.repoBase({ slot: null, hex: '#c0ffee' }), '#c0ffee');
});

cas('sans couleur libre, ou une couleur invalide : la case', () => {
  assert.equal(T.repoBase({ slot: 3, hex: null }), T.SLOT_COLORS[3]);
  assert.equal(T.repoBase({ slot: 3 }), T.SLOT_COLORS[3]);
  assert.equal(T.repoBase({ slot: 3, hex: 'rouge' }), T.SLOT_COLORS[3]);
  assert.equal(T.repoBase({ slot: 17 }), T.SLOT_COLORS[3]);   // modulo, like the scene
});

cas('ni case ni couleur : rien', () => {
  assert.equal(T.repoBase({}), null);
  assert.equal(T.repoBase(), null);
  assert.equal(T.repoBase({ slot: null, hex: null }), null);
});

// -- the contrast, on both themes --------------------------------------------------

cas('4,5:1 tenu sur les deux thèmes, y compris très sombre ou très claire', () => {
  for (const c of [...EXTREMES, ...AU_HASARD]) {
    for (const [nom, fonds] of [['sombre', T.DARK_BACKGROUNDS], ['clair', T.LIGHT_BACKGROUNDS]]) {
      for (const x of T.shades(c, 4, fonds)) {
        assert.ok(pire(x, fonds) >= T.CONTRAST_MIN, `${c} → ${x} en ${nom} : ${pire(x, fonds).toFixed(2)}`);
      }
    }
  }
});

cas('une couleur qui tient déjà le contraste reste telle quelle', () => {
  assert.equal(T.shades('#ffff00', 1, T.DARK_BACKGROUNDS)[0], '#ffff00');
  assert.equal(T.shades('#0000ff', 1, T.LIGHT_BACKGROUNDS)[0], '#0000ff');
  assert.equal(T.shades('#3a6cb7', 1, T.LIGHT_BACKGROUNDS)[0], '#3a6cb7');
});

cas('la correction est minimale : juste au-dessus du seuil', () => {
  for (const [c, fonds] of [['#000000', T.DARK_BACKGROUNDS], ['#202060', T.DARK_BACKGROUNDS],
    ['#ffffff', T.LIGHT_BACKGROUNDS], ['#ffff00', T.LIGHT_BACKGROUNDS], ['#e0ffe0', T.LIGHT_BACKGROUNDS]]) {
    const x = T.shades(c, 1, fonds)[0];
    assert.notEqual(x, c);
    assert.ok(pire(x, fonds) < 4.8, `${c} → ${x} : ${pire(x, fonds).toFixed(2)}, plus que le nécessaire`);
  }
});

cas('sur fond sombre on éclaircit, sur fond clair on assombrit', () => {
  const L = (c) => T.oklab(c)[0];
  assert.ok(L(T.shades('#202060', 1, T.DARK_BACKGROUNDS)[0]) > L('#202060'));
  assert.ok(L(T.shades('#ffff00', 1, T.LIGHT_BACKGROUNDS)[0]) < L('#ffff00'));
});

cas('la teinte se garde', () => {
  for (const c of [...EXTREMES, ...AU_HASARD].filter(FAMILLE)) {
    for (const fonds of [T.DARK_BACKGROUNDS, T.LIGHT_BACKGROUNDS]) {
      const x = T.shades(c, 1, fonds)[0];
      if (!FAMILLE(x)) continue;
      const d = Math.abs(((T.tintOk(x) - T.tintOk(c)) + 540) % 360 - 180);
      assert.ok(d < 6, `${c} → ${x} : la teinte tourne de ${d.toFixed(1)}°`);
    }
  }
});

cas('les cases du palet ne changent pas (même correction qu’avant)', () => {
  assert.deepEqual(T.SLOT_COLORS.map((c) => T.shades(c, 1, T.DARK_BACKGROUNDS)[0]), T.SLOT_COLORS);
  assert.equal(T.shades('#79afff', 1, T.LIGHT_BACKGROUNDS)[0], '#3a6cb7');
});

// -- the scene of the Network view -------------------------------------------------

cas('la scène : 5:1 sur ses fonds, dans les deux thèmes', () => {
  for (const c of [...EXTREMES, ...AU_HASARD]) {
    const s = T.sceneTint(c, false); const k = T.sceneTint(c, true);
    assert.ok(pire(s, T.DARK_SCENE_BACKGROUNDS) >= T.SCENE_CONTRAST, `${c} → ${s} (sombre)`);
    assert.ok(pire(k, T.LIGHT_SCENE_BACKGROUNDS) >= T.SCENE_CONTRAST, `${c} → ${k} (clair)`);
  }
  assert.equal(T.DARK_SCENE_BACKGROUNDS[0], '#03050b');   // --scene-fond of the dark theme (Sidéral)
});

cas('la scène : variante assombrie en clair, comme le jeton d’une case', () => {
  const L = (c) => T.oklab(c)[0];
  assert.equal(T.sceneTint('#C0FFEE', false), '#c0ffee');
  assert.ok(L(T.sceneTint('#c0ffee', true)) < L('#c0ffee'));
  assert.equal(T.sceneTint('rouge'), null);
});

// -- threads: the hue registry -----------------------------------------------------

const registre = (t, fonds = T.DARK_BACKGROUNDS) => {
  const r = T.createTints((i) => `repli${i}`, fonds);
  r.poser(t);
  return r;
};

cas('dans un fil, la couleur libre du dépôt donne la teinte de ses sessions', () => {
  const r = registre({ slots: { lien: 1 }, colors: { lien: '#c0ffee' } });
  assert.equal(r.couleur('aaa', 'lien'), '#c0ffee');
  const b = r.couleur('bbb', 'lien');
  assert.notEqual(b, '#c0ffee');                          // a shade of the same family
  assert.ok(Math.abs(T.tintOk(b) - T.tintOk('#c0ffee')) < 6);
});

cas('dans un fil, une couleur libre très sombre tient le contraste des deux thèmes', () => {
  for (const fonds of [T.DARK_BACKGROUNDS, T.LIGHT_BACKGROUNDS]) {
    const r = registre({ slots: { lien: 1 }, colors: { lien: '#000000' } }, fonds);
    for (const code of ['a', 'b', 'c']) assert.ok(pire(r.couleur(code, 'lien'), fonds) >= 4.5);
  }
});

cas('retour au palet : sans couleur libre, la case revient', () => {
  const r = registre({ slots: { lien: 1 }, colors: { lien: '#c0ffee' } });
  assert.equal(r.couleur('aaa', 'lien'), '#c0ffee');
  r.poser({ slots: { lien: 1 }, colors: {} });
  assert.equal(r.couleur('aaa', 'lien'), T.SLOT_COLORS[1]);
  r.poser({ slots: { lien: 1 } });                         // an older server: no `couleurs`
  assert.equal(r.couleur('aaa', 'lien'), T.SLOT_COLORS[1]);
});

cas('une couleur libre sans case connue suffit ; un dépôt « aucun » reste en repli', () => {
  const r = registre({ slots: {}, colors: { lien: '#c0ffee', aucun: '#ff0000' } });
  assert.equal(r.couleur('aaa', 'lien'), '#c0ffee');
  assert.equal(r.couleur('bbb', 'aucun'), 'repli0');
});

// -- lists and starting values -----------------------------------------------------

cas('les couleurs libres des dépôts, lues dans la vue Réseau', () => {
  const m = S.repoColors([{ repo: 'a', color_slot: 2, color_hex: '#C0FFEE' },
    { repo: 'a', color_slot: 2, color_hex: '#000000' }, { repo: 'b', color_slot: 1, color_hex: null },
    { repo: 'c', color_slot: 1, color_hex: 'rouge' }, { repo: null, color_hex: '#ffffff' },
    { repo: 'd', color_slot: 1 }]);
  assert.deepEqual([...m], [['a', '#c0ffee']]);
  assert.deepEqual([...S.repoSlots([{ repo: 'a', color_slot: 2, color_hex: '#c0ffee' }])], [['a', 2]]);
});

cas('un départ porte la couleur libre de son dépôt', () => {
  const m = { event: 'left', created_at: 't', event_data: { qui: { name: 'N', color_slot: 2, color_hex: '#C0FFEE' }, raison: 'r' } };
  const d = D.departureOf(m);
  assert.equal(d.slot, 2);
  assert.equal(d.hex, '#c0ffee');
  const c = D.startColor(d.slot, d.hex);
  assert.deepEqual(c, { sombre: T.shades('#c0ffee', 1, T.DARK_BACKGROUNDS)[0], clair: T.shades('#c0ffee', 1, T.LIGHT_BACKGROUNDS)[0] });
  assert.deepEqual(D.startColor(2), D.startColor(2, null));   // without a free color: the slot
  assert.deepEqual(D.startColor(null, '#c0ffee'), c);
  assert.equal(D.startColor(null, null), null);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
