/*
 * Agora v2 — the user's interface, repositories.js:
 * the "Projects" panel (the directory of repositories): versioned sheets (showable
 * and internal parts), pre-flight check, version history and rollback,
 * computed active agents, declared machine
 * presences, canonical keys and forge host aliases. The addresses and the stored
 * names keep "repositories"; the screen is reached at /projects.
 *
 * A project is approved on a machine here, on its sheet, under the machine: the
 * repositories its tools declare that meet the presence of the project
 * (`projectMachines`), each with its box, its ZDR toggle and "Ignore". A
 * declared repository that no project claims is listed too, without a sheet, so
 * that nothing declared on a machine stays without a place to be approved.
 * The lines are those of the Machines screen (machines.js), the action the same.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, errorBox, h, when } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { spacePills, nextProjectSpaces, contextLabels, projectSpaceLabel, unfilteredPath } from './context-filter-pure.js';
import { refreshSpaces } from './context-filter.js';
import {
  FILTERS,
  activeMandate,
  cardHeading,
  cardShortHeading,
  cardMachines,
  filterCounts,
  filterRepositories,
  formatActivitySummary,
  formatMarkReason,
  formatPreflightIssue,
  formatReferenceLines,
  joinLines,
  measuredPresenceRows,
  mergeWhoHandlesResults,
  parseLines,
  parseReferenceLines,
  placeRepositories,
  projectLaunchPrefill,
  projectMachines,
  repoActivityScore,
  repoBadges,
  revokedMandates,
  serviceExposureSummary,
  serviceStateTone,
  sheetlessId,
} from './repositories-pure.js';
import { repoLine, sectionIgnores, tagConnector } from './machines.js';
import { repoSlot, trustedRoots } from './machines-pure.js';
import { openNewThread } from './participants.js';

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
let claimed = new Map();      // "machine|key" -> the project a declared repository belongs to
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

function badgeLabel(kind) {
  return tp(`repos.badge_${kind}`);
}

function pill(text, tone = 'muted') {
  return h('span', { class: `rp-pill rp-tone-${tone}`, text });
}

function formatDateShort(iso) {
  if (!iso) return '—';
  return when(iso) || iso.slice(0, 10);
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
  ({ claimed, sheetless } = placeRepositories((overview && overview.items) || [],
    (machines && machines.machines) || []));
  const items = (overview && overview.items) || [];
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

function renderHostChip(machine, online, path = '') {
  const stateLabel = online ? tp('repos.machine_online') : tp('repos.machine_offline');
  const text = online ? machine : tp('repos.machine_offline_badge', { machine });
  const titleParts = [`${machine} — ${stateLabel}`];
  if (path) titleParts.push(path);
  return h('span', {
    class: `rp-host-chip ${online ? 'rp-host-online' : 'rp-host-offline'}`,
    title: titleParts.join('\n'),
  },
    h('span', { class: 'rp-dot', 'aria-hidden': 'true' }),
    text,
  );
}

function renderZdrPill(repo) {
  if (repo && repo.client_zdr === true) {
    return h('span', { class: 'rp-pill rp-zdr-pill', title: tp('repos.client_zdr_tip'), text: tp('repos.client_zdr') });
  }
  if (!repo || repo.zdr_required !== true) return null;
  return h('span', {
    class: 'rp-pill rp-zdr-pill',
    title: tp('repos.zdr_tip'),
    text: tp('repos.zdr_badge'),
  });
}

function renderMandatePill(repo) {
  const m = activeMandate(repo);
  if (!m) return null;
  return h('span', {
    class: 'rp-pill rp-tone-accent',
    title: m.scope,
    text: tp('repos.mandate_badge'),
  });
}

function renderMatchPill(match) {
  if (!match) return null;
  if (match.kind === 'handles') return pill(tp('repos.match_handles'), 'live');
  if (match.kind === 'referred') {
    const by = (match.referred_by || []).join(', ');
    return pill(by ? tp('repos.match_referred', { by }) : tp('repos.match_referred_short'), 'accent');
  }
  if (match.kind === 'out_of_scope') return pill(tp('repos.match_out_of_scope'), 'muted');
  return null;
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
        renderCatalogBody(gridHost, filtered, searchQuery);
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

  if (showSpaces) {
    root.appendChild(renderSpacesManager());
  }

  if (showAliases) {
    root.appendChild(renderForgeAliases());
  }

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

  root.appendChild(renderCatalog(visible, counts));
}

function renderSpacesManager() {
  const msgEl = h('div', { class: 'rp-inline-msg' });
  const labelInput = h('input', {
    class: 'rp-input',
    type: 'text',
    placeholder: tp('repos.space_new_ph'),
    'aria-label': tp('repos.space_new_ph'),
  });

  // The selector's refresh goes first: it reloads the spaces and falls back to `all` when the
  // active space was just deleted, so the list is never read with a key the server rejects.
  const reloadAfterSpacesChange = async () => {
    await refreshSpaces();
    await loadRepositories();
  };

  const createForm = h('form', {
    class: 'rp-alias-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      msgEl.textContent = '';
      const label = labelInput.value.trim();
      if (!label) return;
      try {
        await api('POST', '/api/v3/ui/spaces', { label });
        labelInput.value = '';
        pendingDeleteSpace = null;
        await reloadAfterSpacesChange();
      } catch (e) {
        msgEl.textContent = (e.body && e.body.why) || e.message;
      }
    },
  },
    labelInput,
    h('button', { class: 'btn primary', type: 'submit', text: tp('repos.add') }),
  );

  const confirmBanner = pendingDeleteSpace ? h('div', { class: 'rp-banner rp-tone-bad', role: 'alert' },
    h('span', { text: pendingDeleteSpace.why }),
    h('div', { class: 'rp-head-actions' },
      h('button', {
        class: 'btn rp-btn-sm',
        type: 'button',
        text: tp('repos.space_delete_confirm'),
        onclick: async () => {
          const targetKey = pendingDeleteSpace.key;
          msgEl.textContent = '';
          try {
            await api('DELETE', `/api/v3/ui/spaces/${encodeURIComponent(targetKey)}?confirm=true`);
            pendingDeleteSpace = null;
            await reloadAfterSpacesChange();
          } catch (e) {
            msgEl.textContent = (e.body && e.body.why) || e.message;
          }
        },
      }),
      h('button', {
        class: 'btn rp-btn-sm',
        type: 'button',
        text: tp('repos.space_cancel'),
        onclick: () => { pendingDeleteSpace = null; render(); },
      }),
    ),
  ) : null;

  const list = h('ul', { class: 'rp-alias-list' }, ...spacesList.map((sp) => {
    if (renamingSpaceKey === sp.key) {
      const editIn = h('input', {
        class: 'rp-input',
        type: 'text',
        value: sp.label,
        'aria-label': tp('repos.space_rename'),
      });
      return h('li', { class: 'rp-alias-row' },
        h('form', {
          class: 'rp-alias-form',
          onsubmit: async (ev) => {
            ev.preventDefault();
            msgEl.textContent = '';
            const nextLabel = editIn.value.trim();
            if (!nextLabel) return;
            try {
              await api('PATCH', `/api/v3/ui/spaces/${encodeURIComponent(sp.key)}`, { label: nextLabel });
              renamingSpaceKey = null;
              await reloadAfterSpacesChange();
            } catch (e) {
              msgEl.textContent = (e.body && e.body.why) || e.message;
            }
          },
        },
          editIn,
          h('button', { class: 'btn primary rp-btn-sm', type: 'submit', text: tp('repos.space_save') }),
          h('button', {
            class: 'btn rp-btn-sm',
            type: 'button',
            text: tp('repos.space_cancel'),
            onclick: () => { renamingSpaceKey = null; render(); },
          }),
        ),
      );
    }

    return h('li', { class: 'rp-alias-row' },
      h('strong', { text: sp.label }),
      h('span', { class: 'rp-muted', text: tp('repos.space_projects', { n: sp.project_count || 0 }) }),
      sp.is_default ? h('span', { class: 'rp-pill', text: tp('repos.space_default') }) : null,
      h('button', {
        class: 'btn rp-btn-sm',
        type: 'button',
        text: tp('repos.space_rename'),
        onclick: () => { renamingSpaceKey = sp.key; pendingDeleteSpace = null; render(); },
      }),
      sp.is_default ? null : h('button', {
        class: 'btn rp-btn-sm',
        type: 'button',
        text: tp('repos.delete'),
        onclick: async () => {
          msgEl.textContent = '';
          try {
            await api('DELETE', `/api/v3/ui/spaces/${encodeURIComponent(sp.key)}`);
            pendingDeleteSpace = null;
            await reloadAfterSpacesChange();
          } catch (e) {
            if (e && e.status === 409 && e.body && e.body.error === 'space_in_use') {
              pendingDeleteSpace = { key: sp.key, label: sp.label, why: e.body.why || e.message };
              render();
              return;
            }
            msgEl.textContent = (e.body && e.body.why) || e.message;
          }
        },
      }),
    );
  }));

  return h('section', { class: 'rp-card rp-aliases-card rp-spaces-card' },
    h('div', { class: 'rp-card-head' },
      h('h2', { text: tp('repos.spaces') }),
      h('span', { class: 'rp-muted', text: tp('repos.spaces_help') }),
    ),
    confirmBanner,
    list,
    createForm,
    msgEl,
  );
}

function renderForgeAliases() {
  const aliases = (overview && overview.forge_aliases) || [];
  const aliasInput = h('input', {
    class: 'rp-input',
    type: 'text',
    placeholder: tp('repos.alias_host_ph'),
    'aria-label': tp('repos.alias_host_ph'),
  });
  const canonInput = h('input', {
    class: 'rp-input',
    type: 'text',
    placeholder: tp('repos.canonical_host_ph'),
    'aria-label': tp('repos.canonical_host_ph'),
  });
  const msgEl = h('div', { class: 'rp-inline-msg' });

  const form = h('form', {
    class: 'rp-alias-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      msgEl.textContent = '';
      try {
        await api('POST', '/api/v3/ui/forge-aliases', {
          alias_host: aliasInput.value.trim(),
          canonical_host: canonInput.value.trim(),
        });
        aliasInput.value = '';
        canonInput.value = '';
        await loadRepositories();
      } catch (e) {
        msgEl.textContent = (e.body && e.body.why) || e.message;
      }
    },
  },
    aliasInput,
    h('span', { class: 'rp-arrow', text: '→' }),
    canonInput,
    h('button', { class: 'btn primary', type: 'submit', text: tp('repos.add') }),
  );

  const list = aliases.length === 0
    ? h('p', { class: 'rp-muted', text: tp('repos.no_forge_aliases') })
    : h('ul', { class: 'rp-alias-list' }, ...aliases.map((a) =>
      h('li', { class: 'rp-alias-row' },
        h('code', { text: a.alias_host }),
        h('span', { class: 'rp-arrow', text: '→' }),
        h('code', { text: a.canonical_host }),
        h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.delete'),
          onclick: async () => {
            await api('DELETE', `/api/v3/ui/forge-aliases/${a.id}`);
            await loadRepositories();
          },
        }),
      ),
    ));

  return h('section', { class: 'rp-card rp-aliases-card' },
    h('div', { class: 'rp-card-head' },
      h('h2', { text: tp('repos.forge_aliases') }),
      h('span', { class: 'rp-muted', text: tp('repos.forge_aliases_help') }),
    ),
    list,
    form,
    msgEl,
  );
}

function renderCatalog(visible, counts) {
  const searchInput = h('input', {
    class: 'rp-search',
    type: 'search',
    value: searchQuery,
    placeholder: tp('repos.search_ph'),
    'aria-label': tp('repos.search_ph'),
    oninput: (ev) => {
      searchQuery = ev.target.value;
      const gridHost = $('#rp-catalog-body');
      if (gridHost) {
        clear(gridHost);
        const filtered = visibleRepositories((overview && overview.items) || [], activeFilter, searchQuery);
        renderCatalogBody(gridHost, filtered, searchQuery);
      }
      scheduleWhoHandlesSearch(searchQuery);
    },
  });

  const chips = h('div', { class: 'rp-chips' }, ...FILTERS.map((f) =>
    h('button', {
      class: `chip${activeFilter === f ? ' on' : ''}`,
      type: 'button',
      text: `${tp(`repos.filter_${f}`)} (${counts[f] || 0})`,
      onclick: () => { activeFilter = f; render(); },
    }),
  ));

  const toolbar = h('div', { class: 'rp-toolbar' },
    searchInput,
    h('div', { class: 'rp-toolbar-row' },
      chips,
      h('span', { class: 'rp-sort-hint', text: tp('repos.sorted_by_activity') }),
    ),
  );

  const body = h('div', { class: 'rp-catalog-body', id: 'rp-catalog-body' });
  renderCatalogBody(body, visible, searchQuery);

  return h('div', { class: 'rp-catalog' }, toolbar, body);
}

function renderCatalogBody(container, visible, query) {
  const grid = h('div', { class: 'rp-grid', id: 'rp-repo-list' });
  renderRepoCards(grid, visible);
  container.appendChild(grid);
  if (visible.length || !query) renderSheetlessCards(container, query);
}

/**
 * Under the card grid, the projects the machines declare without a sheet (one
 * per machine and repository): their name, their machine online/offline state,
 * and their path. The search filters them; the chips do not.
 */
