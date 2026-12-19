/*
 * Odea v2 — the user's interface, network-filter-apply.js:
 * the quick filter applied to the drawn Network scene at each frame: who is shown, the
 * numbers of the filter bar, the fades of nodes and lines, and the reset of the highlight and
 * tooltip when a filter is clicked. Writes the sieve (network-sieve.js).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { FADE_MS } from './network-birth.js';
import { REDUCED, replayCut } from './network.js';
import { fadeIsland } from './network-plates.js';
import { fadeStep, filterCounts, heldSessions, inDisc, inWedge, keptForState, keptNodes, scheduledThreads, seatedCodes } from './network-filter-pure.js';
import { filterKinds, networkFilter } from './network-filter.js';
import { graph } from './network-graph.js';
import { hideTip } from './network-tips.js';
import { highlight } from './network-pointer.js';
import { linkMaterial } from './network-links.js';
import { linkShown, passes, sieve, veil } from './network-sieve.js';
import { repoG5 } from './network-g5-facts.js';
import { updateIslands } from './network-islands.js';

/** At each frame: who is shown, the numbers of the bar, the fades. */
export function applySieve(t) {
  // the clock, not the frames: a slow machine fades as long as a fast one
  const dt = t - sieve.t;
  sieve.t = t;
  const replaying = replayCut() !== null;
  const chosen = networkFilter(), active = chosen.size > 0 && !replaying;
  const scheduled = scheduledThreads(graph.sceneThreads), seated = seatedCodes(scheduled);
  const kinds = new Map();
  for (const n of graph.nodes.values()) if (n.sess) kinds.set(n, filterKinds(n.sess, seated));
  graph.filterBar.update(filterCounts([...kinds.values()]), replaying);
  if (chosen !== sieve.chosen || !active) {
    sieve.chosen = chosen;
    for (const m of [sieve.memory, sieve.seated, sieve.armed]) m.clear();
  }
  sieve.kept = null;
  let decks = null;
  if (active) {
    const matching = new Set(), waiting = new Set();
    decks = new Map();
    for (const [n, list] of kinds) {
      if (!list.some((k) => chosen.has(k))) continue;
      (keptForState(list, chosen) ? matching : waiting).add(n.id);
      decks.set(repoG5(n), (decks.get(repoG5(n)) || 0) + 1);
    }
    const armed = chosen.has('scheduled') ? scheduled.map((/** @type {any} */ x) => 't:' + x.id) : [];
    const [held, heldSeated, heldArmed] = [[sieve.memory, matching], [sieve.seated, waiting], [sieve.armed, armed]]
      .map(([memory, ids]) => heldSessions(/** @type {any} */ (memory), /** @type {any} */ (ids), Date.now(), graph.hoverNode ? graph.hoverNode.id : null));
    const links = [], anchors = [];
    for (const l of graph.links.values()) links.push({ from: l.source.id, to: l.target.id, session: !!l.source.sess });
    for (const n of graph.nodes.values()) if (n.humain && !n.invite && !n.teammate) anchors.push(n.id);
    sieve.kept = keptNodes(held, links, anchors, heldSeated, heldArmed);
  }
  const decksSig = decks ? [...decks].sort().join('|') : 'all';
  if (decksSig !== sieve.decksSig) { sieve.decksSig = decksSig; sieve.decks = decks; updateIslands(); }
  if (!sieve.kept && !sieve.shown.size && !sieve.veiling) return;

  const fade = REDUCED ? 0 : FADE_MS;
  for (const id of sieve.shown.keys()) if (!graph.nodes.has(id)) sieve.shown.delete(id);
  sieve.repos.clear();
  for (const n of graph.nodes.values()) {
    const target = passes(n.id) ? 1 : 0;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    // a node born hidden does not show at all
    const from = sieve.shown.get(n.id) ?? (!target && (!v || v.ne !== undefined) ? 0 : 1);
    const next = fadeStep(from, target, dt, fade);
    if (next === 1) sieve.shown.delete(n.id); else sieve.shown.set(n.id, next);
    if (n.sess) sieve.repos.set(repoG5(n), Math.max(sieve.repos.get(repoG5(n)) || 0, next));
  }
  for (const l of graph.links.values()) {
    const s = linkShown(l);
    const o = l.__lineObj;
    const step = s >= 1 ? undefined : Math.round(s * 8) / 8;
    if (step !== l.__shown) { l.__shown = step; if (o) o.material = linkMaterial(l); }
    // the library may have redone the line since
    if (o && !!o.userData.veiled !== s <= 0) { o.userData.veiled = s <= 0; veil(o, s <= 0); }
  }
  for (const o of graph.iles || []) {
    if (o.il) {
      const f = sieve.repos.get(o.il.repo) ?? (sieve.kept ? 0 : 1);
      o.grp.visible = f > 0;
      fadeIsland(o.opacities, (o.il.fade ?? 1) * f);
    } else if (o.perimeter) {
      const places = sieve.kept ? [...sieve.kept].map((id) => graph.nodes.get(id)).filter((n) => n && n.__g5).map((n) => n.__g5) : null;
      for (const x of o.grp.children) {
        const { quarter, disc } = x.userData;
        if (quarter) x.visible = !places || places.some((p) => inWedge(p, quarter));
        else if (disc) x.visible = !places || places.some((p) => inDisc(p, disc));
      }
    }
  }
  // one more pass once everything is back, to lift the last veils
  sieve.veiling = !!sieve.kept || sieve.shown.size > 0;
}

// A click on a filter: what was highlighted or explained may no longer be there.
addEventListener('odea:network-filter', () => {
  if (!graph.G) return;
  highlight(null);
  hideTip();
});
