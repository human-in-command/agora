// Pure unit tests (fixes from a study): the Network view over long periods — bounded
// separation of repositories, aggregation of ended sessions and threads (7 d and
// more), live heat coherent with 3 h, size scale without the human, reserved
// permanent labels, timeline drawn from the total series.
//
// COMMAND (from the repository root):
//   node tests/front/reseau-periodes-696.test.mjs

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

// -- 1. the separation of repositories ----------------------------------------

const noeud = (x, y, z) => ({ x, y, z, vx: 0, vy: 0, vz: 0 });

/** Center and envelope of a group, like the scene (`enveloppeDepot`): the most
 *  off-center one with its ball, capped at 1.5 × the 3rd quartile, + margin. */
function envelopper(g, rayon = 4, marge = 14) {
  g.cx = g.cy = g.cz = 0;
  for (const p of g.noeuds) { g.cx += p.x; g.cy += p.y; g.cz += p.z; }
  g.cx /= g.noeuds.length; g.cy /= g.noeuds.length; g.cz /= g.noeuds.length;
  const d = g.noeuds.map((p) => Math.hypot(p.x - g.cx, p.y - g.cy, p.z - g.cz) + rayon).sort((a, b) => a - b);
  const q3 = d[Math.min(d.length - 1, Math.floor(d.length * 0.75))];
  g.r = Math.min(d[d.length - 1], q3 * 1.5) + marge;
  return g;
}

cas('séparation : un petit recouvrement entre deux dépôts égaux pousse comme avant (2,5 × recouvrement × alpha)', () => {
  const a = envelopper({ noeuds: [noeud(0, 0, 0), noeud(2, 0, 0)] });
  const b = envelopper({ noeuds: [noeud(52, 0, 0), noeud(54, 0, 0)] });
  const rec = a.r + b.r + R.REPOS_SEPARATION.ecart - 52;
  assert.ok(rec > 0 && rec < R.REPOS_SEPARATION.plafond, `recouvrement de test : ${rec}`);
  R.separateRepos([a, b], 0.5);
  const attendu = rec * 2.5 * 0.5;           // along the axis, a moves back toward -x
  for (const p of a.noeuds) assert.ok(Math.abs(p.vx + attendu) < 1e-9, `${p.vx} au lieu de ${-attendu}`);
  for (const p of b.noeuds) assert.ok(Math.abs(p.vx - attendu) < 1e-9);
});

cas('séparation : la poussée d’un dépôt est plafonnée, quel que soit le recouvrement ou le nombre de voisins', () => {
  const gs = [];
  for (let i = 0; i < 6; i++) {
    gs.push(envelopper({ noeuds: Array.from({ length: 5 }, (_, k) => noeud(i * 3 + k * 50, k * 40, 0)) }));
  }
  const alpha = 1;
  R.separateRepos(gs, alpha);
  const max = R.REPOS_SEPARATION.plafond * R.REPOS_SEPARATION.k * alpha;
  for (const g of gs) for (const p of g.noeuds) {
    assert.ok(Math.hypot(p.vx, p.vy, p.vz) <= max + 1e-9, `vitesse ${Math.hypot(p.vx, p.vy, p.vz)} > ${max}`);
  }
});

cas('séparation : le plus petit dépôt recule davantage (divisé par la taille du groupe)', () => {
  const a = envelopper({ noeuds: [noeud(0, 0, 0)] });
  const b = envelopper({ noeuds: [noeud(30, 0, 0), noeud(32, 2, 0), noeud(32, -2, 0)] });
  R.separateRepos([a, b], 0.3);
  assert.ok(Math.abs(a.noeuds[0].vx) > Math.abs(b.noeuds[0].vx));
});

