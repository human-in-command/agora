/*
 * Odea v2 — the user's interface, network-follow.js:
 * what the islands of the Network islands layout do at each frame: the foot of the ruler for
 * this camera, each plate on the edge of its island facing the camera, titles and names laid
 * without overlap. Stateless: reads `graph`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { PLATE_MIN_PX } from './network-g5-facts.js';
import { currentZone } from './network-zone.js';
import { graph } from './network-graph.js';

/**
 * The foot of the G5 ruler for this camera: left of the crown as seen from here, at mid
 * depth (the view turns, the ruler stays left); `dx`, `dz`: the screen right, on the ground.
 */
export function ruleFooter(cam) {
  const right = new graph.V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 0); right.y = 0;
  if (right.lengthSq() < 1e-9) right.set(1, 0, 0);
  right.normalize();
  let m = 0;
  for (const island of (graph.g5 && graph.g5.iles) || []) m = Math.max(m, island.R - (island.x * right.x + island.z * right.z));
  const b2 = graph.g5 && graph.g5.b2;
  if (b2) {
    m = Math.max(m, b2.orgR + 24);
    // left of the name of a quarter that runs that way
    for (const q of b2.quarters) {
      if (Math.cos(q.aMid) * right.x + Math.sin(q.aMid) * right.z < -0.6) m = Math.max(m, b2.rOut + (b2.orgR + 150) / 530 * (q.name || '').length * 14);
    }
  }
  {
    // left of the guests too: at the edge of the islands, their label would run into it
    for (const n of graph.nodes.values()) if (n.invite && n.__g5) m = Math.max(m, 70 - (n.__g5.x * right.x + n.__g5.z * right.z));
  }
  return { x: -right.x * (m + 14), z: -right.z * (m + 14), dx: right.x, dz: right.z };
}

/**
 * At each frame: each plate on the edge of its island facing the camera (a sprite: always
 * facing, never in profile or upside down); returns the screen ellipses of islands and the
 * frames of plates and ruler, for labels.
 */
export function followIslands(cam, hPx, wL) {
  const out = { ellipses: [], obstacles: [] };
  if (!graph.iles || !graph.iles.length) return out;
  const V = graph.V, p = new V.THREE.Vector3(), q = new V.THREE.Vector3();
  const screen = (v) => { v.project(cam); return { x: ((v.x + 1) / 2) * wL, y: ((1 - v.y) / 2) * hPx * 2, z: v.z }; };
  const right = new V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 0); right.y = 0; right.normalize();
  const screenTop = new V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 1).normalize();
  const before = cam.getWorldDirection(new V.THREE.Vector3()); before.y = 0;
  if (before.lengthSq() < 1e-6) before.set(0, 0, -1);
  before.normalize();
  for (const o of graph.iles) {
    if (!o.il || !o.grp.visible) continue;
    const { il: island } = o;
    // the plate, on the island edge closest to the camera
    let dx = cam.position.x - island.x, dz = cam.position.z - island.z;
    const dl = Math.hypot(dx, dz) || 1; dx /= dl; dz /= dl;
    o.plaque.position.set(island.x + dx * island.R, 0.5, island.z + dz * island.R);
    const c = screen(p.set(island.x, 0, island.z));
    if (c.z > 1) continue;   // behind the camera
    const a = screen(q.set(island.x + right.x * island.R, 0, island.z + right.z * island.R));
    const b = screen(q.set(island.x + before.x * island.R, 0, island.z + before.z * island.R));
    out.ellipses.push({ repo: island.repo, cx: c.x, cy: c.y, rx: Math.hypot(a.x - c.x, a.y - c.y), ry: Math.abs(b.y - c.y) });
    // the plate frame; far away, it grows to stay readable
    const pb = screen(p.copy(o.plaque.position));
    const ph = screen(q.copy(o.plaque.position).addScaledVector(screenTop, o.h));   // a sprite stands in the screen plane
    const h0 = Math.abs(pb.y - ph.y), k = h0 > 0 && h0 < PLATE_MIN_PX ? PLATE_MIN_PX / h0 : 1;
    o.plaque.scale.set(o.w * k, o.h * k, 1);
    const hp = h0 * k, wp = hp * o.w / o.h;
    out.obstacles.push({ g: pb.x - wp / 2, d: pb.x + wp / 2, h2: pb.y - hp, b: pb.y });
  }
  // Scale B2 team quarter badges so they stay readable from afar.
  for (const b of graph.b2Badges || []) {
    if (!b.sprite.visible) continue;
    const pb = screen(p.copy(b.sprite.position));
    const ph = screen(q.copy(b.sprite.position).addScaledVector(screenTop, b.h));
    const h0 = Math.abs(pb.y - ph.y), k = h0 > 0 && h0 < PLATE_MIN_PX ? PLATE_MIN_PX / h0 : 1;
    b.sprite.scale.set(b.w * k, b.h * k, 1);
    if (pb.z <= 1) {
      const hp = h0 * k, wp = hp * b.w / b.h;
      out.obstacles.push({ g: pb.x - wp * b.sprite.center.x, d: pb.x + wp * (1 - b.sprite.center.x), h2: pb.y - hp / 2, b: pb.y + hp / 2 });
    }
  }
  // Position B2 organization title at the back/top of the outer org dotted ring.
  const b2 = graph.g5 && graph.g5.b2;
  if (b2 && graph.b2OrgEl) {
    const topPos = p.set(before.x * b2.orgR, 2, before.z * b2.orgR);
    const c = screen(topPos);
    const el = graph.b2OrgEl;
    const w = el.offsetWidth || 120, hh = el.offsetHeight || 18;
    const z = currentZone(wL, hPx * 2);
    const x2 = Math.min(Math.max(c.x, w / 2 + 12), wL - w / 2 - 12);
    const y2 = Math.min(Math.max(c.y - 8, z.haut + hh + 6), hPx * 2 - z.bas - 6);
    el.classList.toggle('off', c.z > 1);
    el.style.transform = `translate(${Math.round(x2)}px, ${Math.round(y2)}px) translate(-50%, -100%)`;
    if (c.z <= 1) out.obstacles.push({ g: x2 - w / 2, d: x2 + w / 2, h2: y2 - hh, b: y2 });
  }
  const R = graph.regleG5;
  if (R) {
    const footer = ruleFooter(cam);
    R.x = footer.x; R.z = footer.z;
    R.grp.position.set(R.x, 0, R.z);
    R.grp.rotation.y = Math.atan2(-footer.dz, footer.dx);
    for (const el of R.els) {
      const c = screen(p.set(R.x, el.__y, R.z));
      const w = el.offsetWidth || 30, hh = el.offsetHeight || 14;
      const title = el.classList.contains('titre');
      const x = title ? c.x - w / 2 : c.x - w - 10, y = title ? c.y - hh - 4 : c.y - hh / 2;
      el.classList.toggle('off', c.z > 1);
      el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
      out.obstacles.push({ g: x, d: x + w, h2: y, b: y + hh });
    }
  }
  return out;
}
