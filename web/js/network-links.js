/*
 * Odea v2 — the user's interface, network-links.js:
 * the lines of the Network view: material, color, temperature, width of a session–thread
 * line, and what doubles it (a halo or a second arc). Owner of the glow objects of the links
 * (`graph.glows`, link materials).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { DA, vault } from './network-style.js';
import { LINK_OP, colorTemp, colorsHuman, colorsThread, getNetworkLayers, paletteScene, threadLiveliness } from './network.js';
import { dashedIndex, g5LinkOpacity, g5LinkWidth, livelinessState, strokeTint, threadLineKind } from './network-pure.js';
import { graph } from './network-graph.js';
import { hasActiveSharing } from './share-pure.js';
import { humanThread } from './network-forces.js';
import { linkShown } from './network-sieve.js';
import { mix } from './network-render-kit.js';
import { rendered } from './network-renders.js';
import { sessionWorks } from './network-session-state.js';
import { volume } from './network-sizes.js';

const da = /** @type {{ piste: string, trait: number, aura?: { k?: number, op?: number, jumeau?: number, coeur?: string } }} */ (DA);

// -- what doubles a link (halo or second arc) ---------------------
//
// The library draws the soul of a link (a tube along `l.__curve`). According to the 3D style
// (`g`, `i`, `j`), the scene adds a wider halo or a second arc above it. Redone only when
// style, ends or width change; color and opacity follow `linkMaterial` (`l.__mat`) at each
// frame.

export function discardGlow(o) {
  graph.G.scene().remove(o.grp);
  o.grp.traverse((x) => {
    if (x.geometry && !x.geometry.userData.partage) x.geometry.dispose();
    if (x.material) x.material.dispose();
  });
}

// the dashes of a vaulted member line: sections of `step` scene units, `on` drawn, `off` not
const MEMBER_DASH = { step: 2, on: 3, off: 2 };

function makeGlow(l, w, isActive) {
  const V = graph.V, A = l.source, B = l.target;
  if (!A || !B) return null;
  const fl = vault();
  const v0 = new V.THREE.Vector3(A.x || 0, A.y || 0, A.z || 0);
  const v2 = new V.THREE.Vector3(B.x || 0, B.y || 0, B.z || 0);
  const dist = v0.distanceTo(v2);
  if (dist < 0.5) return null;
  const grp = new V.THREE.Group();
  const tubes = [];
  const mel = mix(V);
  if (fl > 0) {
    // performance: the curved vaults are built ONLY ONCE as static geometry (instead of
    // being rebuilt 60 times/s by the linkCurvature of three-forcegraph)!
    const v1 = new V.THREE.Vector3((v0.x + v2.x) * 0.5, (v0.y + v2.y) * 0.5 + dist * fl, (v0.z + v2.z) * 0.5);
    const c = new V.THREE.QuadraticBezierCurve3(v0, v1, v2);
    // one rule for every participant line, guests included (agora#18): a tube by activity.
    const matAme = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false });
    // a member who never wrote: the same tube, cut into dashes
    const turns = l.membre ? Math.max(18, Math.round(c.getLength() / MEMBER_DASH.step)) : 18;
    const tube = new V.THREE.TubeGeometry(c, turns, Math.max(0.24, w * 0.48), 5, false);
    if (l.membre) tube.setIndex(dashedIndex([...tube.index.array], 5 * 6, MEMBER_DASH.on, MEMBER_DASH.off));
    tubes.push([new V.THREE.Mesh(tube, matAme), 1, true]);
    if (isActive && da.aura && da.aura.k) {
      const matHalo = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
      tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(c, 12, Math.max(0.4, (w * 0.5) * da.aura.k), 4, false), matHalo), da.aura.op, false]);
    }
    if (da.aura && da.aura.jumeau) {
      const top = v1.clone(); top.y += dist * da.aura.jumeau;
      const twinMat = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
      tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(new V.THREE.QuadraticBezierCurve3(v0, top, v2), 16, Math.max(0.15, w * 0.42), 4, false), twinMat), da.aura.op, false]);
    }
  } else if (isActive && da.aura && da.aura.k) {
    // Straight style (Prism `j`): three-forcegraph already draws the straight beam; only a
    // light static halo tube is added, on active links alone.
    const c = new V.THREE.LineCurve3(v0, v2);
    const matHalo = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
    tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(c, 1, Math.max(0.4, (w * 0.5) * da.aura.k), 5, false), matHalo), da.aura.op, false]);
  }
  if (!tubes.length) return null;
  for (const [m, , isAme] of tubes) { m.raycast = () => {}; m.renderOrder = isAme ? 2 : 1; grp.add(m); }
  let colLast = '';
  let opLast = -1;
  return {
    grp,
    peindre(col, op) {
      if (col !== colLast) {
        colLast = col;
        for (const [m] of tubes) m.material.color.set(col);
      }
      if (Math.abs(op - opLast) > 0.003) {
        opLast = op;
        for (const [m, k] of tubes) m.material.opacity = Math.min(1, op * k);
      }
    },
  };
}