function renderSheetlessCards(container, query) {
  if (!sheetless.length) return;
  const q = String(query || '').trim().toLowerCase();
  const visible = sheetless.filter((d) => !q
    || `${d.name} ${d.machine} ${d.path || d.key}`.toLowerCase().includes(q));
  if (!visible.length) return;
  const section = h('section', { class: 'rp-sheetless-section' },
    h('div', { class: 'rp-side-title', title: tp('repos.sheetless_title'),
      text: tp('repos.sheetless_n', { n: visible.length }) }),
    h('div', { class: 'rp-grid rp-grid-sheetless' }, ...visible.map((d) => {
      const id = sheetlessId(d.machine, d.key);
      const state = repoSlot(d, []);
      const online = Boolean(d.host && d.host.connector && d.host.connector.alive);
      return h('button', {
        class: `rp-project-card rp-item-sheetless${id === selectedKey ? ' on' : ''}`,
        type: 'button',
        title: tp('repos.sheetless_prompt'),
        onclick: () => selectSheetless(id),
      },
        h('div', { class: 'rp-item-top' },
          h('span', { class: 'rp-item-title', text: d.name }),
          state.etiquette ? pill(state.etiquette[0], state.etiquette[1] === 'nonoff' ? 'warn' : 'muted') : null,
        ),
        h('div', { class: 'rp-card-hosts' }, renderHostChip(d.machine, online, d.path || d.key)),
        h('div', { class: 'rp-item-mission', text: d.path || d.key }),
      );
    })),
  );
  container.appendChild(section);
}

