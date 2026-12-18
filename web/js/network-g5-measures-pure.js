// @ts-check
/*
 * Odea v2 — network-g5-measures-pure.js: the measures of the G5 layout: its constants, the floors of the threads, the height and head of a column, the footprint and the plate of an island, the order of the islands, and the small geometric predicates and distances the other G5 modules read. It reads nothing of them: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

export const G5 = {
  hauteurMax: 120,     // height of a column at 100% context
  socle: 4,            // height of a column at 0%
  rayonColonne: 7.5,   // half-width of a column hexagon
  etage: 70,           // height of the threads of the bottom floor (single repository,
                       // without the human)
  ecartEtages: 30,     // from one thread floor to the next (floors 70 / 100 / 130)
  format: null,        // width / height of the panel; null: 16 / 9
  elevation: 34,       // camera elevation, in degrees (for proportion and what hides)
  ecartIles: 28,       // air between two neighboring islands
  rayonMin: 26,        // radius of a one-session island
  airSession: 30,      // air between two columns of an island (the columns do not touch)
  airParSession: 4,    // air added per session beyond `airPetiteIle`: a loaded island
                       // spreads out
  airPetiteIle: 3,     // up to there, the air does not move: a small repository keeps its
                       // size
  ecartFils: 12,       // air between two floor threads
  plaque: 8,           // font size of the name on the repository plate (scene units)
  margeCercle: 16,     // from the islands to the circle around them
  margeQuartier: 14,   // from that circle to the team quarters
  margePersonne: 14,   // around the circle of a person, in their quarter
  rayonPersonne: 44,   // circle of a person without agents
  rayonAgent: 9,       // and more for each of their agents
  margeOrganisation: 22, // from the quarters to the circle of the organization
  margeInvites: 46,    // from the last circle to the guests
  hautHumain: 164,     // height of the human, in the center, at the guests' level: the floor
                       // of their threads (130) + dessusInvite
  dessusInvite: 34,    // a guest floats this far above their thread
  rayonHumain: 22,     // the human and their halo, not to be hidden
  masque: 0.8,         // share of the tallest column of an island that must not hide the
                       // human
  budgetEchanges: 1e7, // at most this many line pairs compared by place swaps
                       // (`refineIslands`)
};

export const NO_REPOSITORY = '(sans dépôt)';

/**
 * The floor of a thread. `humain`: the human takes part; `depots`: the number of
 * repositories of its sessions. Top (`'humain'`) as soon as the human is there; middle
 * (`'entre'`) across repositories, bottom (`'depot'`) otherwise; the more participants, the higher.
 */
export function threadFloor(human, repos) {
  if (human) return 'humain';
  return repos > 1 ? 'entre' : 'depot';
}

/**
 * The heights of the three thread floors: bottom one repository, middle across, top human.
 */
export function floorHeights(r = G5) {
  const e = r.ecartEtages ?? G5.ecartEtages;
  return { depot: r.etage, entre: r.etage + e, humain: r.etage + 2 * e };
}

/**
 * The height of a column (the shaft top) for a context in %. Without a measure: low, 3%.
 */
export function columnHeight(pct, r = G5) {
  const p = pct == null || !Number.isFinite(pct) ? 3 : Math.max(0, Math.min(100, pct));
  return r.socle + r.hauteurMax * p / 100;
}

/** The side of a column head (the session sprite) and its center. */
export function columnHead(pct, r = G5) {
  const ts = r.rayonColonne * 2.6;
  return { h: columnHeight(pct, r), ts, y: columnHeight(pct, r) + ts * 0.42 };
}

/**
 * The footprint radius of a session on its island (the larger the context, the more air).
 */
export function footprint(pct) {
  const p = pct == null || !Number.isFinite(pct) ? 4 : Math.min(100, Math.max(0, pct));
  return 4 + 14 * Math.sqrt(p / 100);
}

/**
 * The approximate width of a plate name, in scene units (mono 0.6 em, margins included).
 */
