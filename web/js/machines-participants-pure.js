// @ts-check
/*
 * Odea v2 — machines-participants-pure.js: the two-door Participants window: the cards of the invite door and their filter, the index of spawnable repositories, the machine and tool of the spawn door, its sentence and the footer summary. It reads nothing of the other machine modules: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';

// -- the "Participants" window, two doors
// ------------------------------------------------------
//
// Path B of the study: a single window replaces the cascade machine → tool → who, at thread
// creation as at "add…" of an existing thread. "Invite" door: cards (live sessions, agents
// without an open session, humans) that a filter shortens; "Spawn" door: three columns
// (repository, tool, role and brief) and a sentence saying what will happen; "In the
// thread": the chosen ones as chips. Here the grouping, the filter, the index of spawnable
// repositories, the sentence and the footer summary; the labelling (names, tools) stays with
// the window. Tests: tests/front/fenetre-673.test.mjs.

/** "3 sessions": the agreeing count (`tn`), in the interface language. */
const s = (base, n) => tn(base, n);

/**
 * The name of an agent without its tool: "ops-control-zcode" reads "ops-control"
 * under the tool just chosen; the full address stays on hover.
 */
export function agentName(c) {
  const n = c.name || c.handle || '';
  const suffixe = '-' + String(c.agent_type || '').toLowerCase();
  return n.length > suffixe.length && n.toLowerCase().endsWith(suffixe)
    ? n.slice(0, n.length - suffixe.length) : n;
}

