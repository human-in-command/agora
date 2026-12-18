/*
 * Odea v2 — the user's interface, network-render-plain.js:
 * the "Plain" rendering of the Network scene (offered rendering `epure`): flat tinted
 * hexagons, diamonds and discs, straight thin lines. Stateless: a table of drawing
 * functions over `graph`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { G5 } from './network-g5-pure.js';
import { HALO_K, colorsHuman, openGuest, paletteScene } from './network.js';
import { HOLO } from './network-render-holo.js';
import { accountOf, toolOf } from './network-pure.js';
import { gleamTexture, burstTexture, crystalTexture, diskTexture, humanRingTexture, icon, ringTexture, stripTexture, textureFut, textureIcosa } from './network-textures.js';
import { drawCrown, drawHaloSlot, makeUnite } from './network-style.js';
import { editorialGoldMat, editorialSilverMat } from './network-metal.js';
import { graph } from './network-graph.js';
import { mat, mix, sessionEnded } from './network-render-kit.js';
import { paintColumn } from './network-column.js';
import { sessionBands } from './network-bands.js';
import { tp } from './i18n-pure.js';

// The "Plain" rendering, carried over from the mockup artifact: the same data, cards,
// sheets, strip, filters and hovers; drawing and layout change: a session is a wireframe
// hexagon in the repository color (account ring only when working), a thread a diamond and
// its cross tinted by heat, the user a light disc at the center circled by dashes, lines
// thin and straight (hot ones: more marked), repository circles dotted without band, in
// volume; forces are those of the mockup (`adjustForces`, `ecart`, `organiser`). Each drawn
// thread carries its name (`graph.permanentes`).
export const PLAIN = {
  ...HOLO,
  get nom() { return tp('net.rend_clean'); },
  epure: true,
  // the G5 layout (`network-g5-pure.layoutG5`): islands in rows, columns = context, threads
  // upstairs; places are computed, not simulated.
  g5: true,
  scene(G, V) {
    HOLO.scene(G, V);
    G.scene().fog = null;
    return { bloom: null, decor: [] };
  },
  // the account arc spins while the session works; in Editorial, metallic human
  // rings drift slowly so specular highlights shimmer across the gold.
  anime(v, type, t, dt) {
    if (type === 'agent') {
      const ring = v.extras && v.extras[1] && v.extras[1].obj;
      if (ring && v.travaille && !v.dim) ring.material.rotation -= dt * 0.0035;
    } else if (type === 'humain' && v.pbr && !v.dim) {
      v.ring.rotation.z += dt * 0.00035;
      const meridian = v.extras && v.extras[0] && v.extras[0].obj;
      if (meridian && meridian.isMesh) meridian.rotation.y -= dt * 0.00025;
    }
  },
  agent(n, r, col) {
    const V = graph.V;
    const s = n.sess || {};
    const grp = new V.THREE.Group();
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    sph.userData.col = col;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    halo.visible = false;
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};
      return o;
    };
    const icosa = sprite(textureIcosa(), col);
    icosa.renderOrder = 3;
    const burst = sprite(burstTexture(toolOf(s.agent_type)), '#ffffff');
    burst.renderOrder = 4;
    const account = accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model));
    const ring = sprite(ringTexture(false), paletteScene().comptes[account] || paletteScene().comptes.autre);
    ring.userData.compte = account;
    const [plinth, lintel] = sessionBands(s, s.agent_type, paletteScene(), stripTexture, sprite);
    sph.scale.setScalar(r);
    // the session tops its column: a hexagonal shaft in the repository color, from ground to
    // head (height = context, repositioned at each frame by `setColumn`); a glow when
    // working. The shaft is hovered like it.
    // (flat color: library lights whitened the shaft on pearl)
    const column = new V.THREE.Mesh(graph.geo.colonne, mat(V, { color: col, opacity: 0.55, map: textureFut(), depthWrite: false }));
    const edges = new V.THREE.LineSegments(graph.geo.colonneAretes, new V.THREE.LineBasicMaterial({ color: col,
      transparent: true, opacity: 0.6, depthWrite: false }));   // they must not cut the plinth
    edges.raycast = () => {};
    const gleam = sprite(gleamTexture(), col);
    gleam.material.blending = mix(V);
    // the unit of the active 3D style (split G, leaves I, cage J)
    const P = paletteScene();
    const unit = makeUnite(V.THREE, G5.rayonColonne, col, { fut: textureFut(), lueur: gleamTexture(),
      fente: stripTexture('fente', 64, 4, drawHaloSlot), couronne: icon('couronne', drawCrown) }, P.additif);
    // In Editorial, add brushed silver structural collar and capital rings to the column
    // while keeping the shaft and head vivid in the repository color.
    let colArmature = null;
    if (P.editorial) {
      // no depth write: like the column edges, the silver capital must not cut the plinth
      const colBase = new V.THREE.Mesh(graph.geo.colCollar, editorialSilverMat(V, { opacity: 0.86, depthWrite: false }));
      const colCap = new V.THREE.Mesh(graph.geo.colCap, editorialSilverMat(V, { opacity: 0.86, depthWrite: false }));
      colBase.raycast = () => {};
      colCap.raycast = () => {};
      colArmature = { base: colBase, cap: colCap };
      grp.add(colBase, colCap);
    }
    grp.add(column, edges, ...(unit ? unit.objets : []), halo, sph, gleam, ring, icosa, burst, plinth,
      ...(lintel ? [lintel] : []));
    return { grp, sph, halo, colonne: column, aretes: edges, unite: unit, colArmature, extras: [{ obj: icosa, k: 2.5 }, { obj: ring, k: 3.2 },
      { obj: plinth, k: 1.05 }, { obj: gleam, k: 6.5 }, { obj: burst, k: 2.5 },
      ...(lintel ? [{ obj: lintel, k: 1.15 }] : [])] };
  },
  peindreSession(v, state) {
    HOLO.peindreSession(v, state);
    paintColumn(v, state);
    // the sparkle (sign and reflections) follows the head state
    const burst = v.extras && v.extras[4] && v.extras[4].obj;
    if (burst) burst.material.opacity = v.dim ? 0.08 : state === 'hibernated' ? 0.55
      : sessionEnded(v) ? 0.3 : state === 'injoignable' ? 0.8 : 0.95;
    if (v.colArmature) {
      const off = state === 'injoignable';
      const op = v.dim ? 0.08 : state === 'hibernated' ? 0.52 : sessionEnded(v) ? 0.32 : off ? 0.6 : v.travaille ? 0.96 : 0.78;
      v.colArmature.base.material.opacity = op;
      v.colArmature.cap.material.opacity = op;
    }
  },
  humain(n, r) {
    const V = graph.V;
    const P = paletteScene();
    const Hc = colorsHuman(n);
    const grp = new V.THREE.Group();
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};
      return o;
    };
    if (P.editorial) {
      // Editorial PBR: sculptural metallic gold sphere, halo torus, and meridian trim ring.
      const closedGuest = !!(n.invite && !openGuest(n));
      const sph = new V.THREE.Mesh(graph.geo.sphMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.45 : 1, depthWrite: true }));
      const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0, depthWrite: false }));
      halo.visible = false;
      const ring = new V.THREE.Mesh(graph.geo.ringMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.35 : 0.96, depthWrite: true }));
      ring.rotation.x = Math.PI / 2.6;
      ring.raycast = () => {};
      const meridian = new V.THREE.Mesh(graph.geo.meridianMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.25 : 0.85, depthWrite: true }));
      meridian.rotation.set(Math.PI / 5, Math.PI / 3, 0);
      meridian.raycast = () => {};
      const gleam = sprite(gleamTexture(), Hc.de);
      gleam.material.blending = mix(V);
      sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
      grp.add(halo, gleam, sph, ring, meridian);
      return { grp, sph, ring, halo, pbr: true, extras: [{ obj: meridian, k: 1 }, { obj: gleam, k: 3.4 }] };
    }
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.coeur, opacity: 0, depthWrite: false }));
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0, depthWrite: false }));
    halo.visible = false;
    // the gateway guest, all amber (disc, glow, ring); other palettes keep their light disc
    // and white ring.
    const disk = sprite(diskTexture(), n.invite ? Hc.de : P.electron.tete);
    const gleam = sprite(gleamTexture(), Hc.de);
    const ring = sprite(humanRingTexture(), n.invite ? Hc.a : P.vif);
    sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
    grp.add(halo, gleam, sph, ring, disk);
    return { grp, sph, ring, halo, extras: [{ obj: disk, k: 1.5 }, { obj: gleam, k: 4.2 }] };
  },
  fil() {
    const V = graph.V;
    const P = paletteScene();
    const grp = new V.THREE.Group();
    const faces = new V.THREE.Mesh(graph.geo.octa, mat(V, { depthWrite: false }));
    faces.visible = false;
    // the diamond is a sprite: `dressThread` sets color and opacity like on crystal edges
    const edges = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: crystalTexture(), transparent: true,
      depthWrite: false }));
    // a light flat ring around a thread the human writes in (`dressThread` shows or hides
    // it). In Editorial, rendered in metallic gold.
    const ringH = new V.THREE.Mesh(graph.geo.anneauFil, P.editorial
      ? editorialGoldMat(V, { opacity: 0.92, depthWrite: true })
      : mat(V, {
        color: colorsHuman().coeur,
        opacity: 0.85,
        depthWrite: false,
      }));
    ringH.rotation.x = -Math.PI / 2;
    ringH.raycast = () => {};
    ringH.visible = false;
    const gleam = new V.THREE.Sprite(new V.THREE.SpriteMaterial({
      map: gleamTexture(), color: P.fil.actif, transparent: true, opacity: 0, depthWrite: false,
      blending: mix(V),
    }));
    gleam.raycast = () => {};
    gleam.visible = false;
    grp.add(gleam, faces, edges, ringH);
    return { grp, faces, edges, anneauH: ringH, gleam, extras: [{ obj: ringH, k: 0.8 }, { obj: gleam, k: 2.8 }] };
  },
  peindreHumain(v) {
    if (v.pbr) {
      const closedGuest = !!(v.n.invite && !openGuest(v.n));
      v.sph.material.opacity = v.dim ? 0.14 : closedGuest ? 0.45 : 1;
      v.halo.visible = false;
      v.ring.material.opacity = v.dim ? 0.1 : closedGuest ? 0.35 : 0.96;
      const [meridian, gleam] = (v.extras || []).map((e) => e.obj);
      if (meridian) meridian.material.opacity = v.dim ? 0.08 : closedGuest ? 0.25 : 0.85;
      if (gleam) gleam.material.opacity = v.dim ? 0.04 : v.n.invite ? (openGuest(v.n) ? 0.35 : 0.08) : 0.22;
      return;
    }
    v.sph.material.opacity = 0;
    v.halo.visible = false;
    // disc, ring and glow of humans and guests lowered a notch: their dots remained the
    // brightest of the scene.
    v.ring.material.opacity = v.dim ? 0.08 : 0.75;
    const [disk, gleam] = (v.extras || []).map((e) => e.obj);
    if (disk) disk.material.opacity = v.dim ? 0.15 : 0.85;
    // the glow of a guest, stronger (it must jump out)
    if (gleam) gleam.material.opacity = v.dim ? 0.05 : v.n.invite ? (openGuest(v.n) ? 0.65 : 0.1) : 0.4;
  },
};