cas('séparation : 18 dépôts qui se recouvrent tous ne divergent pas (300 pas, enveloppes recalculées)', () => {
  // The cause C1 of the study: feedback between the spread of the nodes and the radius
  // of the envelopes. Here, the force alone (+ the d3 damping, 0.6).
  let graine = 7;
  const alea = () => { graine = (graine * 16807) % 2147483647; return graine / 2147483647 - 0.5; };
  const gs = Array.from({ length: 18 }, () => ({ noeuds: Array.from({ length: 12 },
    () => noeud(alea() * 600, alea() * 600, alea() * 200)) }));
  let alpha = 1;
  for (let i = 0; i < 300; i++) {
    alpha += (0 - alpha) * 0.0228;
    gs.forEach((g) => envelopper(g));
    R.separateRepos(gs, alpha);
    for (const g of gs) for (const p of g.noeuds) {
      p.vx *= 0.6; p.vy *= 0.6; p.vz *= 0.6; p.x += p.vx; p.y += p.vy; p.z += p.vz;
    }
  }
  const d = gs.flatMap((g) => g.noeuds.map((p) => Math.hypot(p.x, p.y, p.z))).sort((a, b) => a - b);
  assert.ok(d[d.length - 1] < 20000, `un nœud est parti à ${Math.round(d[d.length - 1])}`);
});

cas('séparation : active jusqu’à 8 dépôts sur 3 h et 24 h, coupée au-delà et dès 7 j', () => {
  assert.equal(R.separationOn(3, 3), true);
  assert.equal(R.separationOn(8, 24), true);
  assert.equal(R.separationOn(9, 24), false);
  assert.equal(R.separationOn(2, 168), false);
  assert.equal(R.separationOn(2, 720), false);
  assert.equal(R.separationOn(2, 0), false);
});

// -- 2. the aggregation of long periods ---------------------------------------

cas('période longue : 7 j, 30 j et depuis toujours ; pas 3 h ni 24 h', () => {
  assert.equal(R.longPeriod({ h: 3 }), false);
  assert.equal(R.longPeriod({ h: 24 }), false);
  assert.equal(R.longPeriod({ h: 168 }), true);
  assert.equal(R.longPeriod({ h: 720 }), true);
  assert.equal(R.longPeriod({ h: 0 }), true);
  assert.equal(R.longPeriod(null), false);
});

const sess = (code, state, repo, messages, extra = {}) => ({ session_id: Number(code.replace(/\D/g, '')) || 1,
  code, chain: code, agent_handle: `claude@${repo || 'x'}`, role: `role ${code}`, repo, state,
  color_slot: 2, messages, recent: 0, threads: [], handoff_codes: [], ...extra });
const fil = (id, messages, sessions, extra = {}) => ({ id, subject: `fil ${id}`, messages, recent: 0,
  sessions: sessions.map(([code, m]) => ({ code, messages: m, recent: 0, series: [m, 0] })),
  members: [], humans: [], series: [messages, 0], ...extra });

function fenetre7j() {
  return {
    h: 168, buckets: 2, bucket_min: 240,
    counts: { threads: 6, messages: 100 },
    sessions: [
      sess('v1', 'occupee', 'depot/a', 10),
      sess('t1', 'ended', 'depot/a', 20),
      sess('t2', 'ended', 'depot/a', 30),
      sess('t3', 'ended', 'depot/b', 5),
      sess('t4', 'ended', 'depot/b', 1),   // its threads will be cut: it leaves
      sess('t5', 'ended', 'depot/c', 7),   // alone in its repository: kept as is
    ],
    threads: [
      fil(1, 40, [['t1', 20], ['t2', 20]]),
      fil(2, 25, [['t2', 10], ['v1', 5], ['t3', 5]], { members: ['t1'] }),
      fil(3, 12, [['t5', 7], ['t3', 0]]),
      fil(4, 3, [['t4', 1]]),
      fil(5, 2, [['v1', 2]]),              // small, but a live session speaks there
      fil(6, 1, [['t4', 1]], { recent: 1 }),  // small, but recent
    ],
    humans: [{ handle: 'clara@x', messages: 9, threads: [{ thread_id: 1, messages: 5 }, { thread_id: 4, messages: 4 }] }],
  };
}

