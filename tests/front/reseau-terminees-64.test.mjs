// an ended session no longer appears live; in replay, as long as it was alive at the
// replayed instant. A thread that keeps nobody there leaves with it; the
// disappearance moves nobody.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

const MIN = 60000;
const SINCE = '2026-10-20T10:00:00.000000Z';
const t0 = Date.parse('2026-10-20T10:00:00Z');
const iso = (minutes) => new Date(t0 + minutes * MIN).toISOString().replace('Z', '000Z');

const sess = (code, state, debut, fin, extra = {}) => ({ code, state, started_at: iso(debut),
  ended_at: fin === null ? null : iso(fin), messages: 1, repo: 'depot', ...extra });

/** 3 h, 5 min slots. a: listening; b: unreachable; x: ended at 60 min (born at 0);
 *  y: ended at 150 min (born at 90); z: ended at 30 min (born at 0).
 *  Thread 1: a and x. Thread 2: x alone. Thread 3: y alone, Clara wrote there.
 *  Thread 4: z, and y as mute member. Thread 5: b alone. */
function fenetre() {
  return {
    h: 3, since: SINCE, bucket_min: 5, buckets: 36,
    sessions: [sess('a', 'ecoute', 0, null), sess('b', 'injoignable', 0, null),
      sess('x', 'ended', 0, 60), sess('y', 'ended', 90, 150), sess('z', 'ended', 0, 30)],
    threads: [
      { id: 1, sessions: [{ code: 'a', messages: 2 }, { code: 'x', messages: 1 }], members: [], humans: [] },
      { id: 2, sessions: [{ code: 'x', messages: 3 }], members: [], humans: [] },
      { id: 3, sessions: [{ code: 'y', messages: 1 }], members: [], humans: [{ handle: 'clara@agora', messages: 1 }] },
      { id: 4, sessions: [{ code: 'z', messages: 1 }], members: ['y'], humans: [] },
      { id: 5, sessions: [{ code: 'b', messages: 1 }], members: [], humans: [] },
    ],
    humans: [{ handle: 'clara@agora', threads: [{ thread_id: 3, messages: 1 }] }],
  };
}
const codes = (w) => w.sessions.map((s) => s.code).sort().join(',');
const ids = (w) => w.threads.map((t) => t.id).join(',');

cas('au direct, les terminées et leurs traits sortent ; les injoignables restent', () => {
  const r = R.withoutTerminated(fenetre());
  assert.equal(codes(r), 'a,b');
  const f1 = r.threads.find((t) => t.id === 1);
  assert.deepEqual(f1.sessions.map((p) => p.code), ['a']);
  assert.ok(r.threads.some((t) => t.id === 5), 'le fil de l’injoignable reste');
});

cas('au direct, un fil sans plus personne de visible part ; un humain le garde', () => {
  const r = R.withoutTerminated(fenetre());
  assert.equal(ids(r), '1,3,5');
  const f3 = r.threads.find((t) => t.id === 3);
  assert.deepEqual(f3.sessions, []);
  assert.deepEqual(r.humans[0].threads.map((p) => p.thread_id), [3]);
});

cas('un membre muet terminé ne retient pas son fil', () => {
  const r = R.withoutTerminated(fenetre());
  assert.ok(!r.threads.some((t) => t.id === 4));
});

cas('la fenêtre d’origine n’est pas modifiée ; sans terminée, elle revient telle quelle', () => {
  const w = fenetre();
  const avant = JSON.stringify(w);
  R.withoutTerminated(w);
  assert.equal(JSON.stringify(w), avant);
  const vivantes = { ...w, sessions: w.sessions.filter((s) => s.state !== 'ended') };
  assert.equal(R.withoutTerminated(vivantes), vivantes);
  assert.equal(R.withoutTerminated(null), null);
});