/** Active Network layer toggles when sharing is active; null for solo users (no sharing UI). */
export function activeLayers(ov) {
  return hasActiveSharing(ov) ? getNetworkLayers() : null;
}

/** Whether link `l` is drawn as a vaulted arc by `updateGlows` rather than a straight line. */
export function usesVaultArc(l) {
  return Boolean(l && rendered().g5 && vault() > 0);
}

/** The color of an agent line: the heat of its thread, or at rest that of the thread itself. */
function restedColor(l, state) {
  return state === 'actif' ? colorTemp(linkTemp(l)) : colorsThread(state).aretes;
}

function gLinkStyle5(l) {
  const state = livelinessState(livelinessOf(l.target && l.target.fil));
  let op, col;
  let isActive = state === 'actif';
  if (humanThread(l)) {
    const H = l.source && l.source.humain ? l.source : l.target;
    col = colorsHuman(H).a;
  } else {
    col = restedColor(l, state);
  }
  const P = paletteScene();
  op = g5LinkOpacity({ kind: threadLineKind(l.source, l.target), state, member: !!l.membre, dark: !!P.editorial && !P.clair });
  if (l.__absent) { op *= 0.15; col = paletteScene().hors; isActive = false; }
  else if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) { op *= 0.15; col = paletteScene().hors; isActive = false; }
    else { op = Math.min(1, op * 1.6); col = paletteScene().voisin; isActive = true; }
  }
  if (l.__fondu !== undefined) op *= l.__fondu;
  return { col, op, actif: isActive };
}

export function updateGlows() {
  const scene = graph.G && graph.G.scene();
  if (!scene) return;
  if (!graph.auras) graph.auras = new Map();
  const inG5 = rendered().g5 && (vault() > 0 || !!da.aura);
  if (!inG5) {
    if (graph.auras.size) { for (const o of graph.auras.values()) discardGlow(o); graph.auras.clear(); }
    return;
  }
  const track = da.piste;
  const add = paletteScene().additif ? 1 : 0;
  const vaulted = vault() > 0;
  for (const [key, l] of graph.links) {
    if (!vaulted && (l.membre || humanThread(l))) {
      const old = graph.auras.get(key);
      if (old) { discardGlow(old); graph.auras.delete(key); }
      continue;
    }
    const rawW = linkWidth(l);
    const w = rawW > 0 ? rawW : (vaulted ? (humanThread(l) ? 0.45 : 0.35) * da.trait : 0);
    const A = l.source, B = l.target;
    if (!(w > 0) || !A || !B || !Number.isFinite(A.x) || !Number.isFinite(B.x)) {
      const old = graph.auras.get(key);
      if (old) { discardGlow(old); graph.auras.delete(key); }
      continue;
    }
    const st = gLinkStyle5(l);
    let o = graph.auras.get(key);
    const moves = !o || o.piste !== track || o.add !== add || o.actif !== st.actif || o.membre !== !!l.membre
      || Math.abs(o.w - w) > 0.04
      || Math.abs(o.ax - A.x) > 0.25 || Math.abs(o.ay - A.y) > 0.25 || Math.abs(o.az - A.z) > 0.25
      || Math.abs(o.bx - B.x) > 0.25 || Math.abs(o.by - B.y) > 0.25 || Math.abs(o.bz - B.z) > 0.25;
    if (moves) {
      if (o) { discardGlow(o); graph.auras.delete(key); }
      o = makeGlow(l, w, st.actif);
      if (!o) continue;
      o.piste = track; o.add = add; o.actif = st.actif; o.membre = !!l.membre; o.w = w;
      o.ax = A.x; o.ay = A.y; o.az = A.z; o.bx = B.x; o.by = B.y; o.bz = B.z;
      scene.add(o.grp);
      graph.auras.set(key, o);
    }
    const shown = linkShown(l);
    o.grp.visible = shown > 0;
    o.peindre(st.col, st.op * shown);
  }
  for (const [key, o] of graph.auras) {
    if (!graph.links.has(key)) { discardGlow(o); graph.auras.delete(key); }
  }
}

/**
 * The session -> thread link: grey blue, width by the volume of the pair, dimmed if the
 * thread is off, dashed for a member without message (no more mute). A thin link (width 0)
 * renders as a `Line`: the only rendering carrying dashes. Materials are cached by (opacity,
 * state, hover): the library reassigns them at each update (`rhabiller`).
 */