cas('agrégation : 3 h et 24 h passent telles quelles (le même objet)', () => {
  const w = { ...fenetre7j(), h: 24 };
  assert.equal(R.shrinkWindow(w, { maxFils: 1 }), w);
  const w3 = { ...fenetre7j(), h: 3 };
  assert.equal(R.shrinkWindow(w3, { maxFils: 1 }), w3);
});

cas('agrégation : les plus gros fils, plus ceux d’une session vivante ou récents', () => {
  const r = R.shrinkWindow(fenetre7j(), { maxFils: 2 });
  assert.deepEqual(r.threads.map((t) => t.id), [1, 2, 5, 6]);
});

cas('agrégation : une boule « N terminées » par dépôt, les vivantes une à une', () => {
  const r = R.shrinkWindow(fenetre7j(), { maxFils: 2 });
  const parCode = new Map(r.sessions.map((s) => [s.code, s]));
  assert.ok(parCode.has('v1'), 'la vivante reste');
  const a = r.sessions.find((s) => s.agrege && s.repo === 'depot/a');
  assert.ok(a, 'boule agrégée de depot/a');
  assert.equal(a.agrege.n, 2);
  assert.deepEqual([...a.agrege.codes].sort(), ['t1', 't2']);
  assert.equal(a.state, 'ended');
  assert.equal(a.messages, 50);
  assert.equal(a.color_slot, 2);
  assert.match(a.role, /^2 terminées · a$/);
  assert.ok(a.handoff_codes.includes('t1') && a.handoff_codes.includes('t2'));
  // the threads of the ball: cumulated volumes
  assert.deepEqual(a.threads, [{ thread_id: 1, messages: 40 }, { thread_id: 2, messages: 10 }]);
  // no aggregated session stays apart
  assert.ok(!parCode.has('t1') && !parCode.has('t2'));
});

cas('agrégation : les traits d’un fil vont à la boule, cumulés (messages, récents, série)', () => {
  const r = R.shrinkWindow(fenetre7j(), { maxFils: 2 });
  const a = r.sessions.find((s) => s.agrege && s.repo === 'depot/a');
  const f1 = r.threads.find((t) => t.id === 1);
  assert.deepEqual(f1.sessions, [{ code: a.code, messages: 40, recent: 0, series: [40, 0] }]);
  const f2 = r.threads.find((t) => t.id === 2);
  assert.deepEqual(f2.sessions.map((p) => p.code).sort(), [a.code, 'v1', r.sessions.find((s) => s.agrege && s.repo === 'depot/b').code].sort());
  // the mute member t1 joins its ball, which already speaks in the thread: no duplicate dotted line
  assert.deepEqual(f2.members, []);
});

cas('agrégation : une terminée sans fil restant quitte la scène ; seule de son dépôt, elle reste une boule', () => {
  const r = R.shrinkWindow(fenetre7j(), { maxFils: 3 });
  const codes = r.sessions.map((s) => s.code);
  assert.ok(codes.includes('t5'), 't5, seule de depot/c, garde sa boule');
  assert.ok(!r.sessions.find((s) => s.agrege && s.repo === 'depot/c'));
  const r2 = R.shrinkWindow(fenetre7j(), { maxFils: 2 });
  assert.ok(!r2.sessions.map((s) => s.code).includes('t5'), 'fil 3 coupé : t5 part');
});

cas('agrégation : les humains ne gardent que les fils dessinés ; le résumé dit ce qui est dessiné', () => {
  const r = R.shrinkWindow(fenetre7j(), { maxFils: 2 });
  assert.deepEqual(r.humans[0].threads, [{ thread_id: 1, messages: 5 }]);
  assert.equal(r.humans[0].messages, 9, 'son volume de la période ne change pas');
  assert.deepEqual(r.reduit, { fils: 4, filsTotal: 6, sessions: 3, sessionsTotal: 6, agregees: 2 });
  assert.deepEqual(r.counts, { threads: 6, messages: 100 });
});

cas('agrégation : les autres champs de la fenêtre restent, la source n’est pas modifiée', () => {
  const w = fenetre7j();
  const avant = JSON.stringify(w);
  const r = R.shrinkWindow(w, { maxFils: 2 });
  assert.equal(JSON.stringify(w), avant);
  assert.equal(r.bucket_min, 240);
  assert.equal(r.buckets, 2);
  assert.equal(r.sessions.find((s) => s.code === 'v1'), w.sessions[0], 'la vivante : le même objet');
});

