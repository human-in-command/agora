/*
 * Agora v2 — network-style-3d.js:
 * Three.js 3D geometries and meshes for Network view units (`buildUnite`), styled islands
 * (`buildIsland`), and curved link vault rotation (`vaultRotation`).
 *
 * Native ES module, no build tool; leaf module imported by `network-style.js`.
 */

const TAU = Math.PI * 2;

/**
 * The angle turning the sag of a curved link upward (the library sets it sideways, `b x z`,
 * then rotates it by this angle around the link).
 */
export function vaultRotation(a, b) {
  const bx = (b.x - a.x) || 0, by = (b.y - a.y) || 0, bz = (b.z - a.z) || 0;
  const n = Math.hypot(bx, by, bz);
  if (!n) return 0;
  const ux = bx / n, uy = by / n, uz = bz / n;
  // d0: the library sag; h: the top, without its component along the link
  const d0 = bx !== 0 || by !== 0 ? [by, -bx, 0] : [-bz, 0, bx];
  const h = [-uy * ux, 1 - uy * uy, -uy * uz];
  const cx = d0[1] * h[2] - d0[2] * h[1], cy = d0[2] * h[0] - d0[0] * h[2], cz = d0[0] * h[1] - d0[1] * h[0];
  return Math.atan2(cx * ux + cy * uy + cz * uz, d0[0] * h[0] + d0[1] * h[1] + d0[2] * h[2]);
}

let GEO = null;

/**
 * The shared geometries of units, of height 1, foot at the origin (the y scale gives the
 * height). `r`: the radius of a column.
 */
function geometries(T, r) {
  if (GEO) return GEO;
  const footer = (g) => g.translate(0, 0.5, 0);
  const circles = [];
  for (const y of [0, 0.25, 0.5, 0.75, 1]) {
    for (let i = 0; i < 40; i++) {
      const a = i / 40 * TAU, b = (i + 1) / 40 * TAU, k = r * 1.03;
      circles.push(k * Math.cos(a), y, k * Math.sin(a), k * Math.cos(b), y, k * Math.sin(b));
    }
  }
  const scale = [0, 0, 0, 0, 1, 0];
  for (const y of [0, 0.25, 0.5, 0.75, 1]) scale.push(0, y, 0, -r * (y === 0 || y === 1 || y === 0.5 ? 0.6 : 0.35), y, 0);
  const lines = (pts) => new T.BufferGeometry().setAttribute('position', new T.Float32BufferAttribute(pts, 3));
  GEO = {
    tube: footer(new T.CylinderGeometry(r, r, 1, 28, 1, true)),
    coeur: footer(new T.CylinderGeometry(r * 0.64, r * 0.64, 1, 20, 1, false)),
    cercles: lines(circles),
    fente: footer(new T.PlaneGeometry(r * 0.26, 1)),
    halo: footer(new T.PlaneGeometry(r * 1.1, 1)),
    echelle: lines(scale),
    tige: lines([0, 0, 0, 0, 1, 0]),
    feuillets: (() => {
      const pts = [];
      for (let k = 0; k < 60; k++) for (let i = 0; i < 40; i++) {
        const a = i / 40 * TAU, b = (i + 1) / 40 * TAU, q = r * 1.08;
        pts.push(q * Math.cos(a), k, q * Math.sin(a), q * Math.cos(b), k, q * Math.sin(b));
      }
      return new T.Float32BufferAttribute(pts, 3);
    })(),
    montant: footer(new T.BoxGeometry(r * 0.17, 1, r * 0.17)),
    critique: new T.TorusGeometry(r * 1.12, r * 0.06, 6, 48).rotateX(Math.PI / 2),
  };
  return GEO;
}

/**
 * The 3D unit of a session for active shape (`fendu`, `feuillets`, `prisme`).
 */
