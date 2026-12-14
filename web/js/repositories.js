/*
 * Agora v2 — the user's interface, repositories.js:
 * the "Projects" panel (the directory of repositories): versioned sheets (showable
 * and internal parts), pre-flight check, version history and rollback,
 * computed active agents, declared machine presences, canonical keys and forge host
 * aliases. The addresses and the stored names keep "repositories"; the screen is reached
 * at /projects.
 *
 * Visual primitives live in repositories-shared.js; catalog grid & drawers live in
 * repositories-catalog.js; read-only & presence detail cards live in repositories-cards.js;
 * mandate & services live in repositories-governance.js; sheet edit, history, keys, and
 * creation forms live in repositories-forms.js.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, errorBox, h } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { spacePills, nextProjectSpaces, contextLabels, projectSpaceLabel, unfilteredPath } from './context-filter-pure.js';
import { refreshSpaces } from './context-filter.js';
import {
  cardHeading,
  cardMachines,
  filterCounts,
  formatActivitySummary,
  mergeWhoHandlesResults,
  placeRepositories,
  projectLaunchPrefill,
  repoBadges,
  sheetlessId,
} from './repositories-pure.js';
import { openNewThread } from './participants.js';
import { badgeLabel, pill, renderHostChip, renderMandatePill } from './repositories-shared.js';
import { createRepositoriesCatalog } from './repositories-catalog.js';
import { createRepositoriesCards } from './repositories-cards.js';
import { createRepositoriesGovernance } from './repositories-governance.js';
import { createRepositoriesForms } from './repositories-forms.js';

let overview = null;          // last GET /api/v3/ui/projects
let selectedId = null;        // currently selected repository id
let detail = null;            // last GET /api/v3/ui/projects/{id}
let activeFilter = 'all';     // all | active | to_review | stale | archived
let searchQuery = '';
let mode = 'view';            // view | edit | history | keys | create
let previewVersion = null;    // selected historical version number in history mode
let showAliases = false;      // forge aliases drawer open
let showSpaces = false;       // spaces manager drawer open
let spacesList = [];          // last GET /api/v3/ui/spaces
let renamingSpaceKey = null;  // space key currently being renamed inline
let pendingDeleteSpace = null; // { key, label, why } after 409 space_in_use
let preflightResult = null;   // { ok, issues } or null
let feedbackMsg = null;       // { text, tone } or null
let machinesOverview = null;  // last GET /api/v3/machines: what each machine declares
let sheetless = [];           // the declared repositories no project claims
let selectedKey = null;       // currently selected project without a sheet ("machine|key")
let target = null;            // what the address asks to open, until the next read
let targetPending = false;    // true when askProject() was invoked for a route navigation
let createDraft = null;       // where the creation form starts (a project without a sheet)
let whoHandlesQuery = '';     // topic last answered by GET /api/v3/projects/who-handles
let whoHandlesData = null;    // last { topic, results, hint } response
let whoHandlesTimer = null;   // debounce timer handle
let whoHandlesSeq = 0;        // monotonic request counter to ignore stale responses
let repoServices = [];        // last GET /api/v3/ui/services?repository_id={id}
let showServiceForm = false;  // inline draft creation form open
let showMandateForm = false;  // inline mandate grant/edit form open

/**
 * What the address of the screen asks to open (`projectsTarget`): applied at the
 * next read.
 */
export function askProject(wanted) {
  target = wanted;
  targetPending = true;
}

function setFeedback(text, tone = 'ok') {
  feedbackMsg = text ? { text, tone } : null;
}