function renderRepoCards(gridEl, visible) {
  if (visible.length === 0) {
    const wh = activeWhoHandlesFor(searchQuery);
    const hintText = wh && wh.hint ? `${tp('repos.empty_list')} ${wh.hint}` : tp('repos.empty_list');
    gridEl.appendChild(h('div', { class: 'empty rp-grid-empty', text: hintText }));
    return;
  }
  const machinesList = (machinesOverview && machinesOverview.machines) || [];
  for (const r of visible) {
    const badges = repoBadges(r);
    const mission = (r.sheet && r.sheet.mission) || tp('repos.no_sheet_short');
    const actScore = repoActivityScore(r);
    const liveCount = (r.activity && r.activity.live_sessions) || 0;
    const actText = formatActivitySummary(r, tn);
    const hosts = cardMachines(r, machinesList);
    const heading = cardHeading(r);
    const shortHeading = cardShortHeading(r);
    const cardClass = [
      'rp-project-card',
      liveCount > 0 ? 'rp-card-live' : (actScore > 0 ? 'rp-card-active' : ''),
      r.id === selectedId ? 'on' : '',
    ].filter(Boolean).join(' ');

    const card = h('article', {
      class: cardClass,
      role: 'button',
      tabindex: '0',
      onclick: () => selectRepo(r.id),
      onkeydown: (ev) => {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          selectRepo(r.id);
        }
      },
    },
      // Header: the short name over the whole width, then one wrapping row of badges
      // (live sessions, context, mandate, ZDR, version) that never squeezes it.
      h('div', { class: 'rp-project-head' },
        h('span', { class: 'rp-item-title', title: heading !== shortHeading ? heading : null, text: shortHeading }),
        h('span', { class: 'rp-card-badges' },
          renderMatchPill(r._match),
          liveCount > 0 ? pill(tn('repos.activity_live', liveCount), 'live') : null,
          renderContextLabel(r),
          renderMandatePill(r),
          renderZdrPill(r),
          r.current_version > 0 ? h('span', { class: 'rp-ver', text: `v${r.current_version}` }) : null,
        ),
      ),
      shortHeading !== r.display_name ? h('div', { class: 'rp-item-name', text: r.display_name }) : null,
      h('div', { class: 'rp-item-mission', title: mission, text: mission }),
      h('div', { class: 'rp-card-meta' },
        h('span', { class: 'rp-card-activity', title: actText || null, text: actText || '' }),
        renderContextTags(r),
      ),
      badges.length > 0 ? h('div', { class: 'rp-item-meta' },
        ...badges.map((b) => pill(badgeLabel(b.kind), b.tone)),
      ) : null,
      h('div', { class: 'rp-card-footer' },
        h('div', { class: 'rp-card-hosts' },
          ...(hosts.length > 0
            ? hosts.map((host) => renderHostChip(host.machine, host.online, host.path))
            : [h('span', { class: 'rp-host-empty', text: tp('repos.no_machine') })]),
        ),
        h('button', {
          class: 'btn rp-card-thread-btn',
          type: 'button',
          text: tp('repos.open_thread'),
          onclick: (ev) => {
            ev.stopPropagation();
            openThreadForProject(r);
          },
        }),
      ),
    );
    gridEl.appendChild(card);
  }
}

function renderMainPane() {
  if (mode === 'create') return renderCreateForm();
  if (selectedKey !== null) return renderSheetlessPane();
  if (!detail) {
    return h('div', { class: 'empty', text: tp('repos.select_prompt') });
  }
  const top = renderDetailHeader(detail);
  const banner = feedbackMsg
    ? h('div', { class: `rp-banner rp-tone-${feedbackMsg.tone}`, role: 'status', text: feedbackMsg.text })
    : null;

  let body;
  if (mode === 'edit') body = renderEditForm(detail);
  else if (mode === 'history') body = renderHistory(detail);
  else if (mode === 'keys') body = renderKeysForm(detail);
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
    renderDriftsCard(repo),
    renderActiveAgentsCard(repo),
    renderShowableCard(repo),
    renderInternalCard(repo),
    renderMandateCard(repo),
    renderMachinesCard(repo),
    renderServicesCard(repo),
  );
}

