// Pure unit tests: the Network view shows a new repository without reloading.
// network-pure.js imports nothing (neither DOM nor network):
//  1. a rebuild deferred by a drag does not consume the node signature, and the
//     period reframing is not lost;
//  2. the drag comes back to false for sure (end, cancel, loss of focus, guard
//     delay) and warns when it ends;
//  3. a new node outside the frame is spotted (without forced reframing).
//
// COMMAND (from the repository root):
//   node tests/front/reseau-pur.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let R;
try {
  R = await import(fileURLToPath(new URL(dossier + 'network-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// --- 1. decide: rebuild and reframing ---------------------------
const e0 = () => R.rebuildState();
const entree = (o) => ({ signature: 'a', nodesSig: 'n1', glissement: false,
  framed: true, periodChanged: false, ...o });

cas('première lecture : on construit, sans recadrer (rien n\'était cadré)', () => {
  const r = R.decide(e0(), entree({ framed: false }));
  assert.equal(r.reconstruire, true);
  assert.equal(r.recadrer, false);
});

cas('signature inchangée : rien à faire', () => {
  const a = R.decide(e0(), entree({}));
  const b = R.decide(a.etat, entree({}));
  assert.equal(b.reconstruire, false);
  assert.equal(b.recadrer, false);
});

cas('nœud nouveau, pas de glissement : reconstruire et recadrer', () => {
  const a = R.decide(e0(), entree({}));
  const b = R.decide(a.etat, entree({ signature: 'b', nodesSig: 'n1|n2' }));
  assert.equal(b.reconstruire, true);
  assert.equal(b.recadrer, true);
});

cas('glissement : la reconstruction est différée', () => {
  const a = R.decide(e0(), entree({}));
  const b = R.decide(a.etat, entree({ signature: 'b', nodesSig: 'n1|n2', glissement: true }));
  assert.equal(b.reconstruire, false);
  assert.equal(b.recadrer, false);
});

cas('BUG 1 : le différé ne consomme pas nodesSig — le recadrage a lieu après', () => {
  const a = R.decide(e0(), entree({}));
  const b = R.decide(a.etat, entree({ signature: 'b', nodesSig: 'n1|n2', glissement: true }));
  const c = R.decide(b.etat, entree({ signature: 'b', nodesSig: 'n1|n2', glissement: false }));
  assert.equal(c.reconstruire, true);
  assert.equal(c.recadrer, true, 'le nœud nouveau doit déclencher le recadrage');
});

cas('plusieurs lectures pendant le glissement, puis fin : un seul rattrapage', () => {
  let s = R.decide(e0(), entree({})).etat;
  for (let i = 0; i < 4; i++) {
    const r = R.decide(s, entree({ signature: 'b', nodesSig: 'n1|n2', glissement: true }));
    assert.equal(r.reconstruire, false);
    s = r.etat;
  }
  const fin = R.decide(s, entree({ signature: 'b', nodesSig: 'n1|n2' }));
  assert.equal(fin.reconstruire, true);
  assert.equal(fin.recadrer, true);
  const apres = R.decide(fin.etat, entree({ signature: 'b', nodesSig: 'n1|n2' }));
  assert.equal(apres.reconstruire, false);
  assert.equal(apres.recadrer, false);
});

cas('changement de période différé : le recadrage de période n\'est pas perdu', () => {
  const a = R.decide(e0(), entree({}));
  // same set of nodes, but different signature (links), period changed
  const b = R.decide(a.etat, entree({ signature: 'b', glissement: true, periodChanged: true }));
  assert.equal(b.reconstruire, false);
  const c = R.decide(b.etat, entree({ signature: 'b', periodChanged: false }));
  assert.equal(c.reconstruire, true);
  assert.equal(c.recadrer, true);
});

cas('période changée sans changement de signature : pas de reconstruction ni de recadrage', () => {
  const a = R.decide(e0(), entree({}));
  const b = R.decide(a.etat, entree({ periodChanged: true }));
  assert.equal(b.reconstruire, false);
  assert.equal(b.recadrer, false);
  const c = R.decide(b.etat, entree({ signature: 'b' }));
  assert.equal(c.recadrer, false, 'la période d\'avant ne se rejoue pas');
});

cas('decider ne modifie pas l\'état reçu', () => {
  const s = Object.freeze(R.decide(e0(), entree({})).etat);
  R.decide(s, entree({ signature: 'z', glissement: true }));
});

// --- 2. drag: back to false for sure ----------------------------
function horloge() {
  let t = 0; const taches = [];
  return {
    setTimeout: (f, ms) => { const o = { f, a: t + ms, ok: true }; taches.push(o); return o; },
    clearTimeout: (o) => { if (o) o.ok = false; },
    avance(ms) {
      t += ms;
      for (const o of taches) if (o.ok && o.a <= t) { o.ok = false; o.f(); }
    },
  };
}
const suivi = (garde = 5000) => {
  const h = horloge(); const fins = [];
  const g = R.createSwipe({ garde, minuterie: h, surFin: () => fins.push(1) });
  return { h, g, fins };
};

cas('au repos : pas de glissement', () => {
  const { g } = suivi();
  assert.equal(g.actif(), false);
});

cas('debut puis fin : retour à faux et surFin appelé une fois', () => {
  const { g, fins } = suivi();
  g.debut(); assert.equal(g.actif(), true);
  g.fin(); assert.equal(g.actif(), false);
  assert.equal(fins.length, 1);
});

cas('fin sans début : sans effet, sans surFin', () => {
  const { g, fins } = suivi();
  g.fin();
  assert.equal(fins.length, 0);
});

cas('fin manquée (ni pointerup ni cancel) : le délai de garde rend la main', () => {
  const { g, h, fins } = suivi(5000);
  g.debut();
  h.avance(4999); assert.equal(g.actif(), true);
  h.avance(2); assert.equal(g.actif(), false);
  assert.equal(fins.length, 1);
});

cas('glissement continu : chaque mouvement repousse la garde', () => {
  const { g, h } = suivi(5000);
  g.debut();
  for (let i = 0; i < 4; i++) { h.avance(3000); g.debut(); }
  assert.equal(g.actif(), true, 'toujours en train de glisser après 12 s de mouvements');
  h.avance(5001);
  assert.equal(g.actif(), false);
});

cas('fin annule la garde : pas de second surFin', () => {
  const { g, h, fins } = suivi(5000);
  g.debut(); g.fin(); h.avance(10000);
  assert.equal(fins.length, 1);
});

cas('abandon (blur) : même effet qu\'une fin', () => {
  const { g, fins } = suivi();
  g.debut(); g.fin('blur');
  assert.equal(g.actif(), false);
  assert.equal(fins.length, 1);
});

cas('un surFin qui lève ne laisse pas le glissement actif', () => {
  const h = horloge();
  const g = R.createSwipe({ garde: 100, minuterie: h, surFin: () => { throw new Error('x'); } });
  g.debut();
  assert.throws(() => g.fin());
  assert.equal(g.actif(), false);
});

cas('recommencer après une fin : une nouvelle garde repart', () => {
  const { g, h, fins } = suivi(1000);
  g.debut(); g.fin();
  g.debut(); h.avance(1001);
  assert.equal(g.actif(), false);
  assert.equal(fins.length, 2);
});

// --- 3. new node outside the frame ---------------------------------------
cas('idsNouveaux : ce qui est dans actuels et pas dans anciens', () => {
  assert.deepEqual([...R.newIds(new Set(['a', 'b']), ['b', 'c', 'd'])].sort(), ['c', 'd']);
  assert.deepEqual([...R.newIds(new Set(), ['a'])], ['a']);
  assert.deepEqual([...R.newIds(new Set(['a']), ['a'])], []);
});

cas('horsDuCadre : dans le carré [-1,1] = visible', () => {
  assert.equal(R.outOfFrame([{ x: 0, y: 0, z: 0.5 }]), false);
  assert.equal(R.outOfFrame([{ x: 0.99, y: -0.99, z: 0.5 }]), false);
});

cas('horsDuCadre : au-delà d\'un bord = hors', () => {
  assert.equal(R.outOfFrame([{ x: 1.2, y: 0, z: 0.5 }]), true);
  assert.equal(R.outOfFrame([{ x: 0, y: -1.01, z: 0.5 }]), true);
});

cas('horsDuCadre : derrière la caméra (z > 1) = hors, même si x,y semblent dedans', () => {
  assert.equal(R.outOfFrame([{ x: 0, y: 0, z: 1.3 }]), true);
});

cas('horsDuCadre : la marge resserre le cadre', () => {
  assert.equal(R.outOfFrame([{ x: 0.95, y: 0, z: 0.5 }], 0.1), true);
  assert.equal(R.outOfFrame([{ x: 0.85, y: 0, z: 0.5 }], 0.1), false);
});

cas('horsDuCadre : un seul point hors suffit ; vide ou non fini = pas de signal', () => {
  assert.equal(R.outOfFrame([{ x: 0, y: 0, z: 0 }, { x: 3, y: 0, z: 0 }]), true);
  assert.equal(R.outOfFrame([]), false);
  assert.equal(R.outOfFrame([{ x: NaN, y: 0, z: 0 }]), false);
});


// --- arriving on the view only replays the last seconds ---

cas('lecture : la première lecture ne demande que la fenêtre de reprise', () => {
  const s = R.createReading();
  const l = R.prepareReading(s, 1000);
  assert.deepEqual(l.params, [`since_s=${R.RESUME_S}`]);
  assert.equal(l.reprise, true);
  assert.equal(R.RESUME_S, 5);
});

cas('lecture : une fois suivie, les curseurs servent et plus de fenêtre', () => {
  const s = R.createReading();
  R.prepareReading(s, 1000);
  R.recordReading(s, { last_id: 42, delivered_at: '2026-10-09T18:00:00.1Z' }, 1100);
  const l = R.prepareReading(s, 3100);
  assert.equal(l.reprise, false);
  assert.deepEqual(l.params, ['after=42', 'delivered_after=2026-10-09T18%3A00%3A00.1Z']);
});

cas('lecture : un silence plus long que le seuil (onglet autre, page cachée) repart à froid', () => {
  const s = R.createReading();
  R.recordReading(s, { last_id: 42, delivered_at: 'x' }, 1000);
  const l = R.prepareReading(s, 1000 + R.MAX_SILENCE_MS + 1);
  assert.equal(l.reprise, true);
  assert.deepEqual(l.params, [`since_s=${R.RESUME_S}`]);
});

cas('lecture : au seuil exact, le suivi continue', () => {
  const s = R.createReading();
  R.recordReading(s, { last_id: 7, delivered_at: null }, 1000);
  const l = R.prepareReading(s, 1000 + R.MAX_SILENCE_MS);
  assert.equal(l.reprise, false);
  assert.deepEqual(l.params, ['after=7']);
});

cas('lecture : une lecture ratée ne fait pas avancer les curseurs', () => {
  const s = R.createReading();
  R.recordReading(s, { last_id: 5, delivered_at: 'a' }, 1000);
  R.prepareReading(s, 3000);  // failure: no noterLecture
  assert.deepEqual(R.prepareReading(s, 5000).params, ['after=5', 'delivered_after=a']);
});

cas('baseDepart : juste avant le premier message rejoué, sinon le dernier id', () => {
  assert.equal(R.startBase({ last_id: 90, items: [{ id: 80 }, { id: 85 }] }), 79);
  assert.equal(R.startBase({ last_id: 90, items: [] }), 90);
});

console.log(`${n - echecs}/${n} cas passés`);
if (echecs) process.exit(1);