export async function loadRepositories(opts) {
  const root = $('#view-depots');
  if (!root) return;
  let directory;
  let machines;
  let spacesRes;
  try {
    // Without the machines (unreadable, or nothing declared yet), the sheet shows the
    // presences alone: nothing to approve is drawn.
    [directory, machines, spacesRes] = await Promise.all([
      api('GET', '/api/v3/ui/projects', undefined, opts),
      api('GET', '/api/v3/machines', undefined, opts).catch(() => null),
      api('GET', unfilteredPath('/api/v3/ui/spaces'), undefined, opts).catch(() => ({ items: [] })),
    ]);
  } catch (e) {
    clear(root);
    root.appendChild(errorBox(e));
    return;
  }
  overview = directory;
  machinesOverview = machines;
  spacesList = (spacesRes && Array.isArray(spacesRes.items)) ? spacesRes.items : [];
  ({ sheetless } = placeRepositories((overview && overview.items) || [],
    (machines && machines.machines) || []));
  if (targetPending) {
    const wanted = target;
    target = null;
    targetPending = false;
    mode = 'view';
    // A project's own sheet is not a list: it opens even when the filter keeps it out of it.
    if (wanted && wanted.id !== undefined) {
      selectedId = wanted.id;
      selectedKey = null;
    } else if (wanted && wanted.key !== undefined
      && sheetless.some((d) => d.machine === wanted.machine && d.key === wanted.key)) {
      selectedId = null;
      selectedKey = sheetlessId(wanted.machine, wanted.key);
    } else {
      selectedId = null;
      selectedKey = null;
    }
  }
  // A project without a sheet that the machine no longer declares leaves the selection.
  if (selectedKey !== null && !sheetless.some((d) => sheetlessId(d.machine, d.key) === selectedKey)) {
    selectedKey = null;
  }
  // The selected project stays even when the filter keeps it out of the list (just created
  // or retagged for the other context, or opened by its link): its sheet is read unfiltered.
  if (selectedId !== null) {
    await refreshDetail(selectedId, opts);
    if (!detail) selectedId = null;
  } else {
    detail = null;
  }
  render();
}

async function refreshDetail(repoId, opts) {
  try {
    const [repoData, servicesData] = await Promise.all([
      api('GET', unfilteredPath(`/api/v3/ui/projects/${repoId}`), undefined, opts),
      api('GET', unfilteredPath(`/api/v3/ui/services?repository_id=${repoId}`), undefined, opts)
        .catch(() => ({ items: [] })),
    ]);
    detail = repoData;
    repoServices = (servicesData && servicesData.items) || [];
  } catch (e) {
    detail = null;
    repoServices = [];
  }
}

async function selectRepo(repoId) {
  selectedId = repoId;
  selectedKey = null;
  mode = 'view';
  previewVersion = null;
  preflightResult = null;
  showServiceForm = false;
  showMandateForm = false;
  feedbackMsg = null;
  await refreshDetail(repoId);
  render();
}

function selectSheetless(id) {
  selectedKey = id;
  selectedId = null;
  mode = 'view';
  previewVersion = null;
  preflightResult = null;
  showMandateForm = false;
  feedbackMsg = null;
  detail = null;
  createDraft = sheetless.find((d) => sheetlessId(d.machine, d.key) === id) || null;
  render();
}

function backToGrid() {
  selectedId = null;
  selectedKey = null;
  detail = null;
  createDraft = null;
  mode = 'view';
  previewVersion = null;
  preflightResult = null;
  showMandateForm = false;
  feedbackMsg = null;
  render();
}

// The selector's refresh goes first: it reloads the spaces and falls back to `all` when the
// active space was just deleted, so the list is never read with a key the server rejects.
const reloadAfterSpacesChange = async () => {
  await refreshSpaces();
  await loadRepositories();
};

function renderZdrPill(repo) {
  if (!repo || repo.client_zdr !== true) return null;
  return h('span', { class: 'rp-pill rp-zdr-pill', title: tp('repos.client_zdr_tip'), text: tp('repos.client_zdr') });
}

function activeWhoHandlesFor(query) {
  const q = String(query || '').trim();
  if (!q || !whoHandlesData || whoHandlesQuery !== q) return null;
  return whoHandlesData;
}

function visibleRepositories(items, filter, query) {
  return mergeWhoHandlesResults(items, activeWhoHandlesFor(query), filter, query);
}

// One click on a space pill (or "All") saves the project's spaces on the server.
async function setContextTags(repo, clickedKey) {
  const payload = nextProjectSpaces(repo.spaces, repo.all_spaces, clickedKey, spacesList);
  try {
    const updated = await api('PUT', `/api/v3/ui/projects/${repo.id}/spaces`, payload);
    const next = Array.isArray(updated && updated.spaces) ? updated.spaces : [];
    const nextAll = !!(updated && updated.all_spaces);
    repo.spaces = next;
    repo.all_spaces = nextAll;
    if (detail && detail.id === repo.id) {
      detail.spaces = next;
      detail.all_spaces = nextAll;
    }
    const inList = overview && Array.isArray(overview.items) && overview.items.find((x) => x.id === repo.id);
    if (inList) {
      inList.spaces = next;
      inList.all_spaces = nextAll;
    }
    setFeedback('');
    // Refresh space counts in the background without optimistic state.
    api('GET', unfilteredPath('/api/v3/ui/spaces')).then((res) => {
      if (res && Array.isArray(res.items)) {
        spacesList = res.items;
        render();
      }
    }).catch(() => {});
  } catch (e) {
    setFeedback((e.body && e.body.why) || e.message, 'bad');
  }
  render();
}