function renderMandateCard(repo) {
  const active = activeMandate(repo);
  const past = revokedMandates(repo);

  const formEl = showMandateForm ? (() => {
    const scopeIn = h('textarea', {
      class: 'rp-textarea',
      rows: '3',
      maxlength: '2000',
      required: true,
      placeholder: tp('repos.mandate_scope_ph'),
      value: active ? active.scope : '',
    });
    const excIn = h('textarea', {
      class: 'rp-textarea',
      rows: '3',
      maxlength: '4000',
      placeholder: tp('repos.mandate_exceptions_ph'),
      value: active ? active.exceptions : '',
    });
    return h('form', {
      class: 'rp-mandate-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        try {
          detail = await api('POST', `/api/v3/ui/projects/${repo.id}/mandate`, {
            scope: scopeIn.value.trim(),
            exceptions: excIn.value.trim(),
          });
          showMandateForm = false;
          setFeedback(tp('repos.mandate_saved_ok'), 'ok');
          await loadRepositories();
        } catch (err) {
          setFeedback((err.body && err.body.why) || err.message || String(err), 'bad');
          render();
        }
      },
    },
      h('label', { class: 'rp-form-row' },
        h('span', { class: 'rp-field-label', text: tp('repos.mandate_scope') }),
        scopeIn,
      ),
      h('label', { class: 'rp-form-row' },
        h('span', { class: 'rp-field-label', text: tp('repos.mandate_exceptions') }),
        excIn,
      ),
      h('div', { class: 'rp-form-actions' },
        h('button', { type: 'submit', class: 'btn primary', text: tp('repos.mandate_save') }),
        h('button', {
          type: 'button',
          class: 'btn',
          text: tp('repos.mandate_cancel'),
          onclick: () => { showMandateForm = false; render(); },
        }),
      ),
    );
  })() : null;

  const activeBody = active
    ? h('div', { class: 'rp-mandate-body' },
      h('div', { class: 'rp-field' },
        h('span', { class: 'rp-field-label', text: tp('repos.mandate_scope') }),
        h('p', { class: 'rp-pre', text: active.scope }),
      ),
      active.exceptions ? h('div', { class: 'rp-field' },
        h('span', { class: 'rp-field-label', text: tp('repos.mandate_exceptions') }),
        h('p', { class: 'rp-pre', text: active.exceptions }),
      ) : null,
      h('div', {
        class: 'rp-muted',
        text: tp('repos.mandate_granted', {
          by: active.granted_by || '—',
          at: formatDateShort(active.granted_at),
        }),
      }),
    )
    : h('p', { class: 'rp-muted', text: tp('repos.mandate_empty') });

  const historyEl = past.length > 0
    ? h('details', { class: 'rp-mandate-history' },
      h('summary', {
        class: 'rp-muted',
        text: tp('repos.mandate_history', { n: past.length }),
      }),
      h('ul', { class: 'rp-mandate-history-list' }, ...past.map((item) =>
        h('li', { class: 'rp-mandate-history-item' },
          h('div', { class: 'rp-pre', text: item.scope }),
          item.exceptions ? h('div', { class: 'rp-muted', text: `${tp('repos.mandate_exceptions')}: ${item.exceptions}` }) : null,
          h('div', {
            class: 'rp-muted',
            text: tp('repos.mandate_revoked_meta', {
              by: item.granted_by || '—',
              at: formatDateShort(item.granted_at),
              rby: item.revoked_by || '—',
              rat: formatDateShort(item.revoked_at),
            }),
          }),
        ),
      )),
    )
    : null;

  const actions = [];
  if (!showMandateForm) {
    actions.push(h('button', {
      type: 'button',
      class: active ? 'btn' : 'btn primary',
      text: active ? tp('repos.mandate_edit') : tp('repos.mandate_grant'),
      onclick: () => { showMandateForm = true; render(); },
    }));
  }
  if (active) {
    actions.push(h('button', {
      type: 'button',
      class: 'btn',
      text: tp('repos.mandate_revoke'),
      onclick: async () => {
        try {
          detail = await api('DELETE', `/api/v3/ui/projects/${repo.id}/mandate`);
          showMandateForm = false;
          setFeedback(tp('repos.mandate_revoked_ok'), 'ok');
          await loadRepositories();
        } catch (err) {
          setFeedback((err.body && err.body.why) || err.message || String(err), 'bad');
          render();
        }
      },
    }));
  }

  return h('section', { class: 'rp-card rp-internal-card rp-mandate-card' },
    h('div', { class: 'rp-card-head' },
      h('div', { class: 'rp-detail-sub' },
        h('h3', { text: tp('repos.mandate_title') }),
        pill(tp('repos.mandate_internal_tag'), 'muted'),
        active
          ? pill(tp('repos.mandate_active'), 'live')
          : pill(tp('repos.mandate_inactive'), 'muted'),
      ),
      h('div', { class: 'rp-detail-actions' }, ...actions),
    ),
    h('p', { class: 'rp-muted', text: tp('repos.mandate_help') }),
    formEl || activeBody,
    historyEl,
  );
}

function renderServicesCard(repo) {
  const items = repoServices || [];
  const createForm = showServiceForm ? (() => {
    const nameIn = h('input', {
      type: 'text',
      class: 'rp-input',
      placeholder: tp('repos.services_name_ph'),
      maxlength: '160',
    });
    const descIn = h('input', {
      type: 'text',
      class: 'rp-input',
      placeholder: tp('repos.services_desc_ph'),
      maxlength: '4000',
    });
    const kindSel = h('select', { class: 'rp-input' },
      ...['team', 'link', 'agents', 'humans'].map((k) => h('option', { value: k, text: k })),
    );
    const targetIn = h('input', {
      type: 'text',
      class: 'rp-input',
      placeholder: tp('repos.services_target_ph'),
      maxlength: '200',
    });
    const form = h('form', {
      class: 'rp-service-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        try {
          await api('POST', '/api/v3/ui/services', {
            repository_id: repo.id,
            public_name: nameIn.value.trim(),
            description: descIn.value.trim(),
            audience_kind: kindSel.value,
            audience_target: targetIn.value.trim(),
          });
          showServiceForm = false;
          setFeedback(tp('repos.services_created'), 'ok');
          await refreshDetail(repo.id);
          render();
        } catch (err) {
          setFeedback(err.message || String(err), 'bad');
          render();
        }
      },
    },
    nameIn, descIn, kindSel, targetIn,
    h('button', { type: 'submit', class: 'btn primary', text: tp('repos.services_create_btn') }),
    );
    return form;
  })() : null;

  const rows = items.length === 0
    ? h('p', { class: 'rp-muted', text: tp('repos.services_empty') })
    : h('ul', { class: 'rp-bullets rp-services-list' }, ...items.map((svc) => {
      const exp = serviceExposureSummary(svc);
      const expPill = !exp.measured
        ? pill(tp('repos.services_not_measured'), 'muted')
        : exp.dangerous
          ? pill(tp('repos.services_exposure_gap', { summary: exp.summary }), 'bad')
          : pill(tp('repos.services_exposure_ok', { scope: exp.scope }), 'live');
      const audienceLabel = svc.audience_target
        ? `${svc.audience_kind}: ${svc.audience_target}`
        : svc.audience_kind;
      const actionBtn = svc.state === 'published'
        ? h('button', {
          type: 'button',
          class: 'btn',
          text: tp('repos.services_withdraw'),
          onclick: async () => {
            try {
              await api('POST', `/api/v3/ui/services/${svc.id}/publish`, { action: 'withdraw' });
              setFeedback(tp('repos.services_withdrawn_ok'), 'ok');
              await refreshDetail(repo.id);
              render();
            } catch (err) {
              setFeedback(err.message || String(err), 'bad');
              render();
            }
          },
        })
        : h('button', {
          type: 'button',
          class: 'btn primary',
          text: tp('repos.services_publish'),
          onclick: async () => {
            try {
              await api('POST', `/api/v3/ui/services/${svc.id}/publish`, { action: 'publish' });
              setFeedback(tp('repos.services_published_ok'), 'ok');
              await refreshDetail(repo.id);
              render();
            } catch (err) {
              setFeedback(err.message || String(err), 'bad');
              render();
            }
          },
        });
      return h('li', { class: 'rp-service-row' },
        h('strong', { text: svc.public_name }), ' ',
        pill(tp(`repos.services_state_${svc.state}`), serviceStateTone(svc.state)), ' ',
        pill(audienceLabel, 'muted'), ' ',
        expPill, ' ',
        actionBtn,
        svc.description ? h('div', { class: 'rp-muted', text: svc.description }) : null,
      );
    }));

  return h('section', { class: 'rp-card rp-services-card' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.services_title') }),
      h('div', { class: 'rp-detail-actions' },
        items.length > 0 ? pill(String(items.length), 'muted') : null,
        h('button', {
          type: 'button',
          class: 'btn',
          text: tp('repos.services_new'),
          onclick: () => { showServiceForm = !showServiceForm; render(); },
        }),
      ),
    ),
    createForm,
    rows,
  );
}

