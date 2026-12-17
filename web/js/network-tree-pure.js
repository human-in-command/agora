// @ts-check
/*
 * Odea v2 — network-tree-pure.js: the hierarchy of the scene walked from the humans: the place and weight of each node, the stems that hold it, the strength of a tree link. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

/**
 * The place of each node in the tree walked from humans (breadth first), for forces that
 * follow the hierarchy and not only the direct neighbor. Returns id -> { prof, poids, parent
 * }: depth (0 for a human), weight, the number of nodes of its subtree (itself included),
 * and the id of its parent in the tree (null for a root). A component without a human starts
 * from its most linked node, at depth 1. `liens`: { source, target } as objects or ids.
 */
export function sceneHierarchy(nodeList, links) {
  const id = (x) => (x && typeof x === 'object' ? x.id : x);
  const neighbors = new Map(nodeList.map((n) => [n.id, []]));
  for (const l of links) {
    const a = id(l.source), b = id(l.target);
    if (!neighbors.has(a) || !neighbors.has(b) || a === b) continue;
    neighbors.get(a).push(b); neighbors.get(b).push(a);
  }
  const prof = new Map(), parent = new Map(), order = [];
  const browse = (roots, p0) => {
    const file = [];
    for (const r of roots) { prof.set(r, p0); parent.set(r, null); file.push(r); }
    for (let i = 0; i < file.length; i++) {
      const u = file[i]; order.push(u);
      for (const v of neighbors.get(u)) {
        if (prof.has(v)) continue;
        prof.set(v, prof.get(u) + 1); parent.set(v, u); file.push(v);
      }
    }
  };
  browse(nodeList.filter((n) => n.humain).map((n) => n.id), 0);
  const remainingOnes = () => nodeList.filter((n) => !prof.has(n.id));
  for (let remainder = remainingOnes(); remainder.length; remainder = remainingOnes()) {
    const r = remainder.reduce((m, n) => (neighbors.get(n.id).length > neighbors.get(m.id).length ? n : m));
    browse([r.id], 1);
  }
  const weight = new Map(nodeList.map((n) => [n.id, 1]));
  const stems = new Map(nodeList.map((n) => [n.id, 0]));
  for (let i = order.length - 1; i >= 0; i--) {
    const u = order[i], paAt = parent.get(u);
    if (paAt != null) {
      weight.set(paAt, weight.get(paAt) + weight.get(u));
      stems.set(paAt, stems.get(paAt) + 1); stems.set(u, stems.get(u) + 1);
    }
  }
  // `transverses`, its neighbors outside the tree (a thread linking it to another branch)
  return new Map(nodeList.map((n) => [n.id, { prof: prof.get(n.id), poids: weight.get(n.id), parent: parent.get(n.id),
    transverses: new Set(neighbors.get(n.id)).size - stems.get(n.id) }]));
}

/**
 * the mass of a node in the tree, from the weight of its subtree: 1 for a leaf, + 0.35 per
 * doubling of descendants.
 */
export function treeMass(h) {
  return 1 + 0.35 * Math.log2(h && h.poids > 0 ? h.poids : 1);
}

/**
 * is the link a stem of the tree (parent <-> child)? Other links (a thread joining two
 * branches) keep an ordinary spring.
 */
export function treeLink(hier, l) {
  const id = (x) => (x && typeof x === 'object' ? x.id : x);
  const a = id(l.source), b = id(l.target);
  const ha = hier && hier.get(a), hb = hier && hier.get(b);
  return !!((ha && ha.parent === b) || (hb && hb.parent === a));
}

/**
 * The user asked to picture a tree with its leaves and how they spread, and a global
 * gravitational model: the tree's own forces, the user as the sun at the center. The stem to
 * the parent is the link spring, at full force; here:
 * - sisters (children of one parent) repel strongly, each according to the other's mass
 *   (`treeMass`): the branch opens as a fan;
 * - the grandparent repels its grandchild: the branch continues outward instead of folding
 *   back. A node astride several branches (links outside the tree) is not a tip: the push is
 *   divided by 1 + its `transverses`, it stays between its branches.
 * The rest only repels weakly, at short range (the scene charge). In 1/d like the d3 charge
 * (speed += dx · force · alpha / d²). d3 force: `initialize(nodes)` rereads the tree
 * (`readYesterday()`, id -> { poids, parent, transverses }).
 */
// the user said "go lower down": sisters repel half as much.
export const TREE = { soeurFil: 150, soeurSession: 75, aieul: 1600 };
export function treeStrength(readYesterday, r = TREE) {
  let siblingGroups = [], ancestors = [];
  const place = (n) => Number.isFinite(n.x) && Number.isFinite(n.y);
  const push = (a, b, ka, kb) => {
    const dx = b.x - a.x, dy = b.y - a.y, dz = (b.z || 0) - (a.z || 0);
    const d2 = Math.max(dx * dx + dy * dy + dz * dz, 1);
    const fa = ka / d2, fb = kb / d2;
    a.vx -= dx * fa; a.vy -= dy * fa; a.vz = (a.vz || 0) - dz * fa;
    b.vx += dx * fb; b.vy += dy * fb; b.vz = (b.vz || 0) + dz * fb;
  };
  const force = (alpha) => {
    for (const f of siblingGroups) {
      for (let i = 0; i < f.length; i++) {
        const a = f[i]; if (!place(a.n)) continue;
        for (let j = i + 1; j < f.length; j++) {
          const b = f[j]; if (!place(b.n)) continue;
          push(a.n, b.n, b.k * alpha, a.k * alpha);
        }
      }
    }
    for (const [n, g, k] of ancestors) if (place(n) && place(g)) push(n, g, k * alpha, 0);
  };
  force.initialize = (nodeList) => {
    const hier = readYesterday() || new Map();
    const byId = new Map(nodeList.map((n) => [n.id, n]));
    const children = new Map();
    ancestors = [];
    for (const n of nodeList) {
      const h = hier.get(n.id);
      if (!h || h.parent == null || !byId.has(h.parent)) continue;
      if (!children.has(h.parent)) children.set(h.parent, []);
      children.get(h.parent).push({ n, k: (n.fil ? r.soeurFil : r.soeurSession) * treeMass(h) });
      const hp = hier.get(h.parent);
      if (hp && hp.parent != null && byId.has(hp.parent)) {
        ancestors.push([n, byId.get(hp.parent), r.aieul / (1 + (h.transverses || 0))]);
      }
    }
    siblingGroups = [...children.values()].filter((f) => f.length > 1);
  };
  return force;
}
