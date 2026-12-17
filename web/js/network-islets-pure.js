// @ts-check
/*
 * Odea v2 — network-islets-pure.js: the Islands rendering: one island per machine, repositories as clusters, the humans band above, each thread in the middle of those speaking in it. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';

// -- the "Islands" rendering ------------------------------------------------
//
// Mockup validated by the user: a fixed view next to the graph: one island per machine,
// sized by its number of sessions, repositories as clusters inside; a "Humans" band above;
// each thread in the middle of the sessions and humans speaking in it (even linking two
// islands).

export const ISLETS = { hauteur: 440, bande: 64, ecart: 18, marge: 26, titre: 30, air: 14 };

/**
 * The island layout, in world units, centered on 0, y upward. `sessions` [{id, machine,
 * depot, r}], `humains` [{id, r}], `fils` [{id, r, membres: [ids]}], `format` = width /
 * height of the panel. Returns `{positions: Map id -> {x, y}, cadres: [{type, nom, n, x0,
 * y0, x1, y1}]}` (type `machine` or `humains`). Deterministic: same input, same view.
 */
export function layoutIslets({ sessions = [], humains: humans = [], fils: threads = [] }, format = 2) {
  const C = ISLETS;
  const H = C.hauteur, W = Math.max(H, H * (Number.isFinite(format) && format > 0 ? format : 2));
  const top = H / 2, left = -W / 2;
  const positions = new Map(), frames = [];
  let yIlots = top;
  if (humans.length) {
    const b = { type: 'humains', nom: tp('net.humans_title'), n: humans.length,
      x0: left, x1: left + W, y1: top, y0: top - C.bande };
    frames.push(b);
    humans.forEach((x, i) => positions.set(x.id, {
      x: (b.x0 + b.x1) / 2 + (i - (humans.length - 1) / 2) * 90, y: (b.y0 + b.y1) / 2 - 4 }));
    yIlots = b.y0 - C.ecart;
  }
  const bottom = -top;
  const byMachine = new Map();
  for (const s of sessions) {
    const m = s.machine || '?';
    if (!byMachine.has(m)) byMachine.set(m, []);
    byMachine.get(m).push(s);
  }
  const machineList = [...byMachine.entries()].sort((a, b) => b[1].length - a[1].length || (a[0] < b[0] ? -1 : 1));
  const total = sessions.length || 1;
  const boxes = [];
  if (machineList.length === 1) boxes.push([left, bottom, left + W, yIlots]);
  else if (machineList.length > 1) {
    const part = Math.min(0.72, Math.max(0.5, machineList[0][1].length / total));
    const xs = left + W * part;
    boxes.push([left, bottom, xs - C.ecart / 2, yIlots]);
    const remainder = machineList.slice(1), nLeft = remainder.reduce((a, [, l]) => a + l.length, 0) || 1;
    const hDispo = yIlots - bottom - C.ecart * (remainder.length - 1);
    let y = yIlots;
    for (const [, l] of remainder) {
      const h = hDispo * Math.max(1 / (remainder.length * 2), l.length / nLeft);
      boxes.push([xs + C.ecart / 2, Math.max(bottom, y - h), left + W, y]);
      y -= h + C.ecart;
    }
  }
  machineList.forEach(([name, ss], k) => {
    const [x0, y0, x1, y1] = boxes[k];
    frames.push({ type: 'machine', nom: name, n: ss.length, x0, y0, x1, y1 });
    const byRepo = new Map();
    for (const s of ss) {
      const d = s.depot || 'aucun';
      if (!byRepo.has(d)) byRepo.set(d, []);
      byRepo.get(d).push(s);
    }
    const groups = [...byRepo.entries()].sort((a, b) => b[1].length - a[1].length || (a[0] < b[0] ? -1 : 1));
    const w = x1 - x0 - 2 * C.marge, h = y1 - y0 - C.marge - C.titre;
    const cols = Math.max(1, Math.min(groups.length, Math.round(Math.sqrt(groups.length * w / Math.max(1, h)))));
    const rowList = Math.ceil(groups.length / cols);
    const cw = w / cols, ch = h / rowList;
    groups.forEach(([, l], i) => {
      const cx = x0 + C.marge + (i % cols + 0.5) * cw;
      const cy = y1 - C.titre - (Math.floor(i / cols) + 0.5) * ch;
      const rr = l.length > 1 ? Math.min(cw, ch) * 0.26 : 0;
      l.slice().sort((a, b) => (a.id < b.id ? -1 : 1)).forEach((s, j) => {
        const a = -Math.PI / 2 + (j * 2 * Math.PI) / l.length;
        positions.set(s.id, { x: cx + rr * Math.cos(a), y: cy + rr * Math.sin(a) });
      });
    });
  });
  // Threads: in the middle of those speaking in them, slightly offset, then pushed away from
  // what is already placed (only threads move).
  const radius = new Map([...sessions, ...humans, ...threads].map((x) => [x.id, x.r || 6]));
  const fixed = [...positions.entries()].map(([id, p]) => ({ ...p, r: radius.get(id) || 6 }));
  const freeOnes = [];
  threads.forEach((f, i) => {
    const ps = (f.membres || []).map((m) => positions.get(m)).filter(Boolean);
    const p = ps.length
      ? { x: ps.reduce((a, q) => a + q.x, 0) / ps.length + 18, y: ps.reduce((a, q) => a + q.y, 0) / ps.length - 22 }
      : { x: left + W * (0.1 + 0.8 * ((i * 0.618) % 1)), y: yIlots - C.titre };
    freeOnes.push({ id: f.id, x: p.x, y: p.y, r: f.r || 6 });
  });
  for (let pas = 0; pas < 80; pas++) {
    for (const f of freeOnes) {
      for (const o of [...fixed, ...freeOnes]) {
        if (o === f) continue;
        const dx = f.x - o.x, dy = f.y - o.y, d = Math.hypot(dx, dy) || 0.01, min = f.r + o.r + C.air;
        if (d < min) {
          const k = (min - d) * (o.id === undefined || !freeOnes.includes(o) ? 1 : 0.5);
          f.x += (dx / d) * k; f.y += (dy / d) * k;
        }
      }
      f.x = Math.min(left + W - f.r, Math.max(left + f.r, f.x));
      f.y = Math.min(top - f.r, Math.max(bottom + f.r, f.y));
    }
  }
  for (const f of freeOnes) positions.set(f.id, { x: f.x, y: f.y });
  return { positions, cadres: frames };
}
