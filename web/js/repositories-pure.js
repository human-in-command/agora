// @ts-check
/*
 * Odea v2 — the user's interface, repositories-pure.js:
 * pure filtering, badge classification, form parsing and pre-flight formatting
 * for the Repositories ("Dépôts") panel. Neither DOM nor network.
 */

export const FILTERS = ['all', 'active', 'to_review', 'stale', 'archived'];

/** Returns true if `repo` matches the selected filter chip. */
export function matchesFilter(repo, filter) {
  if (!repo) return false;
  switch (filter) {
    case 'active':
      return repo.status === 'active';
    case 'to_review':
      return repo.mark === 'to_review' || repo.mark === 'disputed' || repo.current_version === 0;
    case 'stale':
      return Boolean(repo.stale) && repo.status === 'active';
    case 'archived':
      return repo.status === 'archived';
    case 'all':
    default:
      return true;
  }
}

/** Activity score of a repository (top-level or nested under `activity`). */
export function repoActivityScore(repo) {
  if (!repo) return 0;
  if (typeof repo.activity_score === 'number') return repo.activity_score;
  if (repo.activity && typeof repo.activity.score === 'number') return repo.activity.score;
  return 0;
}

/** Sorts repositories with active, highest-activity projects first. */
export function sortRepositoriesByActivity(items) {
  return [...(items || [])].sort((a, b) => {
    const sa = a && a.status === 'active' ? 0 : 1;
    const sb = b && b.status === 'active' ? 0 : 1;
    if (sa !== sb) return sa - sb;
    const scoreDiff = repoActivityScore(b) - repoActivityScore(a);
    if (scoreDiff !== 0) return scoreDiff;
    const la = (a && a.activity && a.activity.last_activity_at) || '';
    const lb = (b && b.activity && b.activity.last_activity_at) || '';
    if (la !== lb) return lb.localeCompare(la);
    return String((a && a.display_name) || '').toLowerCase()
      .localeCompare(String((b && b.display_name) || '').toLowerCase());
  });
}

/** Extracts active machine presences with online/offline status for a project card. */
export function cardMachines(repo, machines) {
  const byMachine = new Map((machines || []).map((host) => [host.machine, host]));
  const seen = new Set();
  const out = [];
  for (const p of (repo && repo.presences) || []) {
    if (!p || p.archived_at || !p.machine || seen.has(p.machine)) continue;
    seen.add(p.machine);
    const host = byMachine.get(p.machine) || null;
    const online = typeof p.machine_online === 'boolean'
      ? p.machine_online
      : Boolean(host && host.connector && host.connector.alive);
    out.push({
      machine: p.machine,
      online,
      path: p.path || '',
      role: p.role || '',
    });
  }
  return out.sort((a, b) => {
    if (a.online !== b.online) return a.online ? -1 : 1;
    return a.machine.toLowerCase().localeCompare(b.machine.toLowerCase());
  });
}

/** Builds compact localized activity counters for a project card. */
export function formatActivitySummary(repo, tnFn) {
  const act = (repo && repo.activity) || {};
  const parts = [];
  if (act.live_sessions > 0) parts.push(tnFn('repos.activity_live', act.live_sessions));
  else if (act.recent_sessions > 0) parts.push(tnFn('repos.activity_sessions', act.recent_sessions));
  if (act.open_threads > 0) parts.push(tnFn('repos.activity_threads', act.open_threads));
  else if (act.recent_threads > 0) parts.push(tnFn('repos.activity_recent_threads', act.recent_threads));
  return parts.join(' · ');
}

/** Filters and searches repositories in memory (preserving activity priority). */
export function filterRepositories(items, filter, query) {
  const q = String(query || '').trim().toLowerCase();
  const filtered = (items || []).filter((r) => {
    if (!matchesFilter(r, filter)) return false;
    if (!q) return true;
    const sh = r.sheet || {};
    const hay = [
      r.display_name || '',
      sh.title || '',
      sh.mission || '',
      sh.purpose || '',
      sh.project_key || '',
      ...(r.active_agents || []).map((a) => a.handle),
      ...(r.presences || []).filter((p) => !p.archived_at).map((p) => p.machine),
    ].join(' ').toLowerCase();
    return hay.includes(q);
  });
  return sortRepositoriesByActivity(filtered);
}

