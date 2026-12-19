/*
 * Odea v2 — the user's interface, network-islands.js:
 * the islands of the Network islands (G5) layout: the discs and crown circles on the ground,
 * their glide when the layout changes, and their redraw. Owner of the ground objects
 * (`graph.sol`, island map).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, h } from './core.js';
import { DA, makeIsland } from './network-style.js';
import { G5, NO_REPOSITORY } from './network-g5-pure.js';
import { activeLayers } from './network-links.js';
import { drawPerimeter } from './network-perimeter.js';
import { editorialSilverMat } from './network-metal.js';
import { fadeIsland, islandTexture, plateTexture } from './network-plates.js';
import { graph } from './network-graph.js';
import { nodeVisibleUnderLayers } from './share-pure.js';
import { paletteScene } from './network.js';
import { rendered } from './network-renders.js';
import { reposTints } from './network-g5-facts.js';
import { sieve } from './network-sieve.js';
import { tp } from './i18n-pure.js';
import { t as tr } from './i18n.js';

/** Takes an island (or the circles) off the scene, with what only it used. */
function discardGround(grp) {
  graph.G.scene().remove(grp);
  grp.traverse((x) => {
    if (x.geometry) x.geometry.dispose();
    if (x.material) {
      if (x.material.map && !(x.material.map.userData && x.material.map.userData.partage)) x.material.map.dispose();
      x.material.dispose();
    }
  });
}

/**
 * One step of a glide on islands already built: ground moved and scaled, ghost faded, the
 * circles around them redrawn.
 */
function glideIslands(d) {
  const byRepo = new Map(d.iles.map((island) => [island.repo, island]));
  for (const o of graph.iles || []) {
    const island = o.il && byRepo.get(o.il.repo);
    if (!island) continue;
    const k = island.R / o.built.R;
    o.ground.scale.set(k, 1, k);
    o.ground.position.set(island.x - k * o.built.x, 0, island.z - k * o.built.z);
    o.il = island;   // the plate follows at the next frame
    fadeIsland(o.opacities, island.fade);
  }
  const circles = (graph.iles || []).find((o) => o.perimeter);
  if (!circles || !d.b2) return;
  discardGround(circles.grp);
  graph.iles.splice(graph.iles.indexOf(circles), 1);
  graph.b2Badges = [];
  drawPerimeter(d.b2, circles.perimeter.showTeams, circles.perimeter.showOrg);
}

/**
 * Places (or redoes) the islands of the G5 layout: the ground disc and its edge, its
 * plate; the ground grid and the "context used" ruler. Redone only if what they show
 * changed.
 */