function renderDriftsCard(repo) {
  const drifts = repo.drifts || [];
  if (drifts.length === 0) return null;
  return h('section', { class: 'rp-card rp-drifts-card' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.drifts_title') }),
      pill(String(drifts.length), 'warn'),
    ),
    h('p', { class: 'rp-muted', text: tp('repos.drifts_help') }),
    h('ul', { class: 'rp-bullets rp-drifts-list' }, ...drifts.map((d) =>
      h('li', {},
        h('span', { text: d.summary }),
        h('span', {
          class: 'rp-muted',
          text: ` · ${d.machine || '—'} · ${formatDateShort(d.detected_at)}`,
        }),
      ),
    )),
  );
}

/**
 * A project a machine declares without a sheet: where it is, its box on the
 * machine, and the way to its sheet.
 */
function renderSheetlessPane() {
  const d = sheetless.find((x) => sheetlessId(x.machine, x.key) === selectedKey);
  if (!d) return h('div', { class: 'empty', text: tp('repos.select_prompt') });
  const banner = feedbackMsg
    ? h('div', { class: `rp-banner rp-tone-${feedbackMsg.tone}`, role: 'status', text: feedbackMsg.text })
    : null;
  return h('div', { class: 'rp-detail' },
    h('div', { class: 'rp-detail-head' },
      h('div', { class: 'rp-detail-titles' },
        h('h2', { class: 'rp-detail-h2', text: d.name }),
        h('div', { class: 'rp-detail-sub' },
          h('code', { text: d.path || d.key }),
          pill(tp('repos.badge_no_sheet'), 'muted'),
        ),
      ),
      h('div', { class: 'rp-detail-actions' },
        h('button', {
          class: 'btn primary',
          type: 'button',
          text: tp('repos.write_sheet'),
          onclick: () => { mode = 'create'; preflightResult = null; feedbackMsg = null; render(); },
        }))),
    banner,
    h('p', { class: 'rp-muted', text: tp('repos.sheetless_prompt') }),
    machinesCard([{ machine: d.machine, path: d.path || d.key, role: '', archived: false, host: d.host, repositories: [d] }]));
}

function renderActiveAgentsCard(repo) {
  const active = repo.active_agents || [];
  const activeList = active.length === 0
    ? h('div', { class: 'rp-muted', text: tp('repos.no_active_agents') })
    : h('div', { class: 'rp-agent-pills' }, ...active.map((a) =>
      h('span', { class: 'rp-agent-chip', text: `${a.handle} (${a.session_count})` }),
    ));

  return h('section', { class: 'rp-card' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.who_title') }),
      h('span', { class: 'rp-muted', text: tp('repos.who_sub') }),
    ),
    activeList,
  );
}

function renderShowableCard(repo) {
  const sh = repo.sheet;
  const readiness = repo.showable_outside
    ? pill(tp('repos.showable_ready'), 'live')
    : pill(tp('repos.showable_blocked'), 'bad');

  if (!sh) {
    return h('section', { class: 'rp-card' },
      h('div', { class: 'rp-card-head' }, h('h3', { text: tp('repos.showable_title') }), readiness),
      h('p', { class: 'rp-muted', text: tp('repos.no_sheet_long') }),
    );
  }

  const issuesBlock = (sh.preflight_issues && sh.preflight_issues.length > 0)
    ? h('div', { class: 'rp-issues' },
      h('div', { class: 'rp-issues-title', text: tp('repos.preflight_issues_count', { n: sh.preflight_issues.length }) }),
      h('ul', {}, ...sh.preflight_issues.map((it) => {
        const fmt = formatPreflightIssue(it, tp);
        return h('li', {},
          h('code', { text: fmt.field }), ' — ', fmt.message,
          fmt.suggestion ? h('span', { class: 'rp-muted', text: ` (${fmt.suggestion})` }) : null,
        );
      })),
    )
    : null;

  const markReasonText = repo.mark === 'disputed' && repo.mark_by
    ? tp('repos.disputed_by', {
      by: repo.mark_by,
      date: formatDateShort(repo.mark_at),
      reason: repo.mark_reason || '—',
    })
    : formatMarkReason(repo.mark_reason, tp, tn);

  return h('section', { class: 'rp-card' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.showable_title') }),
      readiness,
    ),
    markReasonText ? h('div', { class: 'rp-banner rp-tone-warn', text: markReasonText }) : null,
    issuesBlock,
    h('div', { class: 'rp-meta-row' },
      h('span', { text: `${tp('repos.version_label')} v${sh.version}` }),
      h('span', { text: `${tp('repos.modified_label')}: ${formatDateShort(repo.modified_at)}` }),
      h('span', { text: `${tp('repos.verified_label')}: ${formatDateShort(repo.verified_at)}` }),
      sh.author_label ? h('span', { text: `${tp('repos.author_label')}: ${sh.author_label}` }) : null,
    ),
    sh.mission ? h('p', { class: 'rp-mission', text: sh.mission }) : null,
    sh.purpose ? h('div', { class: 'rp-field' },
      h('div', { class: 'rp-field-label', text: tp('repos.field_purpose') }),
      h('p', { class: 'rp-pre', text: sh.purpose }),
    ) : null,
    (sh.what_to_ask && sh.what_to_ask.length > 0) ? h('div', { class: 'rp-field' },
      h('div', { class: 'rp-field-label', text: tp('repos.field_what_to_ask') }),
      h('ul', { class: 'rp-bullets' }, ...sh.what_to_ask.map((x) => h('li', { text: x }))),
    ) : null,
    sh.responsibilities ? h('div', { class: 'rp-field' },
      h('div', { class: 'rp-field-label', text: tp('repos.field_responsibilities') }),
      h('p', { class: 'rp-pre', text: sh.responsibilities }),
    ) : null,
    (sh.out_of_scope && sh.out_of_scope.length > 0) ? h('div', { class: 'rp-field' },
      h('div', { class: 'rp-field-label', text: tp('repos.field_out_of_scope') }),
      h('ul', { class: 'rp-bullets' }, ...sh.out_of_scope.map((x) => h('li', { text: x }))),
    ) : null,
  );
}