// The controls of a project card or its sheet, in one row: the space pills (+ "All"),
// then its compliance marks ("Client ZDR", plus "No supervised subscription" on the sheet).
// Two aria groups on purpose: spaces read as spaces, compliance as compliance.
function renderContextTags(repo, onSheet = false) {
  const spaceGroup = h('span', { class: 'rp-ctx-tags', role: 'group', 'aria-label': contextLabels().tag_group },
    ...spacePills(repo.spaces, repo.all_spaces, spacesList).map((p) => h('button', {
      class: 'rp-ctx-pill' + (p.on ? ' on' : ''), type: 'button', 'aria-pressed': p.on ? 'true' : 'false',
      'data-space-key': p.key,
      onclick: (ev) => { ev.stopPropagation(); setContextTags(repo, p.key); },
      onkeydown: (ev) => ev.stopPropagation(),
    }, h('span', { class: 'rp-ctx-check', 'aria-hidden': 'true', text: p.on ? '✓' : '+' }), p.label)));
  const policy = [renderClientZdrSwitch(repo), onSheet ? renderMarkSwitch(repo, 'no_supervised') : null].filter(Boolean);
  const policyGroup = policy.length ? h('span', { class: 'rp-policy-tags', role: 'group', 'aria-label': tp('repos.zdr_badge') }, ...policy) : null;
  return h('span', { class: 'rp-card-controls' }, spaceGroup, policyGroup);
}

// One click on "Client ZDR" or "No supervised subscription" turns that mark of the project
// on or off.
async function setProjectMark(repo, field) {
  const path = field.replace('_', '-');
  try {
    const updated = await api('PUT', `/api/v3/ui/projects/${repo.id}/${path}`, { [field]: repo[field] !== true });
    const next = updated && updated[field] === true;
    repo[field] = next;
    if (detail && detail.id === repo.id) detail[field] = next;
    const inList = overview && Array.isArray(overview.items) && overview.items.find((x) => x.id === repo.id);
    if (inList) inList[field] = next;
    setFeedback('');
  } catch (e) {
    setFeedback((e.body && e.body.why) || e.message, 'bad');
  }
  render();
}

function renderMarkSwitch(repo, field) {
  const on = repo[field] === true;
  return h('button', {
    class: 'rp-policy-pill' + (on ? ' on' : ''), type: 'button', 'aria-pressed': on ? 'true' : 'false',
    title: tp(`repos.${field}_tip`),
    onclick: (ev) => { ev.stopPropagation(); setProjectMark(repo, field); },
    onkeydown: (ev) => ev.stopPropagation(),
  }, h('span', { class: 'rp-policy-check', 'aria-hidden': 'true', text: on ? '✓' : '+' }), tp(`repos.${field}`));
}

// Not offered on a project that is only personal: it has no client.
function renderClientZdrSwitch(repo) {
  const sp = Array.isArray(repo.spaces) ? repo.spaces : [];
  if (repo.client_zdr !== true && repo.all_spaces !== true && sp.length === 1 && sp[0] === 'personal') return null;
  return renderMarkSwitch(repo, 'client_zdr');
}

// The read-only space label of a card header (All, or resolved space labels), in the
// accent tint (ZDR marks carry the warn tint); nothing when the project carries no space.
function renderContextLabel(repo) {
  const text = projectSpaceLabel(repo && repo.spaces, repo && repo.all_spaces, spacesList);
  return text ? h('span', { class: 'rp-pill rp-ctx-label', title: contextLabels().tag_group, text }) : null;
}

function scheduleWhoHandlesSearch(query) {
  if (whoHandlesTimer) {
    clearTimeout(whoHandlesTimer);
    whoHandlesTimer = null;
  }
  const q = String(query || '').trim();
  if (q.length < 2) {
    whoHandlesQuery = '';
    whoHandlesData = null;
    return;
  }
  const seq = ++whoHandlesSeq;
  whoHandlesTimer = setTimeout(async () => {
    whoHandlesTimer = null;
    try {
      const res = await api('GET', `/api/v3/projects/who-handles?topic=${encodeURIComponent(q)}`);
      if (seq !== whoHandlesSeq || String(searchQuery || '').trim() !== q) return;
      whoHandlesQuery = q;
      whoHandlesData = res;
      const gridHost = $('#rp-catalog-body');
      if (gridHost) {
        clear(gridHost);
        const filtered = visibleRepositories((overview && overview.items) || [], activeFilter, searchQuery);
        catalog.renderCatalogBody(gridHost, filtered, searchQuery);
      }
    } catch (_) {
      // Local filtering remains active if who-handles fails.
    }
  }, 200);
}