// -- 3. the live heat --------------------------------------------------

const MIN = 60000;
const TAU = 20;

cas('chaleur : en 3 h (tranches de 5 min), la formule d’avant, à l’identique', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const w = { since: new Date(now - 180 * MIN).toISOString(), bucket_min: 5, buckets: 36 };
  const series = new Array(36).fill(0); series[35] = 3; series[33] = 2;
  let s = 0;
  series.forEach((k, i) => { if (k) s += k * Math.exp(-Math.max(0, (now - (now - 180 * MIN + (i + 0.5) * 5 * MIN)) / MIN) / TAU); });
  const attendu = 1 - Math.exp(-s / 2.5);
  const T = R.liveHeat(series, w, now, TAU, { recents: 3, recentsMin: 10, derniereMs: now - MIN });
  assert.ok(Math.abs(T - attendu) < 1e-12, `${T} au lieu de ${attendu}`);
});

cas('chaleur : un fil qui vient de parler est aussi chaud sur 7 j que sur 3 h', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const derniere = now - 2 * MIN;
  // 3 h: 4 messages in the last 10 minutes (2 per 5 min slot)
  const s3 = new Array(36).fill(0); s3[34] = 2; s3[35] = 2;
  const w3 = { since: new Date(now - 180 * MIN).toISOString(), bucket_min: 5, buckets: 36 };
  const T3 = R.liveHeat(s3, w3, now, TAU, { recents: 4, recentsMin: 10, derniereMs: derniere });
  // 7 d: the same 4 messages in the last 4 h slot
  const s7 = new Array(42).fill(0); s7[41] = 4;
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const T7 = R.liveHeat(s7, w7, now, TAU, { recents: 4, recentsMin: 10, derniereMs: derniere });
  assert.ok(T3 >= 0.5, `3 h : ${T3}`);
  assert.ok(T7 >= 0.5, `7 j : ${T7} (avant : milieu de tranche à 2 h, e^-6)`);
  assert.ok(Math.abs(T7 - T3) < 0.15, `écart ${T7 - T3}`);
});

cas('chaleur : les derniers messages connus à l’heure près (last3) — un fil calmé depuis 15 min, comme sur 3 h', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const instants = [now - 15 * MIN, now - 20 * MIN, now - 25 * MIN];
  // 3 h: those 3 messages, plus 2 forty minutes ago
  const w3 = { since: new Date(now - 180 * MIN).toISOString(), bucket_min: 5, buckets: 36 };
  const s3 = new Array(36).fill(0);
  for (const t of [...instants, now - 40 * MIN, now - 40 * MIN]) s3[Math.floor((t - (now - 180 * MIN)) / (5 * MIN))] += 1;
  const T3 = R.liveHeat(s3, w3, now, TAU, {});
  // 24 h: 30 min slots, the same messages
  const w24 = { since: new Date(now - 1440 * MIN).toISOString(), bucket_min: 30, buckets: 48 };
  const s24 = new Array(48).fill(0); s24[47] = 4; s24[46] = 1;
  const T24 = R.liveHeat(s24, w24, now, TAU, { recents: 0, recentsMin: 10, derniereMs: instants[0], instants });
  assert.ok(Math.abs(T24 - T3) < 0.1, `24 h ${T24} / 3 h ${T3}`);
  // 7 d: a single 4 h slot
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const s7 = new Array(42).fill(0); s7[41] = 5;
  const T7 = R.liveHeat(s7, w7, now, TAU, { recents: 0, recentsMin: 10, derniereMs: instants[0], instants });
  assert.ok(Math.abs(T7 - T3) < 0.15, `7 j ${T7} / 3 h ${T3}`);
});

