/*
 * Odea v2 — the user's interface, network-envelopes.js:
 * the envelopes of the Network view's plain rendering: a ring around each repository, around
 * each team and around the organization, the forces that keep their members together, and the
 * names drawn on them. Owner of the envelope objects (`graph.depots`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, appendAll, clear, h } from './core.js';
import { activeLayers } from './network-links.js';
import { currentZone } from './network-zone.js';
import { editorialSilverMat } from './network-metal.js';
import { graph } from './network-graph.js';
import { nodeRadius, radiusOf } from './network-sizes.js';
import { nodeVisibleUnderLayers, organizationSummary, outsideRepo, teamGroups } from './share-pure.js';
import { paletteScene, repoColor, repoSlot } from './network.js';
import { rendered } from './network-renders.js';
import { tn, tp } from './i18n-pure.js';
import { visibleRepoName } from './network-pure.js';

// -- repository envelopes --------------------------------------------
//
// The sessions of one repository are surrounded by a light sphere, in the scene (not in the
// graph group: the library neither hovers nor grabs it, and its raycast is neutralized). A
// repository with a single session also has its own: ring and name say the repository even
// when there is nothing to group; its radius is the ball and the margin. Humans, threads and
// sessions without repository are never grouped.
export const FORCE_REPO = 0.04;       // pull toward the repository center, gentle (0.15 before)
// In Plain, not this pull to center (it folded branches): `repoReminder`, as a crown.
export const OFF_CENTER_REPO = 1.4;    // beyond this multiple of the median distance, the pull is
                                // tripled
// The gap between neighboring envelopes (2.5 per unit of overlap and alpha, bounded):
// `DEPOTS_SEPARATION` of network-pure.js.
const MARGIN_REPO = 14;         // air between the most eccentric ball and the envelope
const RING_REPO = 0.4;       // outline opacity (no fill, to remain an outline)
const ENVELOPE = { suivi: 110, fondu: 500 };   // ms: tracking of the displayed circle, fade of a
                                                // new circle

/**
 * The placed sessions of one repository, per repository: center (average) and nodes. A
 * single-session repository appears there too.
 */
export function repoGroups(nodes) {
  const by = new Map();
  for (const n of nodes) {
    const repo = n.sess && n.sess.repo;
    if (outsideRepo(n)) continue;   // the liaison has its team ring
    if (!repo || !Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    if (!by.has(repo)) by.set(repo, { repo, noeuds: [], cx: 0, cy: 0, cz: 0 });
    const g = by.get(repo);
    g.noeuds.push(n); g.cx += n.x; g.cy += n.y; g.cz += n.z;
  }
  for (const g of by.values()) {
    g.cx /= g.noeuds.length; g.cy /= g.noeuds.length; g.cz /= g.noeuds.length;
  }
  return by;
}

/**
 * A single rule: the circle of a repository surrounds all its sessions, in all renderings.
 * Center: the middle of the box enclosing their balls; radius: the ball farthest from this
 * center, plus the margin. Both vary continuously with positions (neither sort, quantile nor
 * nearest half: nothing flips from one frame to the next); display follows them smoothly
 * (`updateEnvelopes`). Sessions stay grouped by forces (`repoReminder`, `separerDepots`), not
 * by a circle that would leave some out.
 */
export function repoEnvelope(g) {
  let x0 = Infinity, y0 = Infinity, z0 = Infinity, x1 = -Infinity, y1 = -Infinity, z1 = -Infinity;
  for (const n of g.noeuds) {
    const r = nodeRadius(n);
    x0 = Math.min(x0, n.x - r); x1 = Math.max(x1, n.x + r);
    y0 = Math.min(y0, n.y - r); y1 = Math.max(y1, n.y + r);
    z0 = Math.min(z0, n.z - r); z1 = Math.max(z1, n.z + r);
  }
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2, cz = (z0 + z1) / 2;
  let r = 0;
  for (const n of g.noeuds) r = Math.max(r, Math.hypot(n.x - cx, n.y - cy, n.z - cz) + nodeRadius(n));
  return { cx, cy, cz, r: r + MARGIN_REPO };
}

/** The short name of a repository: the last segment of its path. */
function repoName(repo) { return String(repo).split('/').filter(Boolean).pop() || String(repo); }

// -- team rings -----------------------------------------------
//
// On the pattern of repository envelopes: an "Organization › Team" ring surrounds the
// liaison session and the open shared threads of the team (`share-pure.teamGroups`).
// Color of the interface accent, outside the repository palette: a team ring does not blend
// with a repository; thin double line where the repository has only one. Without an
// availability, no ring: the user's scene does not change.
const COLOR_TEAM = () => paletteScene().equipe;
export const FORCE_TEAM = 0.08;      // pull toward the team center, gentler than that of the
                                // repository
const MARGIN_TEAM = 18;
const MARGIN_ORG = 42;

/** Bounding sphere of the active organization around all placed nodes. */
function orgEnvelope(nodes) {
  let x0 = Infinity, y0 = Infinity, z0 = Infinity, x1 = -Infinity, y1 = -Infinity, z1 = -Infinity;
  let count = 0;
  for (const n of nodes) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    const r = radiusOf(n);
    x0 = Math.min(x0, n.x - r); x1 = Math.max(x1, n.x + r);
    y0 = Math.min(y0, n.y - r); y1 = Math.max(y1, n.y + r);
    z0 = Math.min(z0, n.z - r); z1 = Math.max(z1, n.z + r);
    count += 1;
  }
  if (!count) return null;
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2, cz = (z0 + z1) / 2;
  let r = 0;
  for (const n of nodes) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    r = Math.max(r, Math.hypot(n.x - cx, n.y - cy, n.z - cz) + radiusOf(n));
  }
  return { cx, cy, cz, r: r + MARGIN_ORG };
}