export function updateIslands() {
  const V = graph.V, scene = graph.G && graph.G.scene();
  if (!scene) return;
  const d = rendered().g5 ? graph.g5 : null;
  // an emptied repository has no session left to give its color: the last one is kept
  if (!graph.repoTints) graph.repoTints = new Map();
  for (const [repo, col] of reposTints()) graph.repoTints.set(repo, col);
  const tints = graph.repoTints;
  const P = paletteScene();
  const layers = activeLayers(graph.dernierOv);
  const showProjects = !layers || nodeVisibleUnderLayers({ type: 'repo' }, layers);
  const showTeams = !layers || nodeVisibleUnderLayers({ type: 'team' }, layers);
  const showOrg = !layers || nodeVisibleUnderLayers({ type: 'organization' }, layers);
  const b2 = d && d.b2 ? d.b2 : null;
  const b2Sig = b2 ? [
    showTeams ? 1 : 0, showOrg ? 1 : 0,
    b2.organization ? b2.organization.name : '',
    ...b2.quarters.map((q) => `${q.id}:${q.name}`),
    ...b2.satellites.map((s) => s.id),
  ].join(',') : '';
  const b2Places = b2 ? [b2.myCircleR, b2.rIn, b2.rOut, b2.orgR, ...b2.quarters.flatMap((q) => [q.aStart * 100, q.aEnd * 100]),
    ...b2.satellites.flatMap((s) => [s.x, s.z, s.r])].map((x) => x.toFixed(1)).join(',') : '';
  const da = /** @type {{ piste: string, sol: string, solY: number, disqueIle: [number, number], bordIle: [number, number] }} */ (DA);
  const style = d ? [P.version, da.piste, da.sol, d.etage, showProjects ? 1 : 0, sieve.decksSig, b2Sig, ...d.iles.map((island) => [island.repo, island.travail,
    tints.get(island.repo)].join(':'))].join('|') : '';
  const sig = d ? [style, b2Places, ...d.iles.map((island) => [island.x.toFixed(1), island.z.toFixed(1), island.R.toFixed(1),
    island.fade ?? 1].join(':')), d.regle.x.toFixed(1), d.regle.z.toFixed(1)].join('|') : '';
  if (graph.ilesSig === sig) return;
  graph.ilesSig = sig;
  // during a glide the same islands are moved and scaled, not rebuilt at each step
  if (d && d.gliding && graph.ilesStyle === style) { glideIslands(d); return; }
  graph.ilesStyle = style;
  for (const o of graph.iles || []) discardGround(o.grp);
  graph.iles = [];
  if (graph.b2OrgEl) { graph.b2OrgEl.remove(); graph.b2OrgEl = null; }
  graph.b2Badges = [];
  if (graph.regleG5) {
    discardGround(graph.regleG5.grp);
    for (const el of graph.regleG5.els) el.remove();
    graph.regleG5 = null;
  }
  if (!d) return;
  const basic = (o) => new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, ...o });
  const neutral = (o) => { o.raycast = () => {}; return o; };
  const k = P.clair ? 2.2 : 1;
  if (showProjects) for (const island of d.iles) {
    const col = tints.get(island.repo) || P.gris;
    const grp = new V.THREE.Group();
    // the island shape according to the 3D style (barrier I, forge J); else disc + edge (G)
    const shapes = makeIsland(V.THREE, island, col, islandTexture, P.additif);
    const ti = island.travail ? 0 : 1;
    const disk = shapes ? null : neutral(new V.THREE.Mesh(new V.THREE.CircleGeometry(island.R, 128),
      basic({ color: col, opacity: Math.min(1, da.disqueIle[ti] * 1.5 * k), map: islandTexture('verre') })));
    const edge = shapes ? null : neutral(new V.THREE.Mesh(new V.THREE.RingGeometry(island.R - da.bordIle[ti], island.R, 160),
      basic({ color: col, opacity: island.travail ? 0.95 : 0.5, side: V.THREE.DoubleSide })));
    if (edge) { edge.rotation.x = -Math.PI / 2; edge.position.set(island.x, 0.4, island.z); edge.renderOrder = -1; }
    if (disk) { disk.rotation.x = -Math.PI / 2; disk.position.set(island.x, 0.2, island.z); disk.renderOrder = -2; }
    // In Editorial, crown every repository platform with a brushed silver 3D metallic outer rim
    // while preserving the vivid tinted translucent disc and inner color edge.
    let metalRim = null;
    if (P.editorial) {
      metalRim = neutral(new V.THREE.Mesh(
        new V.THREE.TorusGeometry(island.R, island.travail ? 0.92 : 0.62, 14, 128),
        editorialSilverMat(V, { opacity: island.travail ? 0.96 : 0.72, depthWrite: true }),
      ));
      metalRim.rotation.x = -Math.PI / 2;
      metalRim.position.set(island.x, 0.55, island.z);
    }
    const plateLabel = island.repo === NO_REPOSITORY ? tp('core.no_repo') : island.repo;
    const deck = sieve.decks ? sieve.decks.get(island.repo) || 0 : island.travail;
    const { t, W, H, px } = plateTexture(plateLabel, col, deck);
    const kp = G5.plaque / px;
    const plate = neutral(new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: t, transparent: true,
      depthTest: false, depthWrite: false })));
    plate.center.set(0.5, 0);
    plate.scale.set(W * kp, H * kp, 1);
    plate.renderOrder = 10;
    const ground = new V.THREE.Group();
    if (shapes) for (const o of shapes) ground.add(neutral(o)); else ground.add(disk, edge);
    if (metalRim) ground.add(metalRim);
    grp.add(ground, plate);
    const opacities = [];
    grp.traverse((x) => { if (x.material) opacities.push([x.material, x.material.opacity]); });
    fadeIsland(opacities, island.fade);
    scene.add(grp);
    graph.iles.push({ il: island, grp, ground, built: island, opacities, plaque: plate, w: W * kp, h: H * kp });
  }
  if (b2) drawPerimeter(b2, showTeams, showOrg);
  // the ground marker (from user feedback: no more "target" effect of central rays: 4
  // discreet markers switchable live: micro-dots, spaced circles without rays, very wide
  // grid or none).
  const extent = b2 ? Math.max(60, b2.myCircleR) : Math.max(60, ...d.iles.map((island) => Math.hypot(island.x, island.z) + island.R));
  const floor = new V.THREE.Group(); scene.add(floor);
  const floorMode = da.sol;
  const floorY = da.solY || 0;
  if (floorMode === 'radar') {
    // a single discreet outer circle, to give the plane a seat without any "target" effect.
    const segC = [];
    for (const k of [1.28]) {
      const rC = extent * k;
      for (let i = 0; i < 96; i++) {
        const a = (i / 96) * Math.PI * 2, b = ((i + 1) / 96) * Math.PI * 2;
        segC.push(
          new V.THREE.Vector3(Math.cos(a) * rC, floorY, Math.sin(a) * rC),
          new V.THREE.Vector3(Math.cos(b) * rC, floorY, Math.sin(b) * rC),
        );
      }
    }
    const circles = neutral(new V.THREE.LineSegments(
      new V.THREE.BufferGeometry().setFromPoints(segC),
      new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? 0.18 : 0.095, depthWrite: false }),
    ));
    circles.renderOrder = -3;
    floor.add(circles);
  } else if (floorMode === 'points') {
    const step = Math.max(26, Math.round(extent / 5.2));
    const rMax = extent * 1.45;
    const cross = [];
    const arm = 1.4;
    for (let x = -rMax; x <= rMax; x += step) {
      for (let z = -rMax; z <= rMax; z += step) {
        if (Math.hypot(x, z) > rMax) continue;
        cross.push(
          new V.THREE.Vector3(x - arm, floorY, z), new V.THREE.Vector3(x + arm, floorY, z),
          new V.THREE.Vector3(x, floorY, z - arm), new V.THREE.Vector3(x, floorY, z + arm),
        );
      }
    }
    const gPts = neutral(new V.THREE.LineSegments(
      new V.THREE.BufferGeometry().setFromPoints(cross),
      new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? 0.28 : 0.16, depthWrite: false }),
    ));
    gPts.renderOrder = -3;
    floor.add(gPts);
  } else if (floorMode === 'orbites') {
    // Three large thin circles far apart, WITHOUT converging rays or small central circle:
    // zero target effect.
    for (const [k, op] of [[0.58, 0.09], [0.98, 0.11], [1.38, 0.07]]) {
      const rC = extent * k, ptsC = [];
      for (let i = 0; i <= 160; i++) {
        const a = (i / 160) * Math.PI * 2;
        ptsC.push(new V.THREE.Vector3(Math.cos(a) * rC, floorY, Math.sin(a) * rC));
      }
      const loop = neutral(new V.THREE.Line(
        new V.THREE.BufferGeometry().setFromPoints(ptsC),
        new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? op * 2 : op, depthWrite: false }),
      ));
      loop.renderOrder = -3;
      floor.add(loop);
    }
  } else if (floorMode === 'grille') {
    // Very airy square grid, uniform color without a pressed central cross.
    const grid = neutral(new V.THREE.GridHelper(extent * 3.1, 14, P.gris, P.gris));
    grid.material.transparent = true;
    grid.material.opacity = P.clair ? 0.18 : 0.075;
    grid.material.depthWrite = false;
    grid.renderOrder = -3;
    grid.position.y = floorY;
    floor.add(grid);
  }
  graph.iles.push({ il: null, grp: floor });
  // the ruler: a graduation standing on the left, 0 to 100% (the height of a column); drawn
  // around its foot, placed at each frame (`followIslands`)
  const R = d.regle, seg = [new V.THREE.Vector3(0, 0, 0), new V.THREE.Vector3(0, R.socle + R.hmax, 0)];
  for (const q of [0, 25, 50, 75, 100]) {
    const y = R.socle + R.hmax * q / 100;
    seg.push(new V.THREE.Vector3(-4, y, 0), new V.THREE.Vector3(q % 50 ? 4 : 8, y, 0));
  }
  const rule = neutral(new V.THREE.LineSegments(new V.THREE.BufferGeometry().setFromPoints(seg),
    new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: 0.9 })));
  const grpR = new V.THREE.Group(); grpR.add(rule); grpR.position.set(R.x, 0, R.z); scene.add(grpR);
  const els = [0, 50, 100].map((q) => {
    const el = h('span', { class: 'glabel g5-rule', text: `${q} %` });
    el.__y = R.socle + R.hmax * q / 100;
    graph.labelLayer.appendChild(el);
    return el;
  });
  const title = h('span', { class: 'glabel g5-rule titre' }, tr('net.ctx_l1'), h('br'), tr('net.ctx_l2'));
  title.__y = R.socle + R.hmax * 1.12;
  graph.labelLayer.appendChild(title);
  els.push(title);
  graph.regleG5 = { grp: grpR, els, x: R.x, z: R.z };
}
