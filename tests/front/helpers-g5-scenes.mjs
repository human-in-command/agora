// Deterministic scenes for the G5 crossing tests: a seeded generator, no randomness at run time.
function rng(seed) {
  let s = seed >>> 0;
  return () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; };
}

/**
 * `repos` islands of 1..`maxSessions` sessions; per island some proper threads (the human in
 * a share of them) and `shared` threads across two or three repositories.
 */
export function scene({ seed, repos, maxSessions = 5, own = 2, shared = 3, humanShare = 0.5, humans = 1 }) {
  const rand = rng(seed);
  const sessions = [], fils = [], byRepo = [];
  for (let i = 0; i < repos; i++) {
    const n = 1 + Math.floor(rand() * maxSessions), ids = [];
    for (let k = 0; k < n; k++) {
      const code = `r${i}s${k}`;
      sessions.push({ id: `s:${code}`, code, repo: `repo-${String(i).padStart(2, '0')}`, travaille: rand() < 0.3, pct: Math.floor(10 + rand() * 80) });
      ids.push(`s:${code}`);
    }
    byRepo.push(ids);
  }
  let t = 0;
  const pick = (ids, k) => [...ids].sort(() => rand() - 0.5).slice(0, Math.min(k, ids.length));
  for (const ids of byRepo) {
    for (let k = 0; k < own; k++) fils.push({ id: `t:${++t}`, msgs: 3 + Math.floor(rand() * 40), membres: pick(ids, 1 + Math.floor(rand() * 3)), humain: rand() < humanShare });
  }
  for (let k = 0; k < shared && repos > 1; k++) {
    const a = Math.floor(rand() * repos), span = 1 + Math.floor(rand() * 2);
    const ms = [];
    for (let j = 0; j <= span; j++) ms.push(...pick(byRepo[(a + j * (1 + Math.floor(rand() * 2))) % repos], 1));
    fils.push({ id: `t:${++t}`, msgs: 3 + Math.floor(rand() * 40), membres: [...new Set(ms)], humain: rand() < humanShare });
  }
  const hs = [];
  for (let i = 0; i < humans; i++) hs.push({ id: `h:p${i}` });
  return { sessions, fils, humains: hs };
}

export const CONFIGS = {
  'five repositories, own threads': { seed: 1, repos: 5, shared: 2 },
  'eight repositories, shared threads': { seed: 7, repos: 8, shared: 6 },
  'twelve repositories, dense': { seed: 21, repos: 12, shared: 10, humanShare: 0.6 },
  'six repositories, two humans': { seed: 5, repos: 6, shared: 4, humans: 2 },
  'three big islands': { seed: 3, repos: 3, maxSessions: 9, own: 4, shared: 3 },
};
