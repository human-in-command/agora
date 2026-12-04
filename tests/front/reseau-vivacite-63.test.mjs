// a single liveliness rule for the diamond of a thread and its lines. V =
// max(recency, heat); the states are its tiers, the lines take their hue.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

const MIN = 60000, TAU = 20;
const NOW = Date.parse('2026-10-20T13:43:00Z');
// The 3 h window: 36 slots of 5 min.
const W3 = { since: new Date(NOW - 180 * MIN).toISOString(), bucket_min: 5, buckets: 36 };
/** The 3 h series of messages at the given ages (minutes). */
function serie(ages) {
  const s = new Array(36).fill(0);
  for (const a of ages) s[Math.min(35, Math.floor((180 - a) / 5))] += 1;
  return s;
}
/** A live thread: its liveliness, its state, the hue of its lines. */
function fil(ages) {
  const s = serie(ages);
  const derniere = ages.length ? Math.min(...ages) : null;
  const chaleur = R.liveHeat(s, W3, NOW, TAU, {});
  const rec = R.recency(derniere, 10, 60);
  const V = R.liveliness(rec, chaleur);
  return { chaleur, rec, V, etat: R.livelinessState(V), trait: R.strokeTint(V, null) };
}
/** `k` messages spread evenly from `de` to `a` minutes. */
const rafale = (k, de, a) => Array.from({ length: k }, (_, i) => de + ((a - de) * i) / (k - 1));

cas('67 messages dans l’heure, le dernier il y a 16 min — actif, traits vifs', () => {
  const f = fil(rafale(67, 16, 76));
  // what was happening: recency alone (the age of the last one) put it in pause
  assert.equal(R.livelinessState(f.rec), 'pause');
  assert.ok(f.chaleur > 0.9, `chaleur ${f.chaleur}`);
  assert.equal(f.etat, 'actif');
  assert.equal(R.livelinessState(f.trait), f.etat, 'le trait et le losange au même palier');
});

cas('une rafale finie depuis 70 min : la récence est nulle, la chaleur seule la tient, au même palier', () => {
  const f = fil(rafale(67, 70, 130));
  assert.equal(f.rec, 0);
  assert.equal(f.V, f.chaleur);
  assert.equal(f.etat, 'pause', `V ${f.V}`);
  assert.equal(f.trait, f.V);
  // one hour later, it has gone out
  const g = fil(rafale(67, 130, 175));
  assert.equal(g.etat, 'eteint', `V ${g.V}`);
});

cas('un seul message frais : actif, et ses traits aussi vifs que son losange', () => {
  const f = fil([1]);
  assert.ok(f.chaleur < 0.4, `chaleur ${f.chaleur}`);   // the former line, almost cold
  assert.ok(f.rec > 0.9);
  assert.equal(f.etat, 'actif');
  assert.equal(f.trait, f.V);
  assert.equal(R.livelinessState(f.trait), 'actif');
});

cas('un fil éteint : un message il y a 2 h 30, ou aucun', () => {
  const f = fil([150]);
  assert.equal(f.rec, 0);
  assert.ok(f.V < R.LIVELINESS.pause, `V ${f.V}`);
  assert.equal(f.etat, 'eteint');
  const muet = fil([]);
  assert.equal(muet.V, 0);
  assert.equal(muet.etat, 'eteint');
});

cas('la récence : 1 au dernier message, le palier actif à 10 min, 0 à 60 min, monotone', () => {
  assert.equal(R.recency(0), 1);
  assert.ok(Math.abs(R.recency(10, 10, 60) - R.LIVELINESS.actif) < 1e-12);
  assert.equal(R.recency(60, 10, 60), 0);
  assert.equal(R.recency(90, 10, 60), 0);
  assert.equal(R.recency(null), 0);
  assert.equal(R.recency(-3), 1, 'une horloge en avance ne dépasse pas 1');
  let avant = 2;
  for (let a = 0; a <= 61; a += 0.5) {
    const r = R.recency(a, 10, 60);
    assert.ok(r <= avant && r >= 0 && r <= 1, `à ${a} min : ${r}`);
    avant = r;
  }
});