cas('chaleur : avec la série récente du serveur (2 h en tranches de 5 min), 7 j et 30 j valent 3 h', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const since3 = now - 180 * MIN;
  const w3 = { since: new Date(since3).toISOString(), bucket_min: 5, buckets: 36 };
  const s3 = new Array(36).fill(0);
  for (const a of [1, 4, 12, 13, 17, 26, 33, 41, 58, 75, 110]) s3[Math.floor((now - a * MIN - since3) / (5 * MIN))] += 1;
  const T3 = R.liveHeat(s3, w3, now, TAU, {});
  const recente = { since: new Date(now - 120 * MIN).toISOString(), bucket_min: 5, series: s3.slice(12) };
  const opts = { recents: 2, recentsMin: 10, derniereMs: now - MIN, instants: [now - MIN, now - 4 * MIN, now - 12 * MIN], recente };
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const s7 = new Array(42).fill(0); s7[41] = 11 + 4; s7[39] = 6;   // + 4 messages 2 h 30 ago
  const T7 = R.liveHeat(s7, w7, now, TAU, opts);
  assert.ok(Math.abs(T7 - T3) < 0.01, `7 j ${T7} / 3 h ${T3}`);
  const w30 = { since: '2026-09-15T22:00:00Z', bucket_min: 1440, buckets: 30 };
  const s30 = new Array(30).fill(0); s30[29] = 15; s30[27] = 9;
  const T30 = R.liveHeat(s30, w30, now, TAU, opts);
  assert.ok(Math.abs(T30 - T3) < 0.01, `30 j ${T30} / 3 h ${T3}`);
});

cas('chaleur : une série récente vide laisse un fil muet depuis 2 h froid', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const s7 = new Array(42).fill(0); s7[41] = 30;
  const recente = { since: new Date(now - 120 * MIN).toISOString(), bucket_min: 5, series: new Array(24).fill(0) };
  assert.ok(R.liveHeat(s7, w7, now, TAU, { recente, derniereMs: now - 130 * MIN }) < 0.1);
});

cas('chaleur : un instant connu hors de la période ou dans le futur ne compte pas', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const s7 = new Array(42).fill(0); s7[41] = 1;
  const T = R.liveHeat(s7, w7, now, TAU, { instants: [now + 5 * MIN, now - 200 * 60 * MIN, now - 180 * MIN] });
  assert.ok(T < 0.05, `${T}`);
});

cas('chaleur : un fil muet depuis 3 h est froid sur 7 j', () => {
  const now = Date.parse('2026-10-15T09:46:40Z');
  const s7 = new Array(42).fill(0); s7[41] = 6;
  const w7 = { since: new Date(now - 168 * 60 * MIN).toISOString(), bucket_min: 240, buckets: 42 };
  const T = R.liveHeat(s7, w7, now, TAU, { recents: 0, recentsMin: 10, derniereMs: now - 180 * MIN });
  assert.ok(T < 0.05, `${T}`);
});

cas('chaleur : sur 30 j, elle ne dépend plus de l’heure de la journée', () => {
  // The same thread, last message 6 h before "now": at 10:00 as at 22:00 (Paris), it
  // is cold; before, at 10:00, the slot of the day dated its messages at noon (in the
  // future): burning hot.
  for (const iso of ['2026-10-15T08:00:00Z', '2026-10-15T20:00:00Z']) {
    const now = Date.parse(iso);
    const w = { since: '2026-09-15T22:00:00Z', bucket_min: 1440, buckets: 30 };
    const s = new Array(30).fill(0); s[29] = 1; s[28] = 5;
    const T = R.liveHeat(s, w, now, TAU, { recents: 0, recentsMin: 10, derniereMs: now - 360 * MIN });
    assert.ok(T < 0.05, `${iso} : ${T}`);
  }
  // and a thread speaking now is hot, morning as evening
  for (const iso of ['2026-10-15T08:00:00Z', '2026-10-15T20:00:00Z']) {
    const now = Date.parse(iso);
    const w = { since: '2026-09-15T22:00:00Z', bucket_min: 1440, buckets: 30 };
    const s = new Array(30).fill(0); s[29] = 5;
    const T = R.liveHeat(s, w, now, TAU, { recents: 3, recentsMin: 10, derniereMs: now - MIN });
    assert.ok(T >= 0.5, `${iso} : ${T}`);
  }
});