export function buildUnite(T, r, col, tex, shape, additive = true) {
  if (!shape) return null;
  const G = geometries(T, r);
  const blend = additive ? T.AdditiveBlending : T.NormalBlending;
  const M = (o) => new T.MeshBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const L = (o) => new T.LineBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const silent = (o) => { o.raycast = () => {}; return o; };
  const gleam = (o) => silent(new T.Sprite(new T.SpriteMaterial({ map: tex.lueur, color: col, transparent: true, depthWrite: false,
    blending: blend, ...o })));
  const tints = [];
  const m = (x) => { tints.push(x); return x; };
  let painted = null;
  const tint = (c) => { if (painted !== c) { painted = c; for (const x of tints) x.color.set(c); } };

  if (shape === 'fendu') {
    const ame = () => silent(new T.Mesh(G.fente, additive
      ? M({ color: '#e8fbff', opacity: 0.5, blending: blend, side: T.DoubleSide })
      : m(M({ opacity: 0.5, blending: blend, side: T.DoubleSide }))));
    const veil = () => silent(new T.Mesh(G.halo, m(M({ opacity: 0.1, blending: blend, side: T.DoubleSide, map: tex.fente }))));
    const a1 = ame(), a2 = ame(), v1 = veil(), v2 = veil();
    a2.rotation.y = v2.rotation.y = Math.PI / 2;
    const burst = gleam({}); tints.push(burst.material);
    for (const o of [v1, v2]) o.renderOrder = 2;
    for (const o of [a1, a2]) o.renderOrder = 3;
    return {
      objets: [v1, v2, a1, a2, burst],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head);
        for (const o of [a1, a2, v1, v2]) { o.position.y = -y; o.scale.y = h; o.scale.x = o === a1 || o === a2 ? 1 : 1.5; }
        burst.position.y = -head; burst.scale.setScalar(r * (3.2 + (working ? 0.5 * Math.sin(t / 460) : 0)));
      },
      peindre(c, working, dim, off) {
        tint(c);
        const isActive = !!(working && !off);
        for (const o of [a1, a2]) { o.visible = isActive; o.material.opacity = dim ? 0.08 : 1; }
        for (const o of [v1, v2]) { o.visible = isActive; o.material.opacity = dim ? 0.04 : 0.8; }
        burst.visible = isActive && !dim; burst.material.opacity = 0.7;
      },
    };
  }

  if (shape === 'feuillets') {
    const step = 3.3;
    const geo = new T.BufferGeometry().setAttribute('position', G.feuillets);
    const rings = silent(new T.LineSegments(geo, m(L({ opacity: 0.7, blending: blend }))));
    rings.scale.y = step;
    const veil = silent(new T.Mesh(G.tube, m(M({ opacity: 0.08, blending: blend, side: T.DoubleSide, map: tex.fut }))));
    const axis = silent(new T.LineSegments(G.tige, additive
      ? L({ color: '#eaffff', opacity: 0.9, blending: blend })
      : m(L({ opacity: 0.9, blending: blend }))));
    const spotlight = gleam({}); tints.push(spotlight.material);
    return {
      objets: [veil, rings, axis, spotlight],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head * 0.4);
        geo.setDrawRange(0, Math.max(1, Math.min(60, Math.floor(h / step) + 1)) * 80);
        rings.position.y = -y + 0.4;
        veil.position.y = -y; veil.scale.y = h;
        axis.position.y = -y; axis.scale.y = h;
        spotlight.position.y = 0; spotlight.scale.setScalar(r * (working ? 5 + 0.6 * Math.sin(t / 380) : 3.2));
      },
      peindre(c, working, dim, off) {
        tint(c);
        const isActive = !!(working && !off);
        rings.material.opacity = dim ? 0.06 : off ? 0.18 : working ? 1 : 0.5;
        veil.material.opacity = dim ? 0.01 : off ? 0.02 : working ? 0.26 : 0.05;
        axis.visible = isActive; axis.material.opacity = dim ? 0.08 : 1;
        spotlight.visible = isActive && !dim; spotlight.material.opacity = 0.85;
      },
    };
  }

  if (shape === 'prisme') {
    const geoPrism = new T.CylinderGeometry(r * 0.56, r * 0.56, 1, 6).translate(0, 0.5, 0);
    const intEdges = silent(new T.LineSegments(new T.EdgesGeometry(geoPrism), m(L({ opacity: 0.45 }))));
    const ame = silent(new T.Mesh(geoPrism, additive
      ? M({ color: '#eefbff', opacity: 0.9, blending: blend })
      : m(M({ opacity: 0.85, blending: blend }))));
    const halo = silent(new T.Mesh(G.coeur, m(M({ opacity: 0.55, map: tex.fut, blending: blend }))));
    const burst = gleam({}); tints.push(burst.material);
    ame.renderOrder = 3; halo.renderOrder = 2;
    return {
      objets: [intEdges, halo, ame, burst],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head);
        for (const o of [intEdges, halo, ame]) { o.position.y = -y; o.scale.y = h; }
        if (working) intEdges.rotation.y = t / 1800; else intEdges.rotation.y = Math.PI / 6;
        burst.position.y = -head; burst.scale.setScalar(r * (3.1 + (working ? 0.45 * Math.sin(t / 420) : 0)));
      },
      peindre(c, working, dim, off) {
        tint(c);
        const isActive = !!(working && !off);
        intEdges.material.opacity = dim ? 0.05 : off ? 0.16 : working ? 0.95 : 0.42;
        ame.visible = isActive; ame.material.opacity = dim ? 0.08 : 0.92;
        halo.visible = isActive; halo.material.opacity = dim ? 0.04 : 0.55;
        burst.visible = isActive && !dim; burst.material.opacity = 0.7;
      },
    };
  }

  return null;
}