cas('un fil d’un seul message : actif jusqu’à 10 min comme avant, en pause ensuite, éteint vers 45 min', () => {
  assert.equal(fil([10]).etat, 'actif');
  assert.equal(fil([11]).etat, 'pause');
  assert.equal(fil([30]).etat, 'pause');
  assert.equal(fil([46]).etat, 'eteint');
});

cas('l’âge des paliers (légende) : celui où la récence seule les passe', () => {
  for (const [act, idle] of [[10, 60], [5, 30], [15, 120]]) {
    for (const seuil of [R.LIVELINESS.actif, R.LIVELINESS.pause, 0.9, 0.4]) {
      const a = R.tierAge(seuil, act, idle);
      assert.ok(Math.abs(R.recency(a, act, idle) - seuil) < 1e-12, `${act}/${idle} palier ${seuil} : ${a}`);
    }
  }
  assert.equal(R.tierAge(R.LIVELINESS.actif, 10, 60), 10);
  assert.equal(Math.round(R.tierAge(R.LIVELINESS.pause, 10, 60)), 45);
});

cas('les paliers : actif à partir de 0,66, en pause à partir de 0,2', () => {
  assert.equal(R.livelinessState(1), 'actif');
  assert.equal(R.livelinessState(0.66), 'actif');
  assert.equal(R.livelinessState(0.65), 'pause');
  assert.equal(R.livelinessState(0.2), 'pause');
  assert.equal(R.livelinessState(0.19), 'eteint');
  assert.equal(R.livelinessState(0), 'eteint');
});

cas('la vivacité : le plus fort des deux, bornée à [0, 1]', () => {
  assert.equal(R.liveliness(0.3, 0.8), 0.8);
  assert.equal(R.liveliness(0.9, 0.1), 0.9);
  assert.equal(R.liveliness(null, undefined), 0);
  assert.equal(R.liveliness(1.4, 0), 1);
  assert.equal(R.liveliness(NaN, 0.5), 0.5, 'une mesure absente ne compte pas');
});

cas('en rejeu, un trait qui porte sa série garde sa chaleur, plafonnée par la vivacité du fil', () => {
  assert.equal(R.strokeTint(0.4, 0.9), 0.4);
  assert.equal(R.strokeTint(0.8, 0.1), 0.1);
  assert.equal(R.strokeTint(0.5, null), 0.5);
  assert.equal(R.strokeTint(0.5, undefined), 0.5);
  // never brighter than its diamond
  for (const V of [0, 0.15, 0.3, 0.7, 1]) {
    for (const p of [0, 0.5, 1]) assert.ok(R.strokeTint(V, p) <= V);
  }
});

cas('la récence en rejeu : l’âge de la dernière tranche parlée jusqu’à la coupe', () => {
  const s = new Array(36).fill(0); s[10] = 3; s[20] = 1;
  assert.equal(R.recencyAt(s, 20, 5, 10, 60), 1);
  assert.ok(Math.abs(R.recencyAt(s, 22, 5, 10, 60) - R.LIVELINESS.actif) < 1e-12);   // 10 min
  assert.equal(R.recencyAt(s, 32, 5, 10, 60), 0);                                  // 60 min
  assert.equal(R.recencyAt(s, 15, 5, 10, 60), R.recency(25, 10, 60));
  assert.equal(R.recencyAt(s, 5, 5, 10, 60), 0, 'pas encore parlé');
  assert.equal(R.recencyAt(null, 5, 5), 0);
  assert.equal(R.recencyAt(s, null, 5), 0);
});

cas('le losange : éclat et remplissage continus en V, mêmes bornes qu’avant aux deux bouts', () => {
  const plein = R.threadDressing(1), noir = R.threadDressing(0);
  assert.deepEqual(plein, { etat: 'actif', opE: 1, opF: 0.16 });
  assert.deepEqual(noir, { etat: 'eteint', opE: 0.7, opF: 0 });
  assert.equal(R.threadDressing(0.1).opF, 0, 'éteint : aucun remplissage');
  let e = 0, f = 0;
  for (let v = 0; v <= 1.0001; v += 0.05) {
    const x = R.threadDressing(v);
    assert.equal(x.etat, R.livelinessState(Math.min(1, v)));
    assert.ok(x.opE >= e && x.opF >= f, `V ${v}`);
    e = x.opE; f = x.opF;
  }
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