cas('chaleur : sans récents ni dernier message connus, les tranches longues comptent au milieu de ce qui est écoulé', () => {
  const now = Date.parse('2026-10-15T08:00:00Z');   // 10:00 in Paris
  const w = { since: '2026-09-15T22:00:00Z', bucket_min: 1440, buckets: 30 };
  const s = new Array(30).fill(0); s[29] = 10;
  // before: middle of the slot = noon, in the future, age 0 -> burning hot
  assert.ok(R.liveHeat(s, w, now, TAU, {}) < 0.05);
});

cas('chaleur : rien sans série ni période', () => {
  assert.equal(R.liveHeat(null, { bucket_min: 5, since: '2026-10-15T00:00:00Z' }, 0, TAU, {}), 0);
  assert.equal(R.liveHeat([1], null, 0, TAU, {}), 0);
});

// -- 5. settings: sizes, labels, timeline -----------------------------------

cas('échelle des tailles : l’humain et les boules agrégées n’y entrent pas', () => {
  const nmax = R.sizeScale({
    sessions: [{ messages: 40 }, { messages: 900, agrege: { n: 30 } }],
    threads: [{ messages: 120 }],
    humans: [{ messages: 3000 }],
  });
  assert.equal(nmax, 120);
  assert.equal(R.sizeScale({ sessions: [], threads: [], humans: [] }), 1);
});

cas('taille relative : racine jusqu’à 24 h, logarithme au-delà ; plafonnée à 1', () => {
  assert.equal(R.relativeSize(25, 100, false), 0.5);
  assert.equal(R.relativeSize(400, 100, false), 1);
  assert.equal(R.relativeSize(0, 100, true), 0);
  assert.ok(Math.abs(R.relativeSize(100, 100, true) - 1) < 1e-12);
  // logarithmic, a small volume no longer falls to the floor
  assert.ok(R.relativeSize(10, 1574, true) > 0.3);
  assert.ok(R.relativeSize(10, 1574, false) < 0.1);
  assert.equal(R.relativeSize(5, 0, false), 1);
});

cas('étiquettes permanentes : vivants, humains et les plus gros seulement', () => {
  const noeuds = [
    { id: 'h', humain: true, poids: 0 },
    { id: 'v', vivant: true, poids: 1 },
    { id: 'a', poids: 50 }, { id: 'b', poids: 40 }, { id: 'c', poids: 30 }, { id: 'd', poids: 2 },
  ];
  assert.deepEqual([...R.permanentTags(noeuds, 2)].sort(), ['a', 'b', 'h', 'v']);
});

cas('nom de dépôt : toujours sur 3 h et 24 h ; sur les périodes longues, à partir de 3 nœuds', () => {
  assert.equal(R.visibleRepoName(1, false), true);
  assert.equal(R.visibleRepoName(2, true), false);
  assert.equal(R.visibleRepoName(3, true), true);
});

cas('frise : la série totale du serveur quand il la donne, sinon la somme des fils', () => {
  const w = { buckets: 3, threads: [{ series: [1, 0, 2] }], series: [5, 4, 3] };
  assert.deepEqual(R.timelineSeries(w), [5, 4, 3]);
  assert.deepEqual(R.timelineSeries({ buckets: 3, threads: [{ series: [1, 0, 2] }] }), [1, 0, 2]);
  // a total series of the wrong length is not believed
  assert.deepEqual(R.timelineSeries({ buckets: 3, threads: [{ series: [1, 0, 2] }], series: [9] }), [1, 0, 2]);
});

cas('compteur des fils : « N dessinés » seulement quand la scène en montre moins', () => {
  assert.equal(R.drawnText(34, 34), '');
  assert.equal(R.drawnText(299, 52), '52 dessinés');
  assert.equal(R.drawnText(211, 1), '1 dessiné');
});

console.log(`${n - echecs}/${n} cas réussis`);
if (echecs) process.exit(1);