/**
 * Merges server `who-handles` results with local repository filtering.
 * Projects matched by `who-handles` appear first in ranked order (`handles` >
 * `referred` > `out_of_scope`, activity-weighted), annotated with `_match`.
 * Remaining local matches (e.g. by machine name or agent handle) follow.
 */
export function mergeWhoHandlesResults(items, whResponse, filter, query) {
  const q = String(query || '').trim();
  if (!q || !whResponse || !Array.isArray(whResponse.results) || whResponse.results.length === 0) {
    return filterRepositories(items, filter, query);
  }
  const byId = new Map((items || []).map((r) => [r.id, r]));
  const seen = new Set();
  const out = [];
  for (const hit of whResponse.results) {
    if (!hit) continue;
    const repo = byId.get(hit.repository_id);
    if (!repo || seen.has(repo.id) || !matchesFilter(repo, filter)) continue;
    seen.add(repo.id);
    out.push({
      ...repo,
      _match: {
        kind: hit.match_kind || 'handles',
        referred_by: Array.isArray(hit.referred_by) ? hit.referred_by : [],
        score: hit.score || 0,
      },
    });
  }
  for (const repo of filterRepositories(items, filter, query)) {
    if (!seen.has(repo.id)) {
      seen.add(repo.id);
      out.push(repo);
    }
  }
  return out;
}

/**
 * Computes `{ depotInitial, machineInitiale }` prefill for opening a new thread
 * directly on a project. Picks the first online machine when available.
 */
export function projectLaunchPrefill(repo, machines) {
  if (!repo) return { depotInitial: '', machineInitiale: '' };
  const hosts = cardMachines(repo, machines);
  const preferred = hosts.find((host) => host.online) || hosts[0] || null;
  const entries = projectMachines(repo, machines);
  const matchingEntry = preferred
    ? entries.find((e) => e.machine === preferred.machine)
    : entries[0];
  const declaredName = matchingEntry
    && Array.isArray(matchingEntry.repositories)
    && matchingEntry.repositories[0]
    && matchingEntry.repositories[0].name;
  const fallbackName = String(repo.display_name || '').trim().split('/').filter(Boolean).pop() || '';
  return {
    depotInitial: String(declaredName || fallbackName || ''),
    machineInitiale: preferred ? preferred.machine : '',
  };
}

/** Counts items per filter chip. */
export function filterCounts(items) {
  const list = items || [];
  return {
    all: list.length,
    active: list.filter((r) => matchesFilter(r, 'active')).length,
    to_review: list.filter((r) => matchesFilter(r, 'to_review')).length,
    stale: list.filter((r) => matchesFilter(r, 'stale')).length,
    archived: list.filter((r) => matchesFilter(r, 'archived')).length,
  };
}

/**
 * Computes the header summary (`total`, `to_review`, `stale`) from a context-scoped list of
 * projects, matching the server's `GET /api/v3/ui/projects` summary rules.
 */
export function repositoriesSummary(items) {
  const list = Array.isArray(items) ? items : [];
  return {
    total: list.length,
    to_review: list.filter((r) => r && r.mark === 'to_review').length,
    stale: list.filter((r) => r && (r.sheet || r.current_version > 0) && r.stale).length,
  };
}

