// Pure unit tests: the hue of a session in a thread is that of its repository in the
// Network view (tints-pure.js: no import, neither DOM nor network) — shades between
// sessions of the same repository, handoff = shade of the handed-off session, contrast
// on the CSS backgrounds.
//
// COMMAND (from the repository root):
//   node tests/front/teintes.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let T;
try {
  T = await import(fileURLToPath(new URL(dossier + 'tints-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const repli = (i) => `repli${i}`;
const teintes = (cases, releves) => {
  const t = T.createTints(repli);
  t.poser({ slots: cases || {}, takeovers: releves || {} });
  return t;
};

cas('palette : quatorze cases comme la vue Réseau, les six premières inchangées', () => {
  assert.equal(T.SLOT_COLORS.length, 14);
  assert.deepEqual(T.SLOT_COLORS.slice(0, 6), ['#79afff', '#fc8c45', '#1acaa4', '#c194ff', '#18c1e8', '#fa7fb3']);
});

cas('la première session d’un dépôt a la teinte de sa case (contraste déjà tenu)', () => {
  const t = teintes({ lien: 1 });
  assert.equal(t.couleur('aaa', 'lien'), '#fc8c45');
});

cas('même dépôt, même session : même teinte à chaque appel', () => {
  const t = teintes({ lien: 1 });
  assert.equal(t.couleur('aaa', 'lien'), t.couleur('aaa', 'lien'));
});

cas('deux dépôts : leurs deux cases', () => {
  const t = teintes({ lien: 1, forge: 4 });
  assert.equal(t.couleur('a', 'lien'), '#fc8c45');
  assert.equal(t.couleur('b', 'forge'), '#18c1e8');
});

cas('plusieurs sessions d’un dépôt : nuances toutes distinctes, même famille de teinte', () => {
  const t = teintes({ lien: 4 });
  const cols = ['a', 'b', 'c', 'd', 'e'].map((c) => t.couleur(c, 'lien'));
  assert.equal(new Set(cols).size, 5);
  assert.equal(cols[0], '#18c1e8');
  const teinte0 = T.tintOk(cols[0]);
  for (const c of cols) assert.ok(Math.abs(T.tintOk(c) - teinte0) < 6, `${c} sort de la famille`);
});

cas('les nuances de deux sessions voisines sont séparables (dE OKLab ≥ 0,04)', () => {
  const t = teintes({ lien: 2 });
  const cols = ['a', 'b', 'c', 'd'].map((c) => t.couleur(c, 'lien'));
  for (let i = 0; i < cols.length; i += 1) {
    for (let j = i + 1; j < cols.length; j += 1) {
      assert.ok(T.gap(cols[i], cols[j]) >= 0.04, `${cols[i]} / ${cols[j]}`);
    }
  }
});

cas('contraste ≥ 4,5:1 sur les trois fonds, pour toutes les cases et douze nuances', () => {
  for (let slot = 0; slot < T.SLOT_COLORS.length; slot += 1) {
    const t = teintes({ r: slot });
    for (let k = 0; k < 12; k += 1) {
      const c = t.couleur(`s${k}`, 'r');
      for (const fond of T.BACKGROUNDS) {
        assert.ok(T.contrast(c, fond) >= 4.5 - 1e-9, `case ${slot} nuance ${k} ${c} sur ${fond}`);
      }
    }
  }
});

cas('une base sous 4,5:1 est éclaircie au minimum, sa teinte reste', () => {
  // the pink of the former palette: under 4.5:1 on the dark backgrounds
  const [c] = T.shades('#d6456b', 1);
  assert.notEqual(c, '#d6456b');
  for (const fond of T.BACKGROUNDS) assert.ok(T.contrast(c, fond) >= 4.5 - 1e-9, `${c} sur ${fond}`);
  assert.ok(Math.abs(T.tintOk(c) - T.tintOk('#d6456b')) < 6);
});

cas('relève : exactement la teinte de la session relayée, sans nouvelle nuance', () => {
  const t = teintes({ lien: 3 }, { rel: { de: 'ancienne', repo: 'lien' } });
  const a = t.couleur('ancienne', 'lien');
  const autre = t.couleur('voisine', 'lien');
  const r = t.couleur('rel', 'lien');
  assert.equal(r, a);
  assert.notEqual(autre, a);
  // the next one does not skip a shade: the handoff did not take one
  const t2 = teintes({ lien: 3 }, {});
  t2.couleur('ancienne', 'lien'); t2.couleur('voisine', 'lien');
  assert.equal(t.couleur('troisieme', 'lien'), t2.couleur('troisieme', 'lien'));
});

cas('relève vue avant la relayée : la relayée reste à la même nuance', () => {
  const t = teintes({ lien: 3 }, { rel: { de: 'ancienne', repo: 'lien' } });
  const r = t.couleur('rel', 'lien');
  assert.equal(t.couleur('ancienne', 'lien'), r);
});

cas('chaîne de relais A ← B ← C : C a la teinte de A', () => {
  const t = teintes({ lien: 0 }, { b: { de: 'a', repo: 'lien' }, c: { de: 'b', repo: 'lien' } });
  t.couleur('x', 'lien');
  assert.equal(t.couleur('c', 'lien'), t.couleur('a', 'lien'));
});

cas('relève dont la relayée est dans un autre dépôt : elle prend la teinte de la relayée', () => {
  const t = teintes({ a: 0, b: 2 }, { rel: { de: 'vieille', repo: 'a' } });
  assert.equal(t.couleur('rel', 'b'), t.couleur('vieille', 'a'));
});

cas('cycle de liens : ni boucle ni exception', () => {
  const t = teintes({ lien: 0 }, { a: { de: 'b', repo: 'lien' }, b: { de: 'a', repo: 'lien' } });
  assert.equal(typeof t.couleur('a', 'lien'), 'string');
});

cas('sans dépôt, dépôt « aucun », dépôt sans case : comportement d’avant (repli par ordre)', () => {
  const t = teintes({ lien: 1 });
  assert.equal(t.couleur('p', null), 'repli0');
  assert.equal(t.couleur('q', 'aucun'), 'repli1');
  assert.equal(t.couleur('r', 'inconnu'), 'repli2');
  assert.equal(t.couleur('p', null), 'repli0');
});

cas('le repli ne consomme pas de nuance de dépôt, ni l’inverse', () => {
  const t = teintes({ lien: 1 });
  t.couleur('p', null);
  assert.equal(t.couleur('a', 'lien'), '#fc8c45');
  assert.equal(t.couleur('q', null), 'repli1');
});

cas('poser sans champ (serveur d’avant) : tout en repli', () => {
  const t = T.createTints(repli);
  t.poser(undefined);
  assert.equal(t.couleur('a', 'lien'), 'repli0');
});

cas('poser remet à zéro (changement de fil)', () => {
  const t = teintes({ lien: 1 });
  t.couleur('a', 'lien'); t.couleur('b', 'lien');
  t.poser({ slots: { lien: 1 }, takeovers: {} });
  assert.equal(t.couleur('b', 'lien'), '#fc8c45');
});

cas('case au-delà du palet : modulo, comme la vue Réseau', () => {
  const t = teintes({ r: 15 });
  assert.equal(t.couleur('a', 'r'), t.couleur('a', 'r'));
  assert.equal(T.slotBase(15), T.SLOT_COLORS[1]);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
