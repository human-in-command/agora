/*
 * Agora v2 — interface, network-cockpit-pure.js:
 * Pure state transitions and summary counters for the collapsible right-hand
 * cockpit panel (Layers / Shared threads) in the Network view.
 * Zero DOM, zero network; tested by tests/front/network-cockpit.test.mjs.
 */
import { DEFAULT_NETWORK_LAYERS } from './share-pure.js';

export const COCKPIT_TABS = Object.freeze(['layers', 'shared']);
export const COCKPIT_TAB_STORE = 'agora.network.cockpit_tab';
export const DEFAULT_COCKPIT_STATE = Object.freeze({ open: false, tab: 'layers' });

/** Normalizes a tab identifier; unknown values fall back to 'layers'. */
export function normalizeCockpitTab(tab) {
  return COCKPIT_TABS.includes(tab) ? tab : 'layers';
}

/**
 * Initial cockpit state on page load: always collapsed so the 3D scene and
 * top-right thread-creation dialog stay unobstructed, while remembering the
 * last selected tab.
 */
export function createCockpitState(storedTab = null) {
  return { open: false, tab: normalizeCockpitTab(storedTab) };
}

/** Toggles open/collapsed while keeping the selected tab. */
export function toggleCockpit(state) {
  const cur = state || DEFAULT_COCKPIT_STATE;
  return { open: !cur.open, tab: normalizeCockpitTab(cur.tab) };
}

/** Opens the panel on the chosen tab. */
export function selectCockpitTab(state, tab) {
  return { open: true, tab: normalizeCockpitTab(tab) };
}

/** Collapses the panel to the right-edge handle while preserving the tab. */
export function collapseCockpit(state) {
  const cur = state || DEFAULT_COCKPIT_STATE;
  return { open: false, tab: normalizeCockpitTab(cur.tab) };
}

/**
 * Number of layer toggles that differ from DEFAULT_NETWORK_LAYERS, used to show
 * a discreet indicator on the collapsed right-edge handle when a filter is active.
 */
export function activeLayerFilterCount(layers) {
  if (!layers || typeof layers !== 'object') return 0;
  let n = 0;
  for (const [k, def] of Object.entries(DEFAULT_NETWORK_LAYERS)) {
    if (k in layers && Boolean(layers[k]) !== def) n += 1;
  }
  return n;
}

/** Summary data rendered on the collapsed right-edge cockpit handle. */
export function cockpitHandleSummary(layers, sharedCount) {
  const count = Number.isFinite(sharedCount) ? Math.max(0, Math.floor(sharedCount)) : 0;
  return {
    sharedCount: count,
    filteredLayers: activeLayerFilterCount(layers),
  };
}

/** Reads the last selected tab from storage without throwing. */
export function readCockpitTab(storage) {
  try {
    return normalizeCockpitTab(storage ? storage.getItem(COCKPIT_TAB_STORE) : null);
  } catch (e) {
    return 'layers';
  }
}

/** Writes the selected tab to storage; returns false if storage is unavailable. */
export function writeCockpitTab(storage, tab) {
  try {
    if (!storage) return false;
    storage.setItem(COCKPIT_TAB_STORE, normalizeCockpitTab(tab));
    return true;
  } catch (e) {
    return false;
  }
}
