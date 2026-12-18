// @ts-check
/*
 * Odea v2 — network-g5-crossings-pure.js: the line crossings of the G5 layout, as the default camera sees them: human → thread and thread → session. It reads the measures only: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { G5 } from './network-g5-measures-pure.js';

/** The orientation sign of three screen points. */
const side = (ax, ay, bx, by, cx, cy) => Math.sign((bx - ax) * (cy - ay) - (by - ay) * (cx - ax));

/** Do two screen segments cross (a shared end does not count)? */
function cross(a, b) {
  if (a.ends.some((e) => b.ends.includes(e))) return false;
  if (Math.max(a.x1, a.x2) < Math.min(b.x1, b.x2) || Math.max(b.x1, b.x2) < Math.min(a.x1, a.x2)
    || Math.max(a.y1, a.y2) < Math.min(b.y1, b.y2) || Math.max(b.y1, b.y2) < Math.min(a.y1, a.y2)) return false;
  return side(a.x1, a.y1, a.x2, a.y2, b.x1, b.y1) !== side(a.x1, a.y1, a.x2, a.y2, b.x2, b.y2)
    && side(b.x1, b.y1, b.x2, b.y2, a.x1, a.y1) !== side(b.x1, b.y1, b.x2, b.y2, a.x2, a.y2);
}

/**
 * The lines of a laid-out window on screen: one per session of a thread (session head →
 * thread) and one per human of a thread they are in (human → thread). The camera looks from
 * +z at `elevation`; screen y grows downwards.
 * @param {{ fils?: Array<{id: string, humain?: boolean, membres?: string[]}>, humains?: Array<{id: string, invite?: boolean, teammate?: boolean}> }} entry
 * @param {{ sessions: Map<string, {x: number, y: number, z: number}>, fils: Map<string, {x: number, y: number, z: number}>, humains: Map<string, {x: number, y: number, z: number}> }} layout
 */
export function screenLines(entry, layout, elevation = G5.elevation) {
  const el = elevation * Math.PI / 180, sE = Math.sin(el), cE = Math.cos(el);
  const screen = (p) => ({ x: p.x, y: p.z * sE - p.y * cE });
  const lines = [];
  const owners = (entry.humains || []).filter((h) => !h.invite && !h.teammate);
  for (const f of entry.fils || []) {
    const t = layout.fils.get(f.id);
    if (!t) continue;
    const to = screen(t);
    for (const id of new Set(f.membres || [])) {
      const s = layout.sessions.get(id);
      if (!s) continue;
      const from = screen(s);
      lines.push({ x1: from.x, y1: from.y, x2: to.x, y2: to.y, ends: [id, f.id + '|thread'], thread: f.id });
    }
    if (f.humain) {
      for (const h of owners) {
        const p = layout.humains.get(h.id);
        if (!p) continue;
        const from = screen(p);
        lines.push({ x1: from.x, y1: from.y, x2: to.x, y2: to.y, ends: [h.id, f.id + '|thread'], thread: f.id });
      }
    }
  }
  return lines;
}

/**
 * The number of crossings between the lines of a laid-out window, seen from the default
 * camera. Lines of one thread meet at the thread (a shared end) and do not count.
 */
export function countCrossings(entry, layout, elevation = G5.elevation) {
  const lines = screenLines(entry, layout, elevation);
  let n = 0;
  for (let i = 0; i < lines.length; i++) for (let j = i + 1; j < lines.length; j++) if (cross(lines[i], lines[j])) n++;
  return n;
}