/** Bounding sphere of a team: like that of a repository, threads included. */
export function teamEnvelope(g) {
  const d = g.noeuds.map(n => Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz) + radiusOf(n)).sort((a, b) => a - b);
  const q3 = d[Math.min(d.length - 1, Math.floor(d.length * 0.75))];
  return { cx: g.cx, cy: g.cy, cz: g.cz, r: Math.min(d[d.length - 1], q3 * 1.5) + MARGIN_TEAM };
}

/**
 * The pull of sessions toward their repository, in Plain: a crown around the center of the
 * linked sessions of the repository (those with a thread over the period), not the exact
 * center: the pull to center folded the branches of the tree. A linked session is free
 * within `COHESION.rayon` of this center, brought back gently beyond (sessions of one
 * repository hold a bit tighter, its circle surrounds them all without covering the scene).
 * A session without link (the user asked they sit at the center of their repository, not at
 * the global center) is pulled more firmly, up to `ISOLEE.rayon`. Without a linked session
 * in its repository, it keeps the pull to the scene center (`organiser`). Sets `__ancree`.
 */
const COHESION = { rayon: 55, force: 0.06 };
const ISOLATED = { rayon: 45, force: 0.15 };
export function repoReminder(g, alpha) {
  const linked = g.noeuds.filter((n) => n.__deg);
  for (const n of g.noeuds) n.__ancree = !n.__deg && linked.length > 0;
  if (!linked.length) return;
  let cx = 0, cy = 0, cz = 0;
  for (const n of linked) { cx += n.x / linked.length; cy += n.y / linked.length; cz += n.z / linked.length; }
  for (const n of g.noeuds) {
    const { rayon: radius, force } = n.__deg ? COHESION : ISOLATED;
    const dx = cx - n.x, dy = cy - n.y, dz = cz - n.z;
    const d = Math.hypot(dx, dy, dz);
    if (d <= radius) continue;
    const k = force * alpha * (d - radius) / d;
    n.vx += dx * k; n.vy += dy * k; n.vz += dz * k;
  }
}

