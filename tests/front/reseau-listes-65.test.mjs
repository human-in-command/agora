// the Sessions drawer and "Qui travaille" no longer show ended sessions by default
// (the human: "Yes, everywhere"); a discreet filter brings them back; in replay, the
// existing rule holds for the lists — an ended session alive at the replayed instant
// stays visible.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

const MIN = 60000;
const t0 = Date.parse('2026-10-20T10:00:00Z');
const iso = (minutes) => new Date(t0 + minutes * MIN).toISOString().replace('Z', '000Z');

const sess = (code, state, debut, fin) => ({ code, state, started_at: iso(debut),
  ended_at: fin === null ? null : iso(fin), messages: 1 });

/** a: listening; b: unreachable; x: ended at 60 min (born at 0);
 *  y: ended at 150 min (born at 90). */
function fenetre() {
  return {
    h: 3, since: iso(0), bucket_min: 5, buckets: 36,
    sessions: [sess('a', 'ecoute', 0, null), sess('b', 'injoignable', 0, null),
      sess('x', 'ended', 0, 60), sess('y', 'ended', 90, 150)],
  };
}
const codes = (r) => r.sessions.map((s) => s.code).sort().join(',');

cas('par défaut, les terminées ne figurent plus ; les injoignables restent', () => {
  const r = R.listedSessions(fenetre());
  assert.equal(codes(r), 'a,b');
  assert.equal(r.cachees, 2);
});

cas('le filtre (tout) les rend toutes ; plus rien de caché', () => {
  const r = R.listedSessions(fenetre(), null, true);
  assert.equal(codes(r), 'a,b,x,y');
  assert.equal(r.cachees, 0);
});

cas('en rejeu, une terminée reste tant qu’elle vivait à la tranche rejouée', () => {
  const w = fenetre();
  // slot 10: 50 to 55 min — x still alive, y not born yet
  let r = R.listedSessions(w, R.replaySlice(w, 10));
  assert.equal(codes(r), 'a,b,x');
  assert.equal(r.cachees, 1, 'y seule est cachée');
  // slot 25: 125 to 130 min — y still alive, x is over
  r = R.listedSessions(w, R.replaySlice(w, 25));
  assert.equal(codes(r), 'a,b,y');
  assert.equal(r.cachees, 1, 'x seule est cachée');
  // the filter overrides the replay rule
  r = R.listedSessions(w, R.replaySlice(w, 25), true);
  assert.equal(codes(r), 'a,b,x,y');
});

cas('en rejeu, une terminée sans dates (ancien serveur) reste, comme avant', () => {
  const w = fenetre();
  w.sessions[2] = { code: 'x', state: 'ended', messages: 1 };
  const r = R.listedSessions(w, R.replaySlice(w, 30));
  assert.ok(codes(r).includes('x'));
  assert.ok(!codes(R.listedSessions(w)).includes('x'), 'au direct, elle est cachée');
});

cas('la fenêtre n’est pas modifiée ; sans fenêtre, une liste vide', () => {
  const w = fenetre();
  const avant = JSON.stringify(w);
  R.listedSessions(w, R.replaySlice(w, 10));
  assert.equal(JSON.stringify(w), avant);
  const vide = R.listedSessions(null);
  assert.deepEqual(vide, { sessions: [], cachees: 0 });
  const r = R.listedSessions({ sessions: [] });
  assert.deepEqual(r, { sessions: [], cachees: 0 });
});

cas('sans terminée, la liste revient telle quelle et rien n’est caché', () => {
  const w = fenetre();
  const vivantes = { ...w, sessions: w.sessions.slice(0, 2) };
  const r = R.listedSessions(vivantes);
  assert.equal(r.sessions, vivantes.sessions, 'le tableau du serveur, sans copie');
  assert.equal(r.cachees, 0);
});

// the grids no longer return `since` — the replay of ended sessions had gone out on
// 3 h, 24 h and 7 d.
cas('la tranche rejouée se calcule aussi sans since, sur la grille', () => {
  const grille = { h: 24, bucket_min: 60, buckets: 24 };
  const mtn = t0 + 37 * MIN; // 10:37, in the middle of a slot
  const since = Math.floor(mtn / (60 * MIN)) * 60 * MIN - 23 * 60 * MIN;
  assert.deepEqual(R.replaySlice(grille, 0, mtn), { debutMs: since, finMs: since + 60 * MIN });
  assert.deepEqual(R.replaySlice(grille, 23, mtn),
    { debutMs: since + 23 * 60 * MIN, finMs: since + 24 * 60 * MIN });
  // without a clock, the grid is unreadable: null (like a live one)
  assert.equal(R.replaySlice(grille, 4), null);
});

cas('avec since (30 j, depuis toujours), la tranche reste celle du serveur', () => {
  const w = fenetre();
  assert.deepEqual(R.replaySlice(w, 3), { debutMs: t0 + 15 * MIN, finMs: t0 + 20 * MIN });
  assert.deepEqual(R.replaySlice(w, 3, t0 + 999), { debutMs: t0 + 15 * MIN, finMs: t0 + 20 * MIN });
  assert.equal(R.replaySlice(w, null), null);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