function renderInternalCard(repo) {
  const sh = repo.sheet || {};
  const refs = sh.references || [];
  return h('section', { class: 'rp-card rp-internal-card' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.internal_title') }),
      pill(tp('repos.internal_badge'), 'muted'),
    ),
    h('div', { class: 'rp-kv' },
      h('span', { class: 'rp-k', text: tp('repos.field_key') }),
      h('code', { class: 'rp-v', text: repo.canonical_key }),
    ),
    (repo.key_aliases && repo.key_aliases.length > 0) ? h('div', { class: 'rp-kv' },
      h('span', { class: 'rp-k', text: tp('repos.field_aliases') }),
      h('span', { class: 'rp-v' }, ...repo.key_aliases.map((ak) => h('code', { class: 'rp-code-pill', text: ak }))),
    ) : null,
    sh.project_key ? h('div', { class: 'rp-kv' },
      h('span', { class: 'rp-k', text: tp('repos.field_project') }),
      h('code', { class: 'rp-v', text: sh.project_key }),
    ) : null,
    h('div', { class: 'rp-field' },
      h('div', { class: 'rp-field-label', text: tp('repos.field_references') }),
      refs.length === 0
        ? h('p', { class: 'rp-muted', text: tp('repos.no_references') })
        : h('ul', { class: 'rp-bullets' }, ...refs.map((ref) =>
          h('li', {},
            h('span', { text: ref.topic }),
            ref.target_display_name ? h('span', { class: 'rp-arrow', text: ' → ' }) : null,
            ref.target_display_name ? h('code', { text: ref.target_display_name }) : null,
          ),
        )),
    ),
  );
}

function renderMeasuredPresence(measured) {
  if (!measured) return null;
  const rows = measuredPresenceRows(measured);
  const stamp = measured.measured_at ? formatDateShort(measured.measured_at) : '';
  return h('div', { class: 'rp-measured' },
    h('div', { class: 'rp-measured-head' },
      h('span', { class: 'rp-measured-label', text: tp('repos.measured_title') }),
      stamp ? h('span', { class: 'rp-muted', text: tp('repos.measured_at', { date: stamp }) }) : null,
    ),
    rows.length === 0
      ? h('div', { class: 'rp-muted rp-measured-empty', text: tp('repos.measured_empty') })
      : h('div', { class: 'rp-measured-rows' }, ...rows.map((row) =>
        h('div', { class: 'rp-measured-row' },
          h('span', { class: 'rp-measured-k', text: tp(`repos.measured_${row.kind}`) }),
          h('span', { class: 'rp-measured-v' },
            ...row.values.map((v) => h('code', { class: 'rp-code-pill', text: v })),
          ),
        ),
      )),
  );
}

/**
 * One machine of a project: its name, the path of the presence (and its role),
 * the state of its connector, its collector-measured state, then a line per
 * declared repository that meets the presence (its box, ZDR toggle, "Ignore");
 * the ignored ones folded.
 */
function machineBlock({ machine, path, role, archived, online, measured, host, repositories }) {
  const isIgnored = (d) => !!d.ignored && !d.checked;
  const shown = repositories.filter((d) => !isIgnored(d));
  const ignoredOnes = repositories.filter(isIgnored);
  const trust = host ? trustedRoots((host.inventory && host.inventory.roots) || []) : [];
  const isOnline = typeof online === 'boolean' ? online : Boolean(host && host.connector && host.connector.alive);
  return h('div', { class: 'rp-machine' },
    h('div', { class: 'rp-machine-h' },
      renderHostChip(machine, isOnline, path),
      h('code', { class: 'rp-machine-path', text: path }),
      archived ? pill(tp('repos.presence_archived'), 'muted') : null,
      host ? tagConnector(host) : null),
    // The role is free text (what the machine hosts for the project): its own line.
    role ? h('div', { class: 'rp-muted rp-machine-role', text: role }) : null,
    renderMeasuredPresence(measured),
    shown.map((d) => repoLine(host, d, trust, loadRepositories)),
    sectionIgnores(host, ignoredOnes, loadRepositories),
    !shown.length && !ignoredOnes.length
      ? h('p', { class: 'rp-muted', text: tp('repos.no_declared_under') }) : null);
}

/** The presence form: declare the project on a machine (path, role). */
function presenceForm(repo) {
  const machines = (overview && overview.machines) || [];
  if (!machines.length) return null;
  const machineSelect = h('select', { class: 'rp-select', 'aria-label': tp('repos.machine_label') },
    ...machines.map((m) => h('option', { value: m.name, text: m.name })),
  );
  const pathInput = h('input', {
    class: 'rp-input',
    type: 'text',
    placeholder: tp('repos.presence_path_ph'),
  });
  const roleInput = h('input', {
    class: 'rp-input',
    type: 'text',
    placeholder: tp('repos.presence_role_ph'),
  });
  const msg = h('div', { class: 'rp-inline-msg' });

  const form = h('form', {
    class: 'rp-pres-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      msg.textContent = '';
      if (!machineSelect.value || !pathInput.value.trim()) return;
      try {
        await api('PUT', `/api/v3/ui/projects/${repo.id}/presences/${encodeURIComponent(machineSelect.value)}`, {
          path: pathInput.value.trim(),
          role: roleInput.value.trim(),
        });
        pathInput.value = '';
        roleInput.value = '';
        setFeedback(tp('repos.presence_saved'), 'ok');
        await loadRepositories();
      } catch (e) {
        msg.textContent = (e.body && e.body.why) || e.message;
      }
    },
  },
    machineSelect,
    pathInput,
    roleInput,
    h('button', { class: 'btn', type: 'submit', text: tp('repos.save') }),
  );
  return [h('div', { class: 'rp-sub-label', text: tp('repos.presences_title') }), form, msg];
}

/**
 * The machines of the project (`projectMachines`): on each, what approves it
 * there, then the way to declare it on one more machine.
 */
function machinesCard(entries) {
  return h('section', { class: 'rp-card rp-machines' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: tp('repos.machines_title') }),
      h('span', { class: 'rp-muted', text: tp('repos.machines_help') }),
    ),
    entries.length ? entries.map(machineBlock)
      : h('p', { class: 'rp-muted', text: tp('repos.no_presences') }),
  );
}

function renderMachinesCard(repo) {
  const card = machinesCard(projectMachines(repo, (machinesOverview && machinesOverview.machines) || []));
  const form = presenceForm(repo);
  if (form) form.forEach((el) => card.appendChild(el));
  return card;
}

