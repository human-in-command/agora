/*
 * Odea v2 — interface, neighborhood-pure.js: who the Network view highlights when hovering a
 * node. Hovering a session or a human: them, their threads, and the other participants of
 * these threads (with the links of these threads). Hovering a thread: the thread and its
 * participants, its links only (unchanged). Thread nodes have an identifier `t:<id>`.
 *
 * Pure logic, no imports: tests/front/voisinage.test.mjs. Rendering: highlight() and
 * linkMaterial() of network-scene.js.
 */

// @ts-check

/**
 * @typedef {object} HoverLink
 * @property {string|{id: string}} source
 * @property {string|{id: string}} target
 */

/** @param {string} id @returns {boolean} */
const isThread = (id) => typeof id === 'string' && id.startsWith('t:');

/**
 * `liens`: [{source, target}] where source/target are identifiers or nodes ({id}). Returns
 * {noeuds: Set of identifiers, liens: Set of highlighted links (same objects as received)}.
 * @param {string} id
 * @param {HoverLink[]} links
 * @returns {{noeuds: Set<string>, liens: Set<HoverLink>}}
 */
export function hoverNeighborhood(id, links) {
  /** @param {string|{id: string}} x @returns {string} */
  const ident = (x) => /** @type {string} */ (x && typeof x === 'object' ? x.id : x);
  const nodeList = new Set([id]);
  /** @type {Set<HoverLink>} */
  const highlighted = new Set();
  const threads = new Set([id]);
  if (!isThread(id)) {
    for (const l of links) {
      if (ident(l.source) === id) threads.add(ident(l.target));
      else if (ident(l.target) === id) threads.add(ident(l.source));
    }
  }
  for (const l of links) {
    const s = ident(l.source); const t = ident(l.target);
    const must = isThread(id) ? (s === id || t === id) : (threads.has(s) || threads.has(t));
    if (!must) continue;
    highlighted.add(l);
    nodeList.add(s); nodeList.add(t);
  }
  return { noeuds: nodeList, liens: highlighted };
}