function openThreadForProject(repo) {
  const machinesList = (machinesOverview && machinesOverview.machines) || [];
  openNewThread(projectLaunchPrefill(repo, machinesList));
}

const viewCtx = {
  getOverview: () => overview,
  getMachinesOverview: () => machinesOverview,
  getSpacesList: () => spacesList,
  getSheetless: () => sheetless,
  getSelectedId: () => selectedId,
  setSelectedId: (id) => { selectedId = id; },
  getSelectedKey: () => selectedKey,
  setSelectedKey: (k) => { selectedKey = k; },
  getActiveFilter: () => activeFilter,
  setActiveFilter: (f) => { activeFilter = f; },
  getSearchQuery: () => searchQuery,
  setSearchQuery: (q) => { searchQuery = q; },
  getRenamingSpaceKey: () => renamingSpaceKey,
  setRenamingSpaceKey: (k) => { renamingSpaceKey = k; },
  getPendingDeleteSpace: () => pendingDeleteSpace,
  setPendingDeleteSpace: (v) => { pendingDeleteSpace = v; },
  getCreateDraft: () => createDraft,
  getPreviewVersion: () => previewVersion,
  setPreviewVersion: (v) => { previewVersion = v; },
  getPreflightResult: () => preflightResult,
  setPreflightResult: (v) => { preflightResult = v; },
  getFeedbackMsg: () => feedbackMsg,
  getRepoServices: () => repoServices,
  getShowServiceForm: () => showServiceForm,
  setShowServiceForm: (v) => { showServiceForm = v; },
  getShowMandateForm: () => showMandateForm,
  setShowMandateForm: (v) => { showMandateForm = v; },
  setDetail: (d) => { detail = d; },
  setMode: (m) => { mode = m; },
  setFeedback,
  activeWhoHandlesFor,
  visibleRepositories,
  scheduleWhoHandlesSearch,
  reloadAfterSpacesChange,
  loadRepositories,
  refreshDetail,
  selectRepo,
  selectSheetless,
  openThreadForProject,
  renderZdrPill,
  renderContextLabel,
  renderContextTags,
  render,
};

const catalog = createRepositoriesCatalog(viewCtx);
const cards = createRepositoriesCards(viewCtx);
const governance = createRepositoriesGovernance(viewCtx);
const forms = createRepositoriesForms(viewCtx);

function render() {
  const root = $('#view-depots');
  if (!root) return;
  clear(root);

  const items = (overview && overview.items) || [];
  // The Work / Personal filter applies on the server: items and summary come filtered.
  const scoped = items;
  const summary = (overview && overview.summary) || {};
  const counts = filterCounts(scoped);
  const visible = mergeWhoHandlesResults(scoped, activeWhoHandlesFor(searchQuery), activeFilter, searchQuery);
  const inDetail = mode === 'create' || selectedId !== null || selectedKey !== null;

  const header = h('div', { class: 'rp-head' },
    h('div', { class: 'rp-head-left' },
      h('h1', { class: 'rp-title', text: tp('repos.title') }),
      h('span', { class: 'rp-sub', text: tp('repos.summary', {
        total: summary.total || 0,
        review: summary.to_review || 0,
        stale: summary.stale || 0,
      }) }),
    ),
    h('div', { class: 'rp-head-actions' },
      h('button', {
        class: `btn${showSpaces ? ' primary' : ''}`,
        type: 'button',
        text: `${tp('repos.spaces')} (${spacesList.length})`,
        onclick: () => {
          showSpaces = !showSpaces;
          renamingSpaceKey = null;
          pendingDeleteSpace = null;
          render();
        },
      }),
      h('button', {
        class: `btn${showAliases ? ' primary' : ''}`,
        type: 'button',
        text: `${tp('repos.forge_aliases')} (${((overview && overview.forge_aliases) || []).length})`,
        onclick: () => { showAliases = !showAliases; render(); },
      }),
      h('button', {
        class: `btn rp-btn-subtle${mode === 'create' ? ' primary' : ''}`,
        type: 'button',
        title: tp('repos.new_repo_help'),
        text: tp('repos.new_repo_manual'),
        onclick: () => {
          if (mode === 'create') {
            mode = 'view';
          } else {
            createDraft = null;
            mode = 'create';
          }
          preflightResult = null;
          feedbackMsg = null;
          render();
        },
      }),
    ),
  );

  root.appendChild(header);
  if (showSpaces) root.appendChild(catalog.renderSpacesManager());
  if (showAliases) root.appendChild(catalog.renderForgeAliases());

  if (inDetail) {
    const backBar = h('div', { class: 'rp-back-bar' },
      h('button', {
        class: 'btn rp-back-btn',
        type: 'button',
        text: tp('repos.back_to_projects'),
        onclick: backToGrid,
      }),
    );
    root.appendChild(h('div', { class: 'rp-main' }, backBar, renderMainPane()));
    return;
  }

  root.appendChild(catalog.renderCatalog(visible, counts));
}