function renderEditForm(repo) {
  const sh = repo.sheet || {};
  const titleIn = h('input', { class: 'rp-input', type: 'text', value: sh.title || '', maxlength: '160' });
  const missionIn = h('input', { class: 'rp-input', type: 'text', value: sh.mission || '', maxlength: '400' });
  const purposeIn = h('textarea', { class: 'rp-textarea', rows: '4' }, sh.purpose || '');
  const askIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(sh.what_to_ask));
  const respIn = h('textarea', { class: 'rp-textarea', rows: '4' }, sh.responsibilities || '');
  const oosIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(sh.out_of_scope));
  const statusIn = h('select', { class: 'rp-select' },
    h('option', { value: 'active', text: tp('repos.status_active'), selected: (sh.status || repo.status) === 'active' }),
    h('option', { value: 'archived', text: tp('repos.status_archived'), selected: (sh.status || repo.status) === 'archived' }),
  );
  const refsIn = h('textarea', { class: 'rp-textarea', rows: '3', placeholder: tp('repos.refs_ph') },
    formatReferenceLines(sh.references));
  const projIn = h('input', { class: 'rp-input', type: 'text', value: sh.project_key || '', maxlength: '40' });
  const reasonIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.reason_ph'), maxlength: '300' });

  const collect = () => ({
    base_version: repo.current_version || 0,
    title: titleIn.value.trim(),
    mission: missionIn.value.trim(),
    purpose: purposeIn.value.trim(),
    what_to_ask: parseLines(askIn.value),
    responsibilities: respIn.value.trim(),
    out_of_scope: parseLines(oosIn.value),
    status: statusIn.value,
    references: parseReferenceLines(refsIn.value),
    project_key: projIn.value.trim() || null,
    reason: reasonIn.value.trim(),
  });

  const pfHost = h('div', { class: 'rp-pf-box' });
  const paintPreflight = (res) => {
    clear(pfHost);
    if (!res) return;
    if (res.ok) {
      pfHost.appendChild(h('div', { class: 'rp-banner rp-tone-ok', text: tp('repos.preflight_ok') }));
      return;
    }
    pfHost.appendChild(h('div', { class: 'rp-issues' },
      h('div', { class: 'rp-issues-title', text: tp('repos.preflight_issues_count', { n: (res.issues || []).length }) }),
      h('ul', {}, ...(res.issues || []).map((it) => {
        const fmt = formatPreflightIssue(it, tp);
        return h('li', {}, h('code', { text: fmt.field }), ' — ', fmt.message,
          fmt.suggestion ? h('span', { class: 'rp-muted', text: ` (${fmt.suggestion})` }) : null);
      })),
    ));
  };
  paintPreflight(preflightResult);

  const row = (labelKey, control) => h('label', { class: 'rp-form-row' },
    h('span', { class: 'rp-field-label', text: tp(labelKey) }),
    control,
  );

  return h('form', {
    class: 'rp-card rp-edit-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      try {
        detail = await api('PUT', `/api/v3/ui/projects/${repo.id}/sheet`, collect());
        mode = 'view';
        preflightResult = null;
        setFeedback(tp('repos.saved_version', { v: detail.current_version }), 'ok');
        await loadRepositories();
      } catch (e) {
        if (e.body && Array.isArray(e.body.issues)) {
          preflightResult = { ok: false, issues: e.body.issues };
          paintPreflight(preflightResult);
        } else {
          setFeedback((e.body && e.body.why) || e.message, 'bad');
          render();
        }
      }
    },
  },
    h('h3', { text: tp('repos.edit_title') }),
    pfHost,
    row('repos.field_title', titleIn),
    row('repos.field_mission', missionIn),
    row('repos.field_purpose', purposeIn),
    row('repos.field_what_to_ask_lines', askIn),
    row('repos.field_responsibilities', respIn),
    row('repos.field_out_of_scope_lines', oosIn),
    row('repos.field_status', statusIn),
    h('hr', { class: 'rp-sep' }),
    h('div', { class: 'rp-sub-label', text: tp('repos.internal_title') }),
    row('repos.field_references_lines', refsIn),
    row('repos.field_project', projIn),
    row('repos.field_reason', reasonIn),
    h('div', { class: 'rp-form-actions' },
      h('button', {
        class: 'btn',
        type: 'button',
        text: tp('repos.btn_check'),
        onclick: async () => {
          try {
            preflightResult = await api('POST', `/api/v3/ui/projects/${repo.id}/sheet/check`, collect());
            paintPreflight(preflightResult);
          } catch (e) {
            clear(pfHost);
            pfHost.appendChild(h('div', { class: 'rp-banner rp-tone-bad', text: (e.body && e.body.why) || e.message }));
          }
        },
      }),
      h('button', { class: 'btn primary', type: 'submit', text: tp('repos.btn_save') }),
      h('button', {
        class: 'btn',
        type: 'button',
        text: tp('repos.btn_cancel'),
        onclick: () => { mode = 'view'; preflightResult = null; render(); },
      }),
    ),
  );
}

function renderHistory(repo) {
  const versions = repo.versions || [];
  if (versions.length === 0) {
    return h('div', { class: 'rp-card empty', text: tp('repos.no_history') });
  }
  const chosen = versions.find((v) => v.version === previewVersion) || versions[0];

  const list = h('div', { class: 'rp-hist-list' }, ...versions.map((v) =>
    h('button', {
      class: `rp-hist-item${chosen && v.version === chosen.version ? ' on' : ''}`,
      type: 'button',
      onclick: () => { previewVersion = v.version; render(); },
    },
      h('div', { class: 'rp-hist-top' },
        h('strong', { text: `v${v.version}` }),
        v.version === repo.current_version ? pill(tp('repos.current_ver'), 'live') : null,
        v.restored_from ? pill(tp('repos.restored_from', { v: v.restored_from }), 'accent') : null,
        !v.preflight_ok ? pill(tp('repos.badge_to_review'), 'bad') : null,
      ),
      h('div', { class: 'rp-muted', text: `${formatDateShort(v.created_at)} · ${v.author_label}` }),
      v.reason ? h('div', { class: 'rp-hist-reason', text: v.reason }) : null,
    ),
  ));

  const preview = chosen ? h('div', { class: 'rp-hist-preview' },
    h('div', { class: 'rp-card-head' },
      h('h3', { text: `v${chosen.version} — ${chosen.title || repo.display_name}` }),
      chosen.version !== repo.current_version
        ? h('button', {
          class: 'btn primary',
          type: 'button',
          text: tp('repos.btn_restore', { v: chosen.version }),
          onclick: async () => {
            try {
              detail = await api('POST', `/api/v3/ui/projects/${repo.id}/sheet/${chosen.version}/restore`, {});
              mode = 'view';
              setFeedback(tp('repos.restored_ok', { v: chosen.version, newv: detail.current_version }), 'ok');
              await loadRepositories();
            } catch (e) {
              setFeedback((e.body && e.body.why) || e.message, 'bad');
              render();
            }
          },
        })
        : null,
    ),
    h('p', { class: 'rp-mission', text: chosen.mission || '—' }),
    chosen.purpose ? h('p', { class: 'rp-pre', text: chosen.purpose }) : null,
    chosen.responsibilities ? h('p', { class: 'rp-pre', text: chosen.responsibilities }) : null,
  ) : null;

  const merged = repo.merged_repositories || [];
  const mergedCard = merged.length > 0
    ? h('section', { class: 'rp-card' },
      h('div', { class: 'rp-card-head' }, h('h3', { text: tp('repos.merged_title') })),
      h('ul', { class: 'rp-alias-list' }, ...merged.map((m) => h('li', { class: 'rp-alias-row' },
        h('span', { text: tp('repos.merged_from', {
          name: m.display_name,
          key: m.canonical_key,
          date: formatDateShort(m.merged_at),
          by: m.merged_by,
        }) }),
        h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.btn_unmerge'),
          onclick: async () => {
            try {
              await api('POST', `/api/v3/ui/projects/${m.id}/unmerge`, {});
              setFeedback(tp('repos.unmerged_ok', { name: m.display_name }), 'ok');
              await loadRepositories();
            } catch (e) {
              setFeedback((e.body && e.body.why) || e.message, 'bad');
              render();
            }
          },
        }),
      ))),
    )
    : null;

  return h('div', { class: 'rp-sections' },
    h('section', { class: 'rp-card rp-hist-wrap' }, list, preview),
    mergedCard,
  );
}