/** Lowercase, without accents: the compared form of a card search. */
export function foldCard(v) {
  return String(v || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
}

/**
 * The cards of the "Invite" door, in four groups: live sessions, agents without an open
 * session (Odea spawns them on invitation), agents lent to the team (`prete`) and humans. `brutes`: already labelled cards
 * `{ref, titre, sous, depot, outil, machine, humain, session_id, indisponible,
 * avertissement}`; within each group, by repository (those without one last), then by title.
 */
export function inviteCards(rawOnes) {
  const sortBy = (a, b) => {
    const da = a.depot ? 0 : 1;
    const db = b.depot ? 0 : 1;
    if (da !== db) return da - db;
    return String(a.depot).localeCompare(String(b.depot), 'fr', { sensitivity: 'base' })
      || String(a.titre).localeCompare(String(b.titre), 'fr', { sensitivity: 'base' });
  };
  const l = (rawOnes || []).filter((x) => x && x.ref);
  return {
    vivantes: l.filter((x) => !x.humain && x.session_id != null).sort(sortBy),
    sans: l.filter((x) => !x.humain && !x.prete && x.session_id == null).sort(sortBy),
    pretes: l.filter((x) => !x.humain && x.prete).sort(sortBy),
    humains: l.filter((x) => x.humain).sort(sortBy),
  };
}

/**
 * The filter of the "Invite" door: the query (role, repository, tool, machine) keeps the
 * cards of which a field contains it, accent- and case-insensitive; empty, everything
 * passes. Empty groups disappear.
 */
export function filterCards(groups, query) {
  const q = foldCard(query).trim();
  const guard = (x) => !q || [x.titre, x.sous, x.depot, x.outil, x.machine]
    .some((v) => foldCard(v).includes(q));
  const g = groups || {};
  const filter = (xs) => (xs || []).filter(guard);
  return { vivantes: filter(g.vivantes), sans: filter(g.sans), pretes: filter(g.pretes), humains: filter(g.humains) };
}

/**
 * The spawnable repositories of the offers of the "Spawn" door: one entry per repository,
 * its machines (several: the machine is chosen), its path; `manquant` and `a_approuver` when
 * a listing says so; and for each machine its tools in the server's order. `offers`:
 * `[{machine, tool, repository_details | repositories}]`.
 */
export function repoIndex(offers) {
  const byName = new Map();
  const tools = new Map();
  const detailOf = (o) => (o.repository_details && o.repository_details.length ? o.repository_details
    : (o.repositories || []).map((item) => (item && typeof item === 'object'
      ? { path: null, source: null, to_approve: false, ...item }
      : { name: item, path: null, source: null, to_approve: false })));
  for (const o of offers || []) {
    if (!o || !o.machine || !o.tool) continue;
    if (!tools.has(o.machine)) tools.set(o.machine, []);
    const ts = tools.get(o.machine);
    if (!ts.includes(o.tool)) ts.push(o.tool);
    for (const d of detailOf(o)) {
      if (!d || !d.name) continue;
      if (!byName.has(d.name)) byName.set(d.name, { nom: d.name, chemin: d.path || null,
        machines: [], listings: 0, manquants: 0, aApprouver: false });
      const e = byName.get(d.name);
      e.listings += 1;
      if (d.missing) e.manquants += 1;
      e.aApprouver = e.aApprouver || !!d.to_approve;
      if (!e.machines.includes(o.machine)) e.machines.push(o.machine);
      if (!e.chemin && d.path) e.chemin = d.path;
    }
  }
  const repos = [...byName.values()].map(({ listings: listingList, manquants: missing, aApprouver: toApprove, ...e }) =>
    ({ ...e, manquant: listingList > 0 && missing === listingList, a_approuver: toApprove }))
    .sort((a, b) => String(a.nom).localeCompare(String(b.nom), 'fr', { sensitivity: 'base' }));
  return { depots: repos, outils: tools };
}

/**
 * The offers that cannot launch: their tool needs a known model (`requires_model`) and
 * neither the installation nor one of its accounts declares any.
 */
export function offersWithoutModel(offers) {
  const some = (x) => !!(x && x.models && x.models.length);
  return (offers || []).filter((o) => o && o.requires_model && !some(o) && !(o.accounts || []).some(some));
}

/** `tools` (the Map of `repoIndex`) without the tools of the `blocked` offers, per machine. */
export function withoutBlockedTools(tools, blocked) {
  const out = new Map(tools);
  for (const b of blocked || []) {
    out.set(b.machine, (out.get(b.machine) || []).filter((t) => t !== b.tool));
  }
  return out;
}

/**
 * The CONNECTED machines of the "Spawn" door: those that have an offer (the server only
 * serves live machines: `offers` of GET /v3/ui/launch). In the server's order, once each.
 */
export function connectedMachines(offers) {
  const out = [];
  for (const o of offers || []) {
    if (o && o.machine && o.tool && !out.includes(o.machine)) out.push(o.machine);
  }
  return out;
}

/**
 * The repositories of THIS machine only (same shape as `repoIndex(...).depots`, `machines`
 * carries only it).
 */
export function machineRepos(offers, machineName) {
  if (!machineName) return [];
  return repoIndex((offers || []).filter((o) => o && o.machine === machineName)).depots;
}

/**
 * The preselected machine: the current one if connected, else the first; '' without a
 * connected machine.
 */
/**
 * The "Spawn an agent" door line when a machine is connected but offers no
 * launch (#1039): the first such machine and what it still lacks, in the
 * interface language; null when no connected machine is waiting.
 */
export function connectedMachineBlockerLine(blockers) {
  const b = (blockers || []).find((x) => x && x.machine);
  if (!b) return null;
  return tp(b.reason_code === 'connected_no_agent' ? 'cp.connected_no_agent' : 'cp.connected_no_tool',
    { machine: b.machine });
}

/**
 * Whether a creation is the user's very first thread (#1039): the server
 * says whether any thread exists for them (`has_thread`); unknown (not yet
 * loaded) never folds.
 */
export function isFirstThread(hasAnyThread) {
  return hasAnyThread === false;
}

export function initialMachine(machineList, currentOne) {
  const l = machineList || [];
  return l.includes(currentOne) ? currentOne : (l[0] || '');
}

/**
 * The "Tool" column of the "Spawn" door. With a repository (or a folder), the tools of its
 * machine and its unavailable ones, as before. Without a place chosen yet, the tools of ALL
 * machines: the machine taken by default at opening (the first of the offers) silenced a
 * tool that was only on another machine. An unavailable one is greyed there only if it
 * spawns on no machine, and only once. `outils`: the Map machine → tools of `repoIndex`.
 */
export function offeredTools({ outils: tools, indispos: unavailableOnes, machine: machineName, sansLieu: noPlace }) {
  const ind = unavailableOnes || [];
  if (!noPlace) {
    return { lancables: [...((tools && tools.get(machineName)) || [])],
      indispos: ind.filter((x) => x && x.machine === machineName) };
  }
  const launchable = [];
  for (const ts of (tools ? tools.values() : [])) {
    for (const o of ts) if (!launchable.includes(o)) launchable.push(o);
  }
  const seenOnes = new Set(launchable);
  const leftovers = [];
  for (const x of ind) {
    if (!x || !x.tool || seenOnes.has(x.tool)) continue;
    seenOnes.add(x.tool);
    leftovers.push(x);
  }
  return { lancables: launchable, indispos: leftovers };
}

/**
 * The machine where to spawn `outil`, among `machines` (those of the chosen repository, or
 * all): the current one if allowed and it spawns it, else the first one that spawns it;
 * failing that, the current one if allowed, else the first. `outils`: the Map of
 * `repoIndex`.
 */
export function machineForTool(machineList, tools, tool, currentOne) {
  const l = machineList || [];
  const launched = (m) => ((tools && tools.get(m)) || []).includes(tool);
  if (l.includes(currentOne) && launched(currentOne)) return currentOne;
  const m = l.find(launched);
  if (m) return m;
  if (l.includes(currentOne) || !l.length) return currentOne;
  return l[0];
}

/**
 * The sentence of the "Spawn" door, saying what will happen: "A Claude Code session on
 * workstation, in web-portal, will enter the thread as « Batch reviewer »." `outil`: the
 * label; `dansFil`: "the thread" or "this thread". Without a repository or folder: null
 * (nothing to say yet); without a role, "…" marks the wait.
 */
export function launchSentence({ outil: tool, machine: machineName, depot: repo, dossier: folder, role: roleName, dansFil: inThread }) {
  if (!repo && !folder) return null;
  const ou = folder ? tp('machines.launch_in_folder', { dossier: folder }) : tp('machines.launch_in_repo', { depot: repo });
  const name = String(roleName || '').trim() || '…';
  return tp('machines.launch_phrase', { outil: tool || '—', machine: machineName || '—', ou,
    fil: inThread || tp('cp.the_thread'), nom: name });
}

/**
 * The footer summary of the window: "1 participant · woken at creation" when creation comes
 * with no spawn, else "N participants · M session will be spawned"; when adding to a thread,
 * no "woken at creation". `participants`: everything chosen (chips); `lancees`: the machines
 * without a session and the new sessions.
 */
export function footerText({ participants, lancees: launchedOnes, creation: created }) {
  const n = Math.max(0, participants | 0);
  const m = Math.max(0, launchedOnes | 0);
  if (!n) return tp('machines.pied_none');
  const head = s('machines.participants', n);
  if (!m) return created ? tp('machines.pied_woken', { tete: head, etat: tn('machines.woken', n) }) : head;
  return `${head} · ${tn('machines.launched', m)}`;
}

/**
 * The "Without an open session" group of the "Invite" door is folded until it has been
 * opened AND no search queries it: a line "Without an open session · 38 ›", unfoldable; the
 * filter, if it has text, unfolds it and searches it too.
 */
export function noSessionFold(opened, query) {
  return !opened && !String(query || '').trim();
}