export function plateWidth(name, r = G5) {
  return (String(name).length * 0.6 + 0.64) * r.plaque + (r.plaque * 0.9);
}

/**
 * The order of islands: step by step, the next one shares most threads with the previous
 * (tie: the most populated, then the name); start from the most populated.
 */
export function islandOrder(islands, sharing) {
  const p = (a, b) => sharing.get(a + '|' + b) || 0;
  const remainder = [...islands].sort((a, b) => b.m.length - a.m.length || cmp(a.repo, b.repo));
  if (!remainder.length) return [];
  const order = [remainder.shift()];
  while (remainder.length) {
    const der = order[order.length - 1];
    remainder.sort((a, b) => p(der.repo, b.repo) - p(der.repo, a.repo) || b.m.length - a.m.length || cmp(a.repo, b.repo));
    order.push(remainder.shift());
  }
  return order;
}

export function cmp(a, b) { return a < b ? -1 : a > b ? 1 : 0; }

/** The top of an island seen from the camera: its tallest column, head included. */
export function islandHeight(island, r) {
  if (!island.m.length) return 0;
  return Math.max(...island.m.map((n) => { const t = columnHead(n.pct, r); return t.y + t.ts * 0.6; }));
}

/** Seen from the camera, does a front island at `(x, z)` hide the human at the center? */
export function hidesHuman(x, z, R, height, r) {
  const el = r.elevation * Math.PI / 180;
  return z > 0 && Math.abs(x) < R + r.rayonHumain
    && (z - R) * Math.sin(el) - height * r.masque * Math.cos(el) < -r.hautHumain * Math.cos(el) + r.rayonHumain;
}

/** Half the width of the name of an island, as much as its columns keep clear of it. */
export function nameHalf(island, r) { return Math.min(30, plateWidth(island.repo, r) / 2); }

/** Seen from the camera, does a column of the front island stand before the name of the other? */
export function coversName(a, b, r) {
  const [front, back] = a.z > b.z ? [a, b] : [b, a];
  const el = r.elevation * Math.PI / 180, reach = Math.cos(el) / Math.sin(el);
  const z = back.z + back.R, half = nameHalf(back, r) + r.rayonColonne;   // the name is on the edge facing the camera
  return front.m.some((n) => {
    const zc = front.z + n.lz;
    return zc > z && Math.abs(front.x + n.lx - back.x) < half
      && zc - reach * columnHeight(Math.max(35, n.pct || 0), r) < z;
  });
}

/** Would the names of two islands touch on screen? `unit`: scene units per pixel. */
export function namesTouch(a, b, unit, r) {
  const sE = Math.sin(r.elevation * Math.PI / 180), h = Math.max(r.plaque * 1.3, 26 * unit);   // far away, a name keeps a size in pixels
  const half = (i) => (String(i.repo).length * 0.6 + 2.2) * h / 1.3 / 2;
  return Math.abs(a.z + a.R - b.z - b.R) * sE < h && Math.abs(a.x - b.x) < half(a) + half(b);
}

/** Scene units per pixel once the view frames a crown of radius `C` and the circles around it. */
export const unitOf = (C) => (C + 150) / 530;

/** The radius of the crown: from the human to the far edge of the islands. */
export function extentOf(O) { return Math.max(0, ...O.map((i) => Math.hypot(i.x, i.z) + i.R)); }

/**
 * Do two islands keep their distance, and does each leave the name of the other readable?
 */
export function clearOf(a, b, unit, r) {
  const dx = a.x - b.x, dz = a.z - b.z, min = a.R + b.R + r.ecartIles;
  return dx * dx + dz * dz >= min * min && !namesTouch(a, b, unit, r) && !coversName(a, b, r);
}

/** The distance from the human to an island that straddles a crown of radius `C` (`lentPlan`). */
export function straddle(C, R, share, r) { return C + r.margeCercle + r.margeQuartier + (2 * share - 1) * R; }