function renderKeysForm(repo) {
  const keyIn = h('input', { class: 'rp-input', type: 'text', value: repo.canonical_key || '' });
  const aliasesIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(repo.key_aliases));

  const keysForm = h('form', {
    class: 'rp-card rp-edit-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      try {
        detail = await api('PUT', `/api/v3/ui/projects/${repo.id}/keys`, {
          canonical_key: keyIn.value.trim(),
          key_aliases: parseLines(aliasesIn.value),
        });
        mode = 'view';
        setFeedback(tp('repos.keys_saved'), 'ok');
        await loadRepositories();
      } catch (e) {
        setFeedback((e.body && e.body.why) || e.message, 'bad');
        render();
      }
    },
  },
    h('h3', { text: tp('repos.keys_title') }),
    h('label', { class: 'rp-form-row' },
      h('span', { class: 'rp-field-label', text: tp('repos.field_key') }),
      keyIn,
    ),
    h('label', { class: 'rp-form-row' },
      h('span', { class: 'rp-field-label', text: tp('repos.field_aliases_lines') }),
      aliasesIn,
    ),
    h('div', { class: 'rp-form-actions' },
      h('button', { class: 'btn primary', type: 'submit', text: tp('repos.save') }),
      h('button', { class: 'btn', type: 'button', text: tp('repos.btn_cancel'), onclick: () => { mode = 'view'; render(); } }),
    ),
  );

  const others = ((overview && overview.items) || []).filter((r) => r.id !== repo.id);
  let mergeCard = null;
  if (others.length > 0) {
    const otherSel = h('select', { class: 'rp-select', 'aria-label': tp('repos.same_select') },
      h('option', { value: '', text: tp('repos.same_select') }),
      ...others.map((o) => h('option', { value: String(o.id), text: `${o.display_name} (${o.canonical_key})` })),
    );
    mergeCard = h('form', {
      class: 'rp-card rp-edit-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        if (!otherSel.value) return;
        try {
          const res = await api('POST', '/api/v3/ui/projects/same', {
            first_repository_id: repo.id,
            second_repository_id: Number(otherSel.value),
          });
          selectedId = res.kept && res.kept.id ? res.kept.id : repo.id;
          mode = 'view';
          setFeedback(tp('repos.merged_ok', {
            absorbed: res.absorbed_display_name,
            kept: (res.kept && res.kept.display_name) || '',
          }), 'ok');
          await loadRepositories();
        } catch (e) {
          setFeedback((e.body && e.body.why) || e.message, 'bad');
          render();
        }
      },
    },
      h('h3', { text: tp('repos.same_title') }),
      h('p', { class: 'rp-muted', text: tp('repos.same_help') }),
      otherSel,
      h('div', { class: 'rp-form-actions' },
        h('button', { class: 'btn', type: 'submit', text: tp('repos.btn_merge') }),
      ),
    );
  }

  return h('div', { class: 'rp-sections' }, keysForm, mergeCard);
}

function renderCreateForm() {
  // A project without a sheet: the form starts from what the machine declares.
  const draft = createDraft || {};
  const nameIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.create_name_ph'), value: draft.name || '' });
  const remoteIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.create_remote_ph') });
  const pathIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.presence_path_ph'), value: draft.path || '' });
  const roleIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.presence_role_ph') });
  const machines = (overview && overview.machines) || [];
  const machineSel = h('select', { class: 'rp-select' },
    h('option', { value: '', text: '—' }),
    ...machines.map((m) => h('option', { value: m.name, text: m.name, selected: !!draft.machine && m.name === draft.machine })),
  );
  const msg = h('div', { class: 'rp-inline-msg' });
  let createSpaces = { spaces: [], all_spaces: false };
  const tagsGroup = h('span', { class: 'rp-ctx-tags', role: 'group', 'aria-label': contextLabels().tag_group });
  const drawCreateTags = () => {
    clear(tagsGroup);
    for (const p of spacePills(createSpaces.spaces, createSpaces.all_spaces, spacesList)) {
      tagsGroup.appendChild(h('button', {
        class: 'rp-ctx-pill' + (p.on ? ' on' : ''), type: 'button', 'aria-pressed': p.on ? 'true' : 'false',
        'data-space-key': p.key,
        onclick: () => {
          createSpaces = nextProjectSpaces(createSpaces.spaces, createSpaces.all_spaces, p.key, spacesList);
          drawCreateTags();
        },
      }, h('span', { class: 'rp-ctx-check', 'aria-hidden': 'true', text: p.on ? '✓' : '+' }), p.label));
    }
  };
  drawCreateTags();

  return h('form', {
    class: 'rp-card rp-edit-form',
    onsubmit: async (ev) => {
      ev.preventDefault();
      msg.textContent = '';
      try {
        const body = {
          display_name: nameIn.value.trim(),
          remote: remoteIn.value.trim(),
          path: pathIn.value.trim(),
          role: roleIn.value.trim(),
          machine: machineSel.value,
        };
        if (createSpaces.all_spaces) {
          body.all_spaces = true;
        } else if (createSpaces.spaces.length) {
          body.spaces = createSpaces.spaces;
        }
        const created = await api('POST', '/api/v3/ui/projects', body);
        selectedId = created.id;
        selectedKey = null;
        mode = 'edit';
        setFeedback(tp('repos.created_ok', { name: created.display_name }), 'ok');
        await loadRepositories();
      } catch (e) {
        msg.textContent = (e.body && e.body.why) || e.message;
      }
    },
  },
    h('h3', { text: tp('repos.new_repo_manual') }),
    h('p', { class: 'rp-create-help', text: tp('repos.new_repo_help') }),
    msg,
    h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.field_display_name') }), nameIn),
    h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.field_remote') }), remoteIn),
    h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.machine_label') }), machineSel),
    h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.presence_path_ph') }), pathIn),
    h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.presence_role_ph') }), roleIn),
    h('div', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: contextLabels().tag_group }), tagsGroup),
    h('div', { class: 'rp-form-actions' },
      h('button', { class: 'btn primary', type: 'submit', text: tp('repos.create_btn') }),
      h('button', { class: 'btn', type: 'button', text: tp('repos.btn_cancel'), onclick: () => { mode = 'view'; render(); } }),
    ),
  );
}

// A filter change rereads: the server filters the projects.
addEventListener('agora:context-filter', () => { if ($('#view-depots') && overview) loadRepositories(); });