/** The envelopes of the frame: repositories, teams, and organization halo. */
export function envelopes() {
  // In G5 sharing mode, team quarters, satellite circles, and the outer organization ring
  // are drawn cleanly on the ground plane inside `updateIslands` instead of billboard rings.
  if (rendered().g5 && graph.g5 && graph.g5.b2) return [];
  const out = [];
  const layers = activeLayers(graph.dernierOv);
  const colors = new Map();
  for (const n of graph.nodes.values()) {
    if (n.sess && n.sess.repo && !colors.has(n.sess.repo)) {
      colors.set(n.sess.repo, repoColor(n.sess.color_slot, n.sess.color_hex));   // free color
    }
  }
  // the repository is its island and plate (`updateIslands`); only teams keep their ring
  const showRepos = !layers || nodeVisibleUnderLayers({ type: 'repo' }, layers);
  if (!rendered().g5 && showRepos) for (const [repo, g] of repoGroups(graph.nodes.values())) {
    // on a long period, the name only from 3 nodes.
    out.push({ cle: `d:${repo}`, e: repoEnvelope(g), col: colors.get(repo) || repoSlot(null),
               nom: repoName(repo), equipe: false, nomVu: visibleRepoName(g.noeuds.length, graph.longue) });
  }
  if (layers && nodeVisibleUnderLayers({ type: 'team' }, layers)) {
    for (const [id, g] of teamGroups(graph.nodes.values())) {
      out.push({ cle: `e:${id}`, e: teamEnvelope(g), col: COLOR_TEAM(), nom: g.libelle, equipe: true });
    }
  }
  if (layers && nodeVisibleUnderLayers({ type: 'organization' }, layers)) {
    const org = organizationSummary(graph.dernierOv);
    const e = org ? orgEnvelope(graph.nodes.values()) : null;
    if (org && e) {
      out.push({
        cle: 'org:active',
        e,
        col: paletteScene().fil.actif,
        nom: tp('net.org_halo_title', { name: org.name }),
        sub: tp('net.org_halo_sub', {
          members: tn('net.n_people', org.memberCount),
          teams: tn('net.n_teams', org.teamCount),
        }),
        equipe: false,
        organisation: true,
      });
    }
  }
  return out;
}

/**
 * Places, moves and removes the envelopes (called at each frame, before labels). An envelope
 * = a ring turned toward the camera (the outline reads without overloading), double for a
 * team; its name lives in HTML, at the top.
 */