cas('en rejeu, une terminée reste tant qu’elle vivait à la tranche rejouée', () => {
  const w = fenetre();
  // slot 4: 20 to 25 min — x and z were alive, y not born yet
  let r = R.withoutTerminated(w, R.replaySlice(w, 4));
  assert.equal(codes(r), 'a,b,x,z');
  assert.equal(ids(r), '1,2,3,4,5');
  assert.deepEqual(r.threads.find((t) => t.id === 4).members, [], 'y, pas encore née, n’y est pas membre');
  // slot 20: 100 to 105 min — only y is still alive among the ended ones
  r = R.withoutTerminated(w, R.replaySlice(w, 20));
  assert.equal(codes(r), 'a,b,y');
  assert.equal(ids(r), '1,3,4,5');
  // slot 11: 55 to 60 min — x ends within the slot, it is still there
  r = R.withoutTerminated(w, R.replaySlice(w, 11));
  assert.ok(codes(r).includes('x'));
  // slot 12: 60 to 65 min — x is over
  r = R.withoutTerminated(w, R.replaySlice(w, 12));
  assert.ok(!codes(r).includes('x'));
});

cas('en rejeu, une terminée sans dates (ancien serveur) reste, comme avant', () => {
  const w = fenetre();
  w.sessions[2] = { code: 'x', state: 'ended', messages: 1 };
  const r = R.withoutTerminated(w, R.replaySlice(w, 30));
  assert.ok(codes(r).includes('x'));
  assert.ok(!codes(R.withoutTerminated(w)).includes('x'), 'au direct, elle part');
});

cas('la tranche rejouée en instants ; null au direct', () => {
  const w = fenetre();
  assert.deepEqual(R.replaySlice(w, 3), { debutMs: t0 + 15 * MIN, finMs: t0 + 20 * MIN });
  assert.equal(R.replaySlice(w, null), null);
  assert.equal(R.replaySlice(null, 2), null);
});

cas('sur 7 j, plus de boule « N terminées » au direct', () => {
  const w7 = { ...fenetre(), h: 168, bucket_min: 240, buckets: 42,
    since: '2026-10-13T12:00:00.000000Z', counts: { threads: 5 } };
  const avant = R.shrinkWindow(w7);
  assert.ok(avant.sessions.some((s) => s.agrege), 'avant : une boule de 3 terminées');
  const r = R.shrinkWindow(R.withoutTerminated(w7));
  assert.ok(!r.sessions.some((s) => s.agrege || s.state === 'ended'));
  assert.equal(codes(r), 'a,b');
});

cas('la disparition ne fait bouger personne (planArrivee)', () => {
  const w = fenetre();
  // the previous scene, replayed at slot 4: everyone, placed
  const avant = R.withoutTerminated(w, R.replaySlice(w, 4));
  const graphe = (f) => {
    const noeuds = [...f.sessions.map((s) => ({ id: s.code, depot: 'depot' })),
      ...f.threads.map((t) => ({ id: 't:' + t.id, fil: true })), ...f.humans.map((x) => ({ id: x.handle }))];
    const liens = [];
    for (const t of f.threads) {
      for (const p of t.sessions) liens.push({ a: p.code, b: 't:' + t.id, cle: `t${t.id}|${p.code}` });
      for (const c of t.members) liens.push({ a: c, b: 't:' + t.id, cle: `t${t.id}|${c}` });
      for (const x of t.humans) liens.push({ a: x.handle, b: 't:' + t.id, cle: `t${t.id}|${x.handle}` });
    }
    return { noeuds, liens };
  };
  const g0 = graphe(avant);
  const pos = new Map(g0.noeuds.map((m, i) => [m.id, { x: 10 * i, y: 5 * (i % 3), z: 0 }]));
  // back to live: x and z leave, with thread 2 and thread 4
  const g1 = graphe(R.withoutTerminated(w));
  const noeuds = g1.noeuds.map((m) => ({ ...m, ...pos.get(m.id), epingle: false }));
  const { mobiles, positions } = R.arrivalPlan(noeuds, g1.liens, {
    connus: new Set(g0.noeuds.map((m) => m.id)), liensConnus: new Set(g0.liens.map((l) => l.cle)) });
  assert.equal(mobiles.size, 0, [...mobiles].join(','));
  assert.equal(positions.size, 0);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
