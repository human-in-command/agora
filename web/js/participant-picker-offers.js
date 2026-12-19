/*
 * Odea v2 — participant-picker-offers.js: loading and applying launch offers,
 * candidates, quotas, arbitration and team scopes for the participant picker.
 * Native ES module, no build tool; wired through the shared context object.
 */

import { tp } from './i18n-pure.js';
import { api, h } from './core.js';
import {
  connectedMachines, initialMachine, machineForRepo, machineRepos, offersWithoutModel, repoIndex, threadContext,
  withoutBlockedTools,
} from './machines-pure.js';
import { readArbitration, readQuotas } from './participant-picker-models.js';

export function applyOffersUpdate(ctx, data) {
  const { draft, opts, created, lines } = ctx;
  ctx.lastOffersData = data;
  const allOnes = (data && data.offers) || [];
  const allInd = (data && data.unavailable) || [];
  const rawActive = data && data.active ? allOnes : [];
  ctx.unavailableOnes = data && data.active ? allInd : [];
  ctx.toolsRefs = [...allOnes, ...allInd];

  if (!ctx.appliqueContext && rawActive.length) {
    ctx.appliqueContext = true;
    const threadCtx = threadContext(opts.participantsFil, rawActive);
    if (threadCtx.depot || threadCtx.machine) ctx.inheritedPlace = threadCtx;
    if (!draft.depot && threadCtx.depot) draft.depot = threadCtx.depot;
    if (!draft.machine && threadCtx.machine) draft.machine = threadCtx.machine;
    if (!created && draft.depot) ctx.choosePlaceOpen = false;
    if (!ctx.chosenDoor && !rawActive.length) ctx.door = 'sessions';
  }

  // The Work / Personal filter applies on the server (`/ui/launch` keeps the prefilled
  // repository; a thread's own launch read is never filtered).
  ctx.offers = rawActive;
  ctx.machinesWithoutOffer = (data && data.machines_without_offer) || [];
  if (data && typeof data.has_thread === 'boolean') ctx.hasThread = data.has_thread;
  ctx.byName = repoIndex(ctx.offers);
  // A tool that knows no model it may run would be refused: said here, before sending.
  const blocked = offersWithoutModel(ctx.offers);
  ctx.byName.outils = withoutBlockedTools(ctx.byName.outils, blocked);
  ctx.unavailableOnes = [...ctx.unavailableOnes, ...blocked.map((o) => ({
    machine: o.machine, tool: o.tool, noModel: true,
    reason: tp('cp.no_usable_model', { outil: ctx.toolLib(o.tool), machine: o.machine }),
  }))];

  const prefMach = (ctx.inheritedPlace && ctx.inheritedPlace.machine) || opts.machineInitiale || '';
  const m = draft.depot
    ? machineForRepo(ctx.offers, draft.depot, draft.machine, prefMach)
    : (machineForRepo(ctx.offers, '', draft.machine, prefMach) || initialMachine(connectedMachines(ctx.offers), draft.machine));
  if (m && m !== draft.machine) draft.machine = m;
  if (draft.depot && !machineRepos(ctx.offers, draft.machine).some((d) => d.nom === draft.depot)
    && !draft.dossier) {
    draft.depot = '';
    ctx.choosePlaceOpen = true;
  }
  ctx.ensureToolValid();
  for (const l of lines) if (l.majOffre) l.majOffre();
  ctx.paintAll();
}

export async function loadPickerData(ctx) {
  ctx.pendingWait = tp('cp.loading_lc');
  ctx.paintAll();
  ctx.status.textContent = '';
  const [cands, launch, quotas, arb] = await Promise.all([
    ctx.opts.candidats().catch((e) => {
      if (e.status !== 401) ctx.status.textContent = (e.body && e.body.why) || tp('cp.unreadable_list');
      return null;
    }),
    ctx.opts.lancement(true).catch(() => null),
    readQuotas(),
    readArbitration(),
  ]);
  ctx.latest = cands || { sessions: [], agents: [] };
  ctx.quotasAccounts = quotas || [];
  ctx.arbitrationView = arb || null;
  ctx.pendingWait = '';
  applyOffersUpdate(ctx, launch || { active: false, offers: [], unavailable: [] });
}

export async function loadPickerTeams(ctx) {
  if (!ctx.created) return;
  let p;
  try { p = await api('GET', '/api/v3/ui/people'); } catch (e) { return; }
  const me = p.me && p.me.login;
  const teams = [];
  ctx.teamNames.clear();
  for (const o of p.organizations || []) {
    for (const t of o.teams || []) {
      if ((t.members || []).includes(me)) {
        const displayName = t.is_default && t.name === 'Général' ? tp('people.team_general') : t.name;
        teams.push({ id: t.id, nom: `${o.name} › ${displayName}`, displayName, general: !!t.is_default });
        ctx.teamNames.set(String(t.id), displayName);
      }
    }
  }
  while (ctx.scope.options.length > 1) ctx.scope.remove(1);
  teams.forEach((c) => ctx.scope.appendChild(h('option', { value: String(c.id), text: c.nom })));
  const preselect = ctx.opts.teamId != null && teams.some((c) => String(c.id) === String(ctx.opts.teamId));
  ctx.scopeBlock.hidden = !preselect && teams.every((c) => c.general);
  if (preselect) {
    ctx.scope.value = String(ctx.opts.teamId);
    ctx.updateSentenceAndFooter();
  } else if (ctx.scopeBlock.hidden) {
    ctx.scope.value = '';
    ctx.updateSentenceAndFooter();
  }
}
