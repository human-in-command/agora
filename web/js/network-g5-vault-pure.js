// @ts-check
/*
 * Odea v2 — network-g5-vault-pure.js: the hover ellipses of the G5 labels and the vault point of a line between two nodes. It reads nothing of the other G5 modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

/**
 * The screen ellipse of an island (circular ground seen at a slant): center `cx, cy`,
 * half-axes `rx, ry`. Is a point inside?
 */
export function insideEllipse(e, x, y) {
  if (!e || !(e.rx > 0) || !(e.ry > 0)) return false;
  const u = (x - e.cx) / e.rx, v = (y - e.cy) / e.ry;
  return u * u + v * v < 1;
}

/**
 * Does a label box (g, d: left, right; h2, b: top, bottom, in px) overflow onto another
 * repository's island? Four corners (inset 3 px) and the center.
 */
export function withSomeoneElse(box, ellipses, repo) {
  const pts = [[box.g + 3, box.h2 + 3], [box.d - 3, box.h2 + 3], [box.g + 3, box.b - 3],
    [box.d - 3, box.b - 3], [(box.g + box.d) / 2, (box.h2 + box.b) / 2]];
  return ellipses.some((e) => e.repo !== repo && pts.some(([x, y]) => insideEllipse(e, x, y)));
}

/**
 * A point at fraction `p` of a vaulted link: the quadratic arc the scene draws between its two
 * ends, whose control point is the middle raised by `dist * vault`. Without vault, the straight
 * segment. The electrons ride this arc so they stay on the drawn line.
 */
export function vaultPoint(a, b, p, vault) {
  const ax = a.x || 0, ay = a.y || 0, az = a.z || 0;
  const bx = b.x || 0, by = b.y || 0, bz = b.z || 0;
  if (!(vault > 0)) return { x: ax + (bx - ax) * p, y: ay + (by - ay) * p, z: az + (bz - az) * p };
  const dist = Math.hypot(bx - ax, by - ay, bz - az);
  const cx = (ax + bx) / 2, cy = (ay + by) / 2 + dist * vault, cz = (az + bz) / 2;
  const u = 1 - p;
  return {
    x: u * u * ax + 2 * u * p * cx + p * p * bx,
    y: u * u * ay + 2 * u * p * cy + p * p * by,
    z: u * u * az + 2 * u * p * cz + p * p * bz,
  };
}