export function linkMaterial(l) {
  const off = livelinessState(livelinessOf(l.target && l.target.fil)) === 'eteint';
  const T = linkTemp(l);
  let op = off ? LINK_OP.eteint : LINK_OP.vif;
  let col = colorTemp(T);
  if (rendered().g5) {
    // the active thread bright, the rest set back; from the human to their threads, a thin
    // line in its color
    const state = livelinessState(livelinessOf(l.target && l.target.fil));
    if (humanThread(l)) {
      const H = l.source && l.source.humain ? l.source : l.target;
      col = colorsHuman(H).a;
    } else col = restedColor(l, state);
    op = g5LinkOpacity(/** @type {{ kind: string, state: string, member: boolean, dark: boolean }} */ ({ kind: threadLineKind(l.source, l.target), state, member: !!l.membre }));
  }
  if (l.__absent) { op *= 0.15; col = paletteScene().hors; }  // not spoken yet
  else if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) { op *= 0.15; col = paletteScene().hors; }
    else { op = Math.min(1, op * 1.6); col = paletteScene().voisin; }
  }
  if (l.__fondu !== undefined) op *= l.__fondu;   // a new line fades in
  if (l.__shown !== undefined) op *= l.__shown;   // the quick filter
  // the color and opacity of the line, for its halo or second arc; in dark, the soul of the
  // line may whiten (Forge style J)
  l.__mat = { col, op };
  if (rendered().g5 && !l.membre && linkWidth(l) > 0 && paletteScene().additif
      && da.aura && da.aura.coeur && !graph.hlNode && !l.__absent) {
    col = da.aura.coeur;
  }
  const dashes = l.membre;
  const key = `${dashes ? 'd' : 'p'}${op.toFixed(3)}${col}`;
  let m = graph.linkMats && graph.linkMats.get(key);
  if (!m) {
    if (!graph.linkMats) graph.linkMats = new Map();
    m = dashes
      ? new graph.V.THREE.LineDashedMaterial({ color: col, transparent: true, opacity: op,
                                               dashSize: 1.6, gapSize: 1.1 })
      : new graph.V.THREE.MeshBasicMaterial({ color: col, transparent: true, opacity: op });
    m.userData.base = op;
    m.userData.chaud = !graph.hlNode && T >= 0.3;
    graph.linkMats.set(key, m);
  }
  return m;
}

export function linkColor(l) {
  if (l.__absent) return paletteScene().hors;
  if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) return paletteScene().hors; // outside the neighborhood: nearly off
    return paletteScene().voisin;
  }
  return colorTemp(linkTemp(l));
}

/**
 * The color of a line: the liveliness of its thread; in replay, if it carries its series,
 * its own heat capped by it.
 */
export function linkTemp(l) {
  return strokeTint(livelinessOf(l.target && l.target.fil), l.__temp);
}

/**
 * The liveliness of a scene thread, computed at each update (`updateGraph`): the diamond,
 * its lines and the legend read the same.
 */
export function livelinessOf(t) {
  if (!t) return 0;
  return t.__viv !== undefined ? t.__viv : threadLiveliness(t);
}

/**
 * Line width: 0.6 + 0.5 x sqrt(messages of the pair), capped at 4; the hovered line thickens
 * a little. A member line renders as a dashed `Line`: its width stays the thin line one.
 */
export function linkWidth(l) {
  if (l.membre) return 0;
  if (rendered().g5) {
    // legible from afar: an active thread is followed by a thick line (more still from a
    // working session); the rest steps back; from the human to their threads, a thin line.
    // A guest's line follows the agents' rule (`threadLineKind`, `g5LinkWidth`).
    return g5LinkWidth({
      kind: threadLineKind(l.source, l.target),
      active: livelinessState(livelinessOf(l.target && l.target.fil)) === 'actif',
      working: !!(l.source && l.source.sess && sessionWorks(l.source.sess)),
      hovered: l === graph.hoverLink,
    }) * da.trait;   // width of the 3D style, same ratios
  }
  if (rendered().epure) {   // thin, straight line; a hot line a bit more marked
    const w0 = linkTemp(l) >= 0.3 ? 0.9 : 0.35;
    return l === graph.hoverLink ? w0 + 0.5 : w0;
  }
  const outside = false; // width no longer moves on hover (it required a refresh: flicker)
  if (outside) return 0.3;
  // a hot line thickens (token --scene-trait-chaud: +35% at most on ink, more on pearl,
  // where light does not carry); the library line is only the soft heart of the beam
  // (filaments surround it, `updateBeams`): thinner, it thickens a bit when hot.
  const T = linkTemp(l);
  const w = (0.35 + 0.3 * Math.sqrt(Math.max(0, volume(l, l.msgs)))) * (1 + paletteScene().trait.chaud * T);
  return l === graph.hoverLink ? Math.min(2.6, w + 0.4) : Math.min(2.6, w);
}
