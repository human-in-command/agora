/*
 * Odea v2 — the user's interface, network-caption.js:
 * the legend of the Network view: thresholds, repository dots and the color choice of a
 * repository. Owner of the legend elements (`graph.legend*`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, appendAll, clear, h } from './core.js';
import { LIVELINESS, tierAge } from './network-pure.js';
import { SLOT_COLORS, repoColor, repoSlot } from './network.js';
import { freeColor, repoBase } from './tints-pure.js';
import { graph } from './network-graph.js';
import { hasActiveSharing } from './share-pure.js';
import { tp } from './i18n-pure.js';

/**
 * Recenters the legend: the real thresholds of window.thresholds, and the dots of
 * repositories present in the period.
 */
export function updateCaption(sessions, ov = graph.dernierOv) {
  if (!graph.legendAct) return;
  if (sessions) graph.dernieresSessions = sessions;
  const thr = graph.thr || {};
  const fmt = (m) => (m != null && m >= 60 && m % 60 === 0)
    ? `≤ ${m / 60} h` : `≤ ${m != null ? m : '?'} min`;
  // the age at which recency alone passes each liveliness threshold.
  const act = thr.thread_active_min != null ? thr.thread_active_min : 10;
  const idle = thr.thread_idle_min != null ? thr.thread_idle_min : 60;
  graph.legendAct.textContent = fmt(Math.round(tierAge(LIVELINESS.actif, act, idle)));
  graph.legendPause.textContent = fmt(Math.round(tierAge(LIVELINESS.pause, act, idle)));
  updateCaptionRepos(sessions || []);
  if (graph.legendEquipe) graph.legendEquipe.hidden = !hasActiveSharing(ov);
}

/**
 * The "color = repository" dots: one per present repository, in its scene color. A click
 * opens (or closes) the choice of its color, under the line (before, a click moved to the
 * next palette slot).
 */
function updateCaptionRepos(sessions) {
  if (!graph.legendDepots) return;
  const byRepo = new Map();
  for (const s of sessions) {
    if (!s.repo || byRepo.has(s.repo)) continue;
    byRepo.set(s.repo, { slot: s.color_slot, hex: freeColor(s.color_hex) });
  }
  const repos = [...byRepo.keys()].sort();
  if (graph.legendChoix && !byRepo.has(graph.legendChoix)) graph.legendChoix = null;
  const sig = [graph.legendChoix || '',
    ...repos.map((r) => `${r}:${byRepo.get(r).slot}:${byRepo.get(r).hex}`)].join('|');
  if (sig === graph.legendDepotsSig) return;
  graph.legendDepotsSig = sig;
  const toggle = (repo) => {
    graph.legendChoix = graph.legendChoix === repo ? null : repo;
    updateCaptionRepos(graph.dernieresSessions || []);
  };
  appendAll(clear(graph.legendDepots), repos.map((repo) => {
    const { slot, hex } = byRepo.get(repo);
    const b = h('button', { class: 'lg-repo', type: 'button', title: tp('net.repo_color_tip', { repo }),
      'aria-expanded': graph.legendChoix === repo ? 'true' : 'false' },
      h('span', { class: 'lg-dot', 'aria-hidden': 'true', style: `background:${repoColor(slot, hex)}` }),
      repo);
    b.addEventListener('click', () => toggle(repo));
    return b;
  }));
  const el = graph.legendChoixEl;
  el.hidden = !graph.legendChoix;
  clear(el);
  if (graph.legendChoix) {
    el.setAttribute('aria-label', tp('net.repo_color_aria', { repo: graph.legendChoix }));
    appendAll(el, colorChoice(graph.legendChoix, byRepo.get(graph.legendChoix), toggle));
  }
}

/**
 * The choice of a repository color: palette slots, then "other…", which opens the native
 * color picker. A slot sets `slot` (and erases the free color: back to the palette),
 * "other…" sets `color`: the interface route; the view rereads through the action signal
 * and repaints everything. The choice closes once set.
 */
function colorChoice(repo, { slot, hex }, toggle) {
  const n = SLOT_COLORS.length;
  const putDown = async (body, b) => {
    try {
      await api('PUT', '/api/v3/ui/network/color', { repo, ...body });
      toggle(repo);
    } catch (e) {
      if (e.status === 401) return;   // the code screen is already there
      const title = b.title;
      b.classList.add('err');
      b.title = (e.body && e.body.why) || e.message || tp('net.color_err');
      setTimeout(() => { b.classList.remove('err'); b.title = title; }, 1600);
    }
  };
  const slots = SLOT_COLORS.map((_, i) => {
    const b = h('button', { class: 'lg-slot', type: 'button', title: tp('net.swatch_tip', { n: i + 1 }),
      'aria-pressed': !hex && Number.isInteger(slot) && ((slot % n) + n) % n === i ? 'true' : 'false',
      style: `background:${repoSlot(i)}` });
    b.addEventListener('click', () => putDown({ slot: i }, b));
    return b;
  });
  // The native picker: an invisible field, opened by "other…"; it starts from the current
  // color of the repository (its free color, or that of its slot).
  const entry = h('input', { class: 'lg-other-in', type: 'color', tabindex: '-1', 'aria-hidden': 'true',
    value: hex || repoBase({ slot }) || SLOT_COLORS[0] });
  const other = h('button', { class: 'lg-other', type: 'button', 'aria-pressed': hex ? 'true' : 'false',
    title: hex ? tp('net.custom_color_tip', { hex }) : tp('net.color_other_tip') },
    h('span', { class: `lg-other-dot${hex ? '' : ' arc'}`, 'aria-hidden': 'true',
      style: hex ? `background:${repoColor(slot, hex)}` : null }),
    tp('net.color_other'));
  other.addEventListener('click', () => {
    try { entry.showPicker(); } catch (e) { entry.click(); }
  });
  entry.addEventListener('change', () => {
    const c = freeColor(entry.value);
    if (c && c !== hex) putDown({ color: c }, other);
  });
  return [h('span', { class: 'lg-choice-name', text: `${repo} :` }), ...slots, other, entry];
}