function renderMainPane() {
  if (mode === 'create') return forms.renderCreateForm();
  if (selectedKey !== null) return cards.renderSheetlessPane();
  if (!detail) {
    return h('div', { class: 'empty', text: tp('repos.select_prompt') });
  }
  const top = renderDetailHeader(detail);
  const banner = feedbackMsg
    ? h('div', { class: `rp-banner rp-tone-${feedbackMsg.tone}`, role: 'status', text: feedbackMsg.text })
    : null;

  let body;
  if (mode === 'edit') body = forms.renderEditForm(detail);
  else if (mode === 'history') body = forms.renderHistory(detail);
  else if (mode === 'keys') body = forms.renderKeysForm(detail);
  else body = renderDetailView(detail);

  return h('div', { class: 'rp-detail' }, top, banner, body);
}

function renderDetailHeader(repo) {
  const badges = repoBadges(repo);
  const versionsCount = (repo.versions && repo.versions.length) || repo.current_version || 0;
  const actText = formatActivitySummary(repo, tn);
  const hosts = cardMachines(repo, (machinesOverview && machinesOverview.machines) || []);
  return h('div', { class: 'rp-detail-head' },
    h('div', { class: 'rp-detail-titles' },
      h('h2', { class: 'rp-detail-h2', text: cardHeading(repo) }),
      h('div', { class: 'rp-detail-sub' },
        h('code', { text: repo.display_name }),
        ...hosts.map((host) => renderHostChip(host.machine, host.online, host.path)),
        renderContextTags(repo, true),
        renderMandatePill(repo),
        renderZdrPill(repo),
        actText ? pill(actText, (repo.activity && repo.activity.live_sessions > 0) ? 'live' : 'muted') : null,
        ...badges.map((b) => pill(badgeLabel(b.kind), b.tone)),
      ),
    ),
    h('div', { class: 'rp-detail-actions' },
      h('button', {
        class: 'btn primary',
        type: 'button',
        text: tp('repos.open_thread'),
        onclick: () => openThreadForProject(repo),
      }),
      h('button', {
        class: `btn${mode === 'view' ? ' primary' : ''}`,
        type: 'button',
        text: tp('repos.tab_sheet'),
        onclick: () => { mode = 'view'; preflightResult = null; render(); },
      }),
      h('button', {
        class: `btn${mode === 'edit' ? ' primary' : ''}`,
        type: 'button',
        text: tp('repos.btn_edit'),
        onclick: () => { mode = 'edit'; preflightResult = null; render(); },
      }),
      repo.current_version > 0 ? h('button', {
        class: 'btn',
        type: 'button',
        text: tp('repos.btn_verify'),
        onclick: async () => {
          try {
            detail = await api('POST', `/api/v3/ui/projects/${repo.id}/verify`, {});
            setFeedback(tp('repos.verified_ok'), 'ok');
            await loadRepositories();
          } catch (e) {
            setFeedback((e.body && e.body.why) || e.message, 'bad');
            render();
          }
        },
      }) : null,
      h('button', {
        class: `btn${mode === 'history' ? ' primary' : ''}`,
        type: 'button',
        text: `${tp('repos.tab_history')} (${versionsCount})`,
        onclick: () => {
          mode = 'history';
          previewVersion = (repo.versions && repo.versions[0] && repo.versions[0].version) || null;
          render();
        },
      }),
      h('button', {
        class: `btn${mode === 'keys' ? ' primary' : ''}`,
        type: 'button',
        text: tp('repos.tab_keys'),
        onclick: () => { mode = 'keys'; render(); },
      }),
    ),
  );
}

function renderDetailView(repo) {
  return h('div', { class: 'rp-sections' },
    cards.renderDriftsCard(repo),
    cards.renderActiveAgentsCard(repo),
    cards.renderShowableCard(repo),
    cards.renderInternalCard(repo),
    governance.renderMandateCard(repo),
    cards.renderMachinesCard(repo),
    governance.renderServicesCard(repo),
  );
}

// A filter change rereads: the server filters the projects.
addEventListener('agora:context-filter', () => { if ($('#view-depots') && overview) loadRepositories(); });