/**
 * The 3D objects of an island for styles `i` (barrier) and `j` (forge).
 */
export function buildIsland(T, island, col, tex, da, additive = true) {
  const shape = da.ile;
  if (!shape) return null;
  const ti = island.travail ? 0 : 1, R = island.R;
  const blend = additive ? T.AdditiveBlending : T.NormalBlending;
  const M = (o) => new T.MeshBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const flat = (g, y, o, order = -1, spins = 0) => {
    const x = new T.Mesh(g, M(o));
    x.rotation.x = -Math.PI / 2; x.rotation.z = spins; x.position.set(island.x, y, island.z); x.renderOrder = order;
    return x;
  };
  const side = (r0, r1, h, y, panels, o, spins = 0) => {
    const x = new T.Mesh(new T.CylinderGeometry(r0, r1, h, panels, 1, true), M({ side: T.DoubleSide, ...o }));
    x.position.set(island.x, y, island.z); x.rotation.y = spins; x.renderOrder = -2;
    return x;
  };
  const vivid = island.travail ? 0.95 : 0.55;
  if (shape === 'barriere') {
    const h = 11;
    const wall = side(R, R, h, h / 2, 96, { opacity: island.travail ? 0.55 : 0.3, map: tex('tranche'), blending: blend });
    wall.rotation.x = Math.PI;
    return [
      flat(new T.CircleGeometry(R, 96), 0.2, { opacity: da.disqueIle[ti], map: tex('verre'), blending: blend }, -2),
      wall,
      flat(new T.RingGeometry(R - 0.35, R, 160, 1), h, { opacity: vivid * 0.5, side: T.DoubleSide, blending: blend }),
      flat(new T.RingGeometry(R - da.bordIle[ti], R, 160, 1), 0.4, { opacity: vivid, side: T.DoubleSide }),
    ];
  }
  if (shape === 'forge') {
    const ep = 9, Rb = R * 0.92;
    return [
      flat(new T.PlaneGeometry(R * 3.6, R * 3.6), -ep - 0.3, { opacity: island.travail ? 0.95 : 0.45, map: tex('lueur'), blending: blend }, -4),
      flat(new T.RingGeometry(Rb - 2.2, Rb, 128, 1), -ep + 0.1, { opacity: island.travail ? 1 : 0.6, side: T.DoubleSide, blending: blend }, -3),
      side(R, Rb, ep, -ep / 2, 64, { color: '#1c222e', opacity: 0.96 }),
      flat(new T.CircleGeometry(R, 96), 0.2, { color: '#121722', opacity: 0.94 }, -2),
      flat(new T.RingGeometry(R - da.bordIle[ti], R, 160, 1), 0.4, { opacity: vivid, side: T.DoubleSide }),
    ];
  }
  return null;
}
