/*
 * Odea v2 — the user's interface, tool-icons.js:
 * the mark of each coding tool, as an SVG that takes the colors of the theme: `.f` is filled,
 * `.l` a line, `.c` carved out of the fill (css/machines.css). The drawings of the Network
 * view (network-icons.js), redrawn; a tool without one gets a ring.
 *
 * Native ES module, no build tool.
 */

const NS = 'http://www.w3.org/2000/svg';

const ray = [0, 1, 2, 3, 4, 5].map((i) => {
  const x = (Math.cos((i * Math.PI) / 6) * 56).toFixed(1);
  const y = (Math.sin((i * Math.PI) / 6) * 56).toFixed(1);
  return `M${-x} ${-y}L${x} ${y}`;
}).join('');
const corner = [0, 1, 2, 3, 4, 5].map((i) => {
  const a = -Math.PI / 2 + (i * Math.PI) / 3;
  return `${(58 * Math.cos(a)).toFixed(1)} ${(58 * Math.sin(a)).toFixed(1)}`;
});
const HEXAGON = `M${corner.join('L')}z`;
const FOLD = `M0 0L${corner[0]}M0 0L${corner[2]}M0 0L${corner[4]}`;

// [class, path, line width]
const RING = [['l', 'M46 0A46 46 0 1 1 -46 0A46 46 0 1 1 46 0z', 11]];
const DRAWINGS = {
  'claude-code': [['l', ray, 11]],
  'claude-desktop': [['l', ray, 11]],
  cursor: [['f', HEXAGON], ['c', FOLD, 7]],
  'cursor-agent': [['f', HEXAGON], ['c', FOLD, 7]],
  'cursor-ide': [['l', HEXAGON, 8], ['l', FOLD, 7]],
  zcode: [['f', 'M0-62L62 0L0 62L-62 0z'], ['c', 'M-19-20H19L-19 20H19', 11]],
  codex: [['f', 'M-30-54H30A24 24 0 0 1 54-30V30A24 24 0 0 1 30 54H-30A24 24 0 0 1-54 30V-30A24 24 0 0 1-30-54z'],
    ['c', 'M-28-22L-6 0L-28 22M6 24H30', 11]],
  gemini: [['f', 'M0-64Q8-8 64 0Q8 8 0 64Q-8 8-64 0Q-8-8 0-64z']],
  opencode: [['l', 'M-14-46H-44V46H-14M14-46H44V46H14', 13], ['f', 'M-13-18H13V18H-13z']],
  // Pi as the greek letter: a top bar over two legs
  pi: [['l', 'M-40-44H40M-20-44V48M20-44V48', 12]],
  // DeepSeek Harness as a lowercase d: a ring with a stem on the right
  dsh: [...RING, ['l', 'M34-54V54', 12]],
  vibe: [['f', 'M-56-48h22v20h22v20h24v-20h22v-20h22v96h-22v-46h-22v22h-24v-22h-22v46h-22z']],
  grok: [...RING, ['l', 'M-52 52L52-52', 11]],
};

/** Whether `tool` has a mark of its own. */
export const hasToolIcon = (tool) => Object.hasOwn(DRAWINGS, tool);

/** The mark of `tool` (its identifier), decorative: the name stands beside it. */
export function toolIcon(tool) {
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '-64 -64 128 128');
  svg.setAttribute('class', 'tool-icon');
  svg.setAttribute('aria-hidden', 'true');
  for (const [cssClass, d, width] of DRAWINGS[tool] || RING) {
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('class', cssClass);
    p.setAttribute('d', d);
    if (width) p.setAttribute('stroke-width', String(width));
    svg.appendChild(p);
  }
  return svg;
}