/** Splits a multiline textarea into trimmed non-empty lines. */
export function parseLines(text) {
  return String(text || '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

/** Formats a list of strings as one line per item. */
export function joinLines(items) {
  return (items || []).filter(Boolean).join('\n');
}

/** Parses `topic | target_display_name` lines into reference objects. */
export function parseReferenceLines(text) {
  return parseLines(text).map((line) => {
    const idx = line.indexOf('|');
    if (idx < 0) return { topic: line, target_display_name: '', note: '' };
    return {
      topic: line.slice(0, idx).trim(),
      target_display_name: line.slice(idx + 1).trim(),
      note: '',
    };
  }).filter((r) => r.topic || r.target_display_name);
}

/** Formats internal reference objects as `topic | target_display_name` lines. */
export function formatReferenceLines(refs) {
  return (refs || []).map((r) => {
    const topic = String((r && r.topic) || '').trim();
    const target = String((r && r.target_display_name) || '').trim();
    return target ? `${topic} | ${target}` : topic;
  }).filter(Boolean).join('\n');
}

/** Returns the list of status badge descriptors `{ kind, tone }` for a repository. */
export function repoBadges(repo) {
  if (!repo) return [];
  const out = [];
  if (repo.status === 'archived') out.push({ kind: 'archived', tone: 'muted' });
  if (repo.current_version === 0) out.push({ kind: 'no_sheet', tone: 'warn' });
  if (repo.mark === 'to_review') out.push({ kind: 'to_review', tone: 'bad' });
  if (repo.mark === 'disputed') out.push({ kind: 'disputed', tone: 'bad' });
  if (repo.stale && repo.current_version > 0 && repo.status === 'active') {
    out.push({ kind: 'stale', tone: 'warn' });
  }
  return out;
}

/** Short title shown in list cards (title if set, otherwise display name). */
export function cardHeading(repo) {
  if (!repo) return '';
  const title = repo.sheet && repo.sheet.title ? String(repo.sheet.title).trim() : '';
  return title || repo.display_name || '';
}

// Separators between a project's name and its tagline in a sheet title ("Name — what it is").
const HEADING_SEPARATORS = [' — ', ' – ', ' - ', ' : ', ': ', ' | '];

/**
 * The short name of a project card: the sheet title up to its first tagline separator
 * ("Source Matrix — Data analysis platform" gives "Source Matrix"); the whole heading when
 * there is none. The description already says the rest; the full title goes in the tooltip.
 */
export function cardShortHeading(repo) {
  const full = cardHeading(repo);
  let cut = -1;
  for (const sep of HEADING_SEPARATORS) {
    const i = full.indexOf(sep);
    if (i > 0 && (cut < 0 || i < cut)) cut = i;
  }
  const short = cut > 0 ? full.slice(0, cut).trim() : full;
  return short || full;
}

const KNOWN_PF_KINDS = new Set([
  'agent_handle',
  'other_repository',
  'repository_key',
  'forge_host',
  'machine_name',
  'ip_address',
  'port',
  'path',
  'domain',
]);

const KNOWN_PF_FIELDS = new Set([
  'title',
  'mission',
  'purpose',
  'responsibilities',
  'what_to_ask',
  'out_of_scope',
]);

/** Localizes a pre-flight field path such as `mission` or `out_of_scope[0]`. */
export function formatPreflightField(field, tFn) {
  const raw = String(field || '').trim();
  if (!raw) return '';
  const m = /^([a-z_]+)\[(\d+)\]$/.exec(raw);
  if (m && KNOWN_PF_FIELDS.has(m[1])) {
    return `${tFn(`repos.pf_field_${m[1]}`)} [${Number(m[2]) + 1}]`;
  }
  if (KNOWN_PF_FIELDS.has(raw)) {
    return tFn(`repos.pf_field_${raw}`);
  }
  return raw;
}

/** Localizes a structured pre-flight issue `{ field, kind, matched, message, suggestion }`. */
export function formatPreflightIssue(issue, tFn) {
  if (!issue) return { field: '', message: '', suggestion: '' };
  const field = formatPreflightField(issue.field, tFn);
  const kind = String(issue.kind || '').trim();
  const matched = String(issue.matched || '').trim();
  if (!KNOWN_PF_KINDS.has(kind)) {
    return {
      field,
      message: String(issue.message || ''),
      suggestion: String(issue.suggestion || ''),
    };
  }
  let subKind = kind;
  if (kind === 'ip_address' && matched.toLowerCase() === 'localhost') {
    subKind = 'localhost';
  } else if (kind === 'domain' && /^https?:\/\//i.test(matched)) {
    subKind = 'url';
  }
  const vars = { matched };
  return {
    field,
    message: tFn(`repos.pf_msg_${subKind}`, vars),
    suggestion: tFn(`repos.pf_sug_${subKind}`, vars),
  };
}

/** Localizes semicolon-separated server `mark_reason` messages in the active UI language. */
export function formatMarkReason(raw, tFn, tnFn) {
  const text = String(raw || '').trim();
  if (!text) return '';
  return text
    .split(';')
    .map((part) => {
      const s = part.trim();
      if (!s) return '';
      const pf = /^(\d+)\s+pre-flight issue\(s\) to reformulate$/i.exec(s);
      if (pf) {
        const n = Number(pf[1]);
        return tnFn ? tnFn('repos.mark_preflight', n) : tFn(n <= 1 ? 'repos.mark_preflight_one' : 'repos.mark_preflight_many', { n });
      }
      if (/^title must be written manually for a pro repository before external sharing$/i.test(s)) {
        return tFn('repos.mark_pro_title');
      }
      const rest = /^Restored from v(\d+) with (\d+) pre-flight issue\(s\) or empty title$/i.exec(s);
      if (rest) {
        return tFn('repos.mark_restored_issues', { v: Number(rest[1]), n: Number(rest[2]) });
      }
      return s;
    })
    .filter(Boolean)
    .join(' · ');
}

// -- projects and their machines
// ----------------------------------------------------------------------------
//
// A project is on a machine through a declared presence (`presences[]`: the
// machine and the local path). The tools of a machine declare repositories
// (`GET /api/v3/machines`, `machines[].repositories[]`, each keyed by its local
// path). The approval of a project on a machine is the box of the repository
// its presence meets: the same folder, or one inside the other, as the server
// decides which project a session belongs to. A declared repository that no
// presence claims keeps a place of its own in the directory, without a sheet,
// so that its approval has somewhere to live.

const folder = (filePath) => String(filePath || '').trim().replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();

/**
 * `true` when the declared repository `d` (keyed by its path) and a presence
 * path are the same folder, or one is inside the other. Compared without case.
 */
export function repositoryMeetsPresence(d, presencePath) {
  const a = folder(d && (d.key || d.path));
  const b = folder(presencePath);
  if (!a || !b) return false;
  return a === b || a.startsWith(b + '/') || b.startsWith(a + '/');
}

/** What tells a declared repository apart: its machine and its key. */
export const sheetlessId = (machine, key) => `${machine}|${key}`;

/**
 * Where each repository the machines declare stands in the directory.
 * `claimed`: `"machine|key"` -> the first project whose active presence it
 * meets. `sheetless`: the ones no project claims, each as served plus `machine`
 * and `host` (its machine, for the state of its connector), in the order of the
 * machines and of their repositories.
 */
export function placeRepositories(projects, machines) {
  const claimed = new Map();
  const sheetless = [];
  for (const host of machines || []) {
    for (const d of host.repositories || []) {
      const project = (projects || []).find((p) => (p.presences || []).some(
        (x) => x.machine === host.machine && !x.archived_at && repositoryMeetsPresence(d, x.path)));
      if (project) claimed.set(sheetlessId(host.machine, d.key), project);
      else sheetless.push({ ...d, machine: host.machine, host });
    }
  }
  return { claimed, sheetless };
}

/**
 * The machines of a project and, on each, the declared repositories its
 * presence meets (the deepest presence claims first: a project declared both at
 * the root of a folder and in a sub-folder shows each repository once). One
 * entry per presence, in the order served: `{machine, path, role, archived,
 * host, repositories}`. `host` is null when the machine declared nothing (or
 * is not connected): nothing to approve there.
 */
export function projectMachines(project, machines) {
  const presences = (project && project.presences) || [];
  const byMachine = new Map((machines || []).map((host) => [host.machine, host]));
  const shown = new Set();
  const deepestFirst = presences.map((presence, rank) => ({ presence, rank }))
    .sort((a, b) => folder(b.presence.path).length - folder(a.presence.path).length);
  const entries = deepestFirst.map(({ presence, rank }) => {
    const host = byMachine.get(presence.machine) || null;
    const repositories = ((host && host.repositories) || []).filter((d) => {
      const id = sheetlessId(presence.machine, d.key);
      if (shown.has(id) || !repositoryMeetsPresence(d, presence.path)) return false;
      shown.add(id);
      return true;
    });
    const online = typeof presence.machine_online === 'boolean'
      ? presence.machine_online
      : Boolean(host && host.connector && host.connector.alive);
    return { machine: presence.machine, path: presence.path, role: presence.role || '',
      archived: !!presence.archived_at, online, measured: presence.measured || null, host, repositories, rank };
  });
  return entries.sort((a, b) => a.rank - b.rank).map(({ rank, ...entry }) => entry);
}

const MEASURED_CATEGORIES = [
  'systemd_units',
  'timers',
  'k3s_namespaces',
  'ports',
  'domains',
];

/** Extracts non-empty measured presence rows `{ kind, values }` in display order. */
export function measuredPresenceRows(measured) {
  if (!measured || typeof measured !== 'object') return [];
  const rows = [];
  for (const kind of MEASURED_CATEGORIES) {
    const vals = Array.isArray(measured[kind]) ? measured[kind].filter(Boolean) : [];
    if (vals.length > 0) rows.push({ kind, values: vals });
  }
  return rows;
}

/** The address of the sheet of the project `id`. */
export const projectPath = (id) => `/projects/${id}`;

/** The address of a project a machine declares without a sheet. */
export function sheetlessPath(machine, key) {
  return `/projects/sans-fiche/${encodeURIComponent(machine)}/${encodeURIComponent(key)}`;
}

/**
 * What the address of the Projects screen asks to open: `{id}` (the sheet of a
 * project), `{machine, key}` (a project without a sheet), or null (the list
 * alone). `segments`: the segments after `projects`.
 */
export function projectsTarget(segments) {
  const parts = segments || [];
  if (parts.length === 1 && /^\d+$/.test(parts[0])) return { id: Number(parts[0]) };
  if (parts[0] === 'sans-fiche' && parts.length === 3) {
    return { machine: decodeURIComponent(parts[1]), key: decodeURIComponent(parts[2]) };
  }
  return null;
}

/** Formats one before/after value from a repository sheet diff for compact display. */
export function formatDiffValue(val, emptyLabel = '(empty)') {
  if (val === null || val === undefined || val === '') return emptyLabel;
  if (Array.isArray(val)) {
    if (val.length === 0) return emptyLabel;
    return val.map((item) => {
      if (item && typeof item === 'object') {
        const topic = String(item.topic || '').trim();
        const target = String(item.target_display_name || '').trim();
        return target ? `${topic} → ${target}` : topic;
      }
      return String(item);
    }).join(' · ');
  }
  return String(val);
}

/** Builds the localized summary line for a "For You" project sheet alert card. */
export function formatProjectAlertSummary(alert, tFn) {
  if (!alert) return '';
  if (alert.kind === 'human_version_modified') {
    return tFn('pt.project_alert_human', {
      actor: alert.actor_label || 'agent',
      base: alert.base_version,
      new: alert.new_version,
    });
  }
  if (alert.kind === 'conflicting_edits') {
    return tFn('pt.project_alert_conflict', {
      base: alert.base_version,
      base_author: alert.base_author || 'agent',
      new: alert.new_version,
      new_author: alert.new_author || alert.actor_label || 'agent',
    });
  }
  return tFn('pt.project_alert_dispute', {
    actor: alert.actor_label || 'agent',
    reason: alert.reason || '—',
  });
}

/** Pill tone for a published service state (`draft`, `published`, `withdrawn`). */
export function serviceStateTone(state) {
  if (state === 'published') return 'live';
  if (state === 'withdrawn') return 'warn';
  return 'muted';
}

/** Summarizes collector-measured exposure and audit status for a service card. */
export function serviceExposureSummary(service) {
  const exp = service && service.exposure;
  if (!exp) {
    return {
      measured: false,
      dangerous: false,
      scope: '',
      authRequired: false,
      summary: '',
    };
  }
  const audit = service.exposure_audit || null;
  return {
    measured: true,
    dangerous: Boolean(audit && audit.dangerous_gap),
    scope: String(exp.bind_scope || (exp.public ? 'public' : 'private')),
    authRequired: Boolean(exp.auth_required),
    summary: String((audit && audit.summary) || ''),
  };
}

/** Returns the active repository mandate object, or null when none is active. */
export function activeMandate(repo) {
  const m = repo && repo.mandate;
  if (!m || !m.active || !String(m.scope || '').trim()) return null;
  return m;
}

/** Returns previously revoked mandates from `mandate_history` (newest first). */
export function revokedMandates(repo) {
  const list = (repo && Array.isArray(repo.mandate_history)) ? repo.mandate_history : [];
  return list.filter((m) => m && !m.active);
}