export function updateEnvelopes(cam, camDir, hPx, wL) {
  const V = graph.V, scene = graph.G.scene();
  if (!graph.depots) graph.depots = new Map();
  const list = envelopes();
  const views = new Set(list.map(x => x.cle));
  for (const [key, v] of graph.depots) {
    if (views.has(key)) continue;
    scene.remove(v.grp); v.rings.forEach(r => r.material.dispose()); v.el.remove();
    graph.depots.delete(key);
  }
  const top = new V.THREE.Vector3();
  const names = [];
  const tNow = performance.now();
  for (const x of list) {
    let v = graph.depots.get(x.cle);
    if (!v) {
      const grp = new V.THREE.Group();
      // a single dotted circle (a team no longer doubles it, no inner band of light).
      const rings = [1].map((r) => {
        const pts = [];
        for (let i = 0; i < 160; i++) {
          const a = (i / 160) * Math.PI * 2;
          pts.push(new V.THREE.Vector3(Math.cos(a) * r, Math.sin(a) * r, 0));
        }
        const ring = new V.THREE.LineLoop(new V.THREE.BufferGeometry().setFromPoints(pts),
          new V.THREE.LineDashedMaterial({ transparent: true,
            opacity: x.organisation ? RING_REPO * 1.15 : RING_REPO * 1.6,
            depthWrite: false,
            dashSize: x.organisation ? 0.02 : 0.035,
            gapSize: x.organisation ? 0.022 : 0.028 }));
        ring.computeLineDistances();
        ring.material.userData.op0 = ring.material.opacity;
        ring.raycast = () => {}; ring.renderOrder = x.organisation ? -2 : -1;  // neither hover nor grab
        grp.add(ring);
        return ring;
      });
      // In Editorial, add a brushed silver metallic orbital ring to organization and team envelopes.
      if (paletteScene().editorial && (x.organisation || x.equipe)) {
        const metalRing = new V.THREE.Mesh(
          new V.THREE.TorusGeometry(1, x.organisation ? 0.008 : 0.006, 10, 128),
          editorialSilverMat(V, { opacity: x.organisation ? 0.58 : 0.68, depthWrite: false }),
        );
        metalRing.userData.pbrMetal = true;
        metalRing.material.userData.op0 = metalRing.material.opacity;
        metalRing.raycast = () => {};
        metalRing.renderOrder = x.organisation ? -2 : -1;
        grp.add(metalRing);
        rings.push(metalRing);
      }
      scene.add(grp);
      const cls = x.organisation ? 'glabel depot organisation' : x.equipe ? 'glabel depot equipe' : 'glabel depot';
      const el = h('span', { class: cls });
      graph.labelLayer.appendChild(el);
      // `e`, the displayed circle; `ne`, its birth (entry fade)
      v = { grp, rings, el, col: null, nom: null, sub: null, e: { ...x.e }, t: tNow, ne: tNow };
      graph.depots.set(x.cle, v);
    }
    // The displayed circle follows its target smoothly (time constant `ENVELOPPE.suivi`): a
    // session arriving or leaving, a circle changing size no longer jump from one frame to
    // the next; a new circle fades in.
    const e = v.e;
    // the bounded step: a slow frame (a rebuild) does not make the circle jump
    const trackingK = 1 - Math.exp(-Math.min(Math.max(0, tNow - v.t), 34) / ENVELOPE.suivi);
    v.t = tNow;
    for (const c of ['cx', 'cy', 'cz', 'r']) e[c] += (x.e[c] - e[c]) * trackingK;
    const fade = Math.min(1, (tNow - v.ne) / ENVELOPE.fondu);
    if (v.fondu !== fade) { v.fondu = fade; v.rings.forEach((r) => { r.material.opacity = r.material.userData.op0 * fade; }); v.el.style.opacity = fade < 1 ? String(fade * 0.85) : ''; }
    if (v.col !== x.col) {
      v.col = x.col;
      v.rings.forEach((r) => { if (!r.userData.pbrMetal) r.material.color.set(x.col); });
      v.el.style.color = x.col;
      v.el.style.setProperty('--teinte', x.col);
    }
    if (v.nom !== x.nom || v.sub !== (x.sub || null)) {
      v.nom = x.nom; v.sub = x.sub || null;
      if (v.sub) appendAll(clear(v.el), [h('span', { class: 'gl-org-title', text: x.nom }), h('span', { class: 'gl-org-sub', text: v.sub })]);
      else v.el.textContent = x.nom;
    }
    v.rings.forEach((r) => { if (r.isMesh && !r.userData.pbrMetal) r.visible = !rendered().epure; });   // the dashes alone
    v.grp.position.set(e.cx, e.cy, e.cz);
    v.grp.scale.setScalar(e.r);
    v.grp.quaternion.copy(cam.quaternion);
    // the name: at the top of the envelope seen from the camera
    top.set(0, 1, 0).applyQuaternion(cam.quaternion).multiplyScalar(e.r).add(v.grp.position);
    const front = top.clone().sub(cam.position).dot(camDir) > 0 && x.nomVu !== false;
    v.el.classList.toggle('off', !front);
    if (front) {
      top.project(cam);
      const w = v.el.offsetWidth || 60, hN = v.el.offsetHeight || 14;
      if (v.el.offsetWidth) { v.el.__w = w; v.el.__h = hN; } // for framing
      // within the useful zone: never under a bar laid on the scene
      const z = currentZone(wL, hPx * 2);
      const x2 = Math.min(Math.max(((top.x + 1) / 2) * wL, 30), wL - 30);
      const y = Math.min(Math.max(((1 - top.y) / 2) * hPx * 2, z.haut + hN + 4), hPx * 2 - z.bas - 4);
      names.push({ v, x: x2, y, w, h: hN });
    }
  }
  // Names do not overlap: top to bottom, a name touching another moves below it.
  names.sort((a, b) => a.y - b.y);
  const setOnes = [];
  for (const m of names) {
    for (let i = 0; i < 8; i++) {
      const q = setOnes.find(o => Math.abs(o.x - m.x) < (o.w + m.w) / 2 + 4 && m.y > o.y - o.h - 2 && m.y - m.h < o.y + 2);
      if (!q) break;
      m.y = q.y + m.h + 2;
    }
    setOnes.push(m);
    m.v.el.style.transform = `translate(${Math.round(m.x)}px, ${Math.round(m.y)}px) translate(-50%, -100%)`;
  }
}
