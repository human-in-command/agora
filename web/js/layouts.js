/*
 * Agora v2 — interface, layouts.js:
 * making an agent available to a team, from the machine that carries it; the "Agents de
 * l'équipe" panel of the People screen. The owner makes it available, modifies (direction,
 * expiry) and withdraws; team members see the agent's name and its owner, neither machine
 * nor plan. The rules and request bodies: layout-pure.js (tested). The actions
 * themselves are the server's (routes/availability.py): nothing here decides who may do what,
 * the server answers 404 out of scope.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { ago, api, clear, errorBox, h, tag, when } from './core.js';
import { unfilteredPath } from './context-filter-pure.js';
import { tn, tp } from './i18n-pure.js';
import { machineAgents, stopByDefault, liaisonStop, liaisonChoice, creationBody, changeBody,
  availableTeams, implications, directionLabel, teamAgentOptions, teamHumanOptions, canMakeAvailable,
  cardSentence, withdrawalText, toLocalField, expiryLabel, availableAgentsForTeam, mergeTeamAgents,
  myLentAgentsSummary, machineLentSummary } from './layout-pure.js';
import { activityState, activitySentence, activityTitle } from './share-pure.js';

/**
 * What the machine view needs to know to show the button and the cards: the offered teams
 * and the user's availabilities. A failure (old server, network) does not block the Machines
 * view: nothing is displayed.
 */
/** `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll). */
export async function readDispositions(opts) {
  try {
    const [people, availabilities] = await Promise.all([
      api('GET', '/api/v3/ui/people', undefined, opts), api('GET', '/api/v3/ui/availabilities', undefined, opts)]);
    return { equipes: availableTeams(people), items: availabilities.items || [] };
  } catch (e) { return { equipes: [], items: [] }; }
}

function field(label, el, id) {
  return h('div', { class: 'field' }, h('label', { for: id, text: label }), el);
}

/**
 * The form to make available (`dispo` absent) or to modify (`dispo`: direction and expiry
 * only). Supports either a fixed `agent` with a `equipes` selector, or a fixed `teamFixed`
 * with an `agents` selector (used on the Teams screen). `fini()` after a successful action.
 */
function form({ agent, agents, equipes: teams, teamFixed, dispo: availability, fini: done, annuler: cancel }) {
  const id = `dispo-${availability ? availability.id : (teamFixed ? `t${teamFixed.id}` : agent.handle)}`;
  const msg = h('div', { class: 'pp-msg', role: 'status' });
  const agentList = agents || (agent ? [agent] : []);
  const agentSel = !availability && !agent && agentList.length
    ? h('select', { id: `${id}-ag` },
      agentList.map((a) => h('option', { value: a.handle, text: `${a.name} (${a.machine})` })))
    : null;
  const selectedAgent = () => (agent || agentList.find((a) => a.handle === (agentSel && agentSel.value)) || agentList[0] || null);
  const team = !availability && !teamFixed ? h('select', { id: `${id}-eq` },
    (teams || []).map((e) => h('option', { value: String(e.id), text: e.nom }))) : null;
  const direction = h('select', { id: `${id}-sens` },
    ['listen', 'open', 'both'].map((s) => h('option', { value: s, text: directionLabel(s),
      selected: s === (availability ? availability.direction : 'listen') })));
  const end = h('input', { id: `${id}-fin`, type: 'datetime-local', class: 'nf-in',
    value: availability ? toLocalField(availability.expires_at) : '' });
  // Spawn a liaison, or designate an already open session.
  const liaisonSel = !availability ? h('select', { id: `${id}-liaison` }) : null;
  const liaisonWrap = liaisonSel ? field(tp('disp.field_liaison'), liaisonSel, `${id}-liaison`) : null;
  const syncLiaison = () => {
    if (!liaisonSel || !liaisonWrap) return;
    const cur = selectedAgent();
    const openOnes = (cur && cur.ouvertes) || [];
    clear(liaisonSel);
    if (!openOnes.length) {
      liaisonWrap.hidden = true;
      return;
    }
    liaisonWrap.hidden = false;
    liaisonChoice(openOnes).forEach((c) => liaisonSel.appendChild(h('option', { value: c.valeur, text: c.texte })));
  };
  syncLiaison();
  if (agentSel) agentSel.addEventListener('change', syncLiaison);

  const validate = h('button', { class: 'btn small primary', type: 'button',
    text: availability ? tp('common.save') : tp('disp.share_btn') });
  validate.addEventListener('click', async () => {
    validate.disabled = true;
    clear(msg);
    try {
      if (availability) {
        const body = changeBody(availability, { direction: direction.value, expiration: end.value });
        if (Object.keys(body).length) await api('PATCH', `/api/v3/ui/availabilities/${availability.id}`, body);
      } else {
        const cur = selectedAgent();
        const tid = teamFixed ? teamFixed.id : Number(team.value);
        await api('POST', '/api/v3/ui/availabilities', creationBody({
          handle: cur.handle, teamId: tid, direction: direction.value, expiration: end.value,
          session: liaisonSel && !liaisonWrap.hidden ? liaisonSel.value : null }));
      }
      done();
    } catch (e) {
      validate.disabled = false;
      if (e.status !== 401) msg.appendChild(errorBox(e));
    }
  });
  return h('div', { class: 'availability-form confirm' },
    agentSel ? field(tp('disp.field_agent'), agentSel, `${id}-ag`) : null,
    team ? field(tp('disp.field_team'), team, `${id}-eq`) : null,
    field(tp('disp.field_direction'), direction, `${id}-sens`),
    liaisonWrap,
    field(tp('disp.field_until'), end, `${id}-fin`),
    !availability ? h('ul', { class: 'availability-involved' }, implications().map((t) => h('li', { text: t }))) : null,
    h('div', { class: 'actions' }, validate,
      h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: cancel })),
    msg);
}

/**
 * Withdrawal: a confirmation strip, "also stop the liaison" checked by default while it is
 * running.
 */
function withdrawalStrip(availability, done, cancel) {
  const msg = h('div', { class: 'pp-msg', role: 'status' });
  const stop = h('input', { type: 'checkbox', id: `dispo-stop-${availability.id}`, checked: stopByDefault(availability) });
  const go = h('button', { class: 'btn small danger', type: 'button', text: tp('disp.remove_btn') });
  go.addEventListener('click', async () => {
    go.disabled = true;
    clear(msg);
    try {
      const r = await api('DELETE', `/api/v3/ui/availabilities/${availability.id}`);
      const filePath = liaisonStop(r.stop_liaison, stop.checked);
      if (filePath) {
        try { await api('POST', filePath, {}); } catch (e) {
          if (e.status !== 401) { done(); return; }   // withdrawn: the refused stop is read on the
                                                      // Sessions view
        }
      }
      done();
    } catch (e) {
      go.disabled = false;
      if (e.status !== 401) msg.appendChild(errorBox(e));
    }
  });
  return h('div', { class: 'availability-withdrawal confirm' },
    h('div', { text: withdrawalText(availability) }),
    availability.liaison && availability.liaison.open ? h('label', { class: 'availability-stop', for: stop.id }, stop,
      h('span', { text: tp('disp.stop_liaison') })) : null,
    h('div', { class: 'actions' }, go,
      h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: cancel })),
    msg);
}

/**
 * The "<team> activity" section of an availability: the announcements the agent has made or
 * taken in the team: who, when, state, link to the thread (the 1-1 of the take, else that of
 * the announcement). Read on opening, reread at each opening; no notification.
 */
function activitySection(availability) {
  const body = h('div', { class: 'dispo-activite' });
  const det = h('details', { class: 'availability-panel' },
    h('summary', { text: activityTitle(availability) }), body);
  det.addEventListener('toggle', async () => {
    if (!det.open) return;
    clear(body).appendChild(h('div', { class: 'faint', text: tp('people.reading') }));
    try {
      const r = await api('GET', `/api/v3/ui/availabilities/${availability.id}/activity`);
      clear(body);
      if (!r.items.length) body.appendChild(h('div', { class: 'faint', text: tp('disp.no_activity') }));
      r.items.forEach((x) => body.appendChild(h('div', { class: 'pp-line availability-line' },
        h('div', { class: 'pp-who' },
          h('b', { text: x.excerpt || x.extrait || x.subject || tp('disp.announce_n', { id: x.message_id }) }),
          h('span', { class: 'faint', text: activitySentence(x) })),
        tag(activityState(x.state), x.state === 'taken' ? 'op' : x.state === 'open' ? 'equipe' : 'faint'),
        h('span', { class: 'faint', title: when(x.at), text: ago(x.at) }),
        h('a', { class: 'link', href: `/threads/${x.thread_id}`, text: tp('disp.open_thread') }))));
    } catch (e) {
      clear(body);
      if (e.status !== 401) body.appendChild(errorBox(e));
    }
  });
  return det;
}

/**
 * An availability on the agent's card: the sentence, the state of the liaison, Modify,
 * Withdraw; and its activity in the team.
 */
function availabilityCard(availability, reload) {
  const zone = h('div', { class: 'dispo-zone' });
  const close = () => clear(zone);
  const liaison = availability.liaison;
  return h('div', { class: 'availability-card' },
    h('div', { class: 'availability-sentence' },
      h('span', { text: cardSentence(availability) }),
      availability.active ? null : tag(tp('disp.inactive'), 'warn', tp('disp.inactive_tip')),
      liaison ? tag(liaison.open ? tp('disp.liaison_named', { nom: liaison.role || liaison.code }) : tp('disp.liaison_stopped'),
        liaison.open ? 'op' : 'faint') : null),
    h('div', { class: 'actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('disp.edit_btn'), onclick: () => {
        clear(zone).appendChild(form({ dispo: availability, fini: reload, annuler: close })); } }),
      h('button', { class: 'btn small danger', type: 'button', text: tp('disp.remove_btn'), onclick: () => {
        clear(zone).appendChild(withdrawalStrip(availability, reload, close)); } })),
    activitySection(availability),
    zone);
}

/**
 * The "Available" block of a machine: one agent per line, with its availabilities and, if
 * there is a team to do it in, the button. Nothing at all when there is neither an agent,
 * nor an offered team, nor an availability.
 */
export function dispositionsBlock(machineEntry, state, reload) {
  const agents = machineAgents(machineEntry.sessions);
  const lines = agents.map((a) => {
    const theirs = state.items.filter((d) => d.agent.name === a.name && d.agent.machine === a.machine);
    const alreadyIn = new Set(theirs.map((d) => d.team.id));
    const freeOnes = state.equipes.filter((e) => !alreadyIn.has(e.id));
    if (!theirs.length && !canMakeAvailable(freeOnes)) return null;
    const zone = h('div', { class: 'dispo-zone' });
    const button = canMakeAvailable(freeOnes) ? h('button', { class: 'btn small', type: 'button',
      text: tp('disp.share_btn'), onclick: () => {
        clear(zone).appendChild(form({ agent: a, equipes: freeOnes, fini: reload, annuler: () => clear(zone) })); } }) : null;
    return h('div', { class: 'availability-agent' },
      h('div', { class: 'availability-name' }, h('b', { text: a.name }),
        h('span', { class: 'faint', text: ` · ${tn('disp.sessions', a.sessions)}` }), button),
      theirs.map((d) => availabilityCard(d, reload)), zone);
  }).filter(Boolean);
  if (!lines.length) return null;
  return h('div', { class: 'inv-group availability-block' },
    h('div', { class: 'inv-title', text: tp('disp.section_title') }), lines);
}

/**
 * Always-expanded "Agents shared with the team" section on a team card of the Teams screen.
 * Shows every agent shared with the team, inline Edit/Remove controls for the user's own
 * shared agents, an "Invite to a thread…" action for teammates' agents, and a prominent
 * "+ Share one of my agents" button opening the sharing form pre-filled for this team.
 */
export function teamAgentsSection(team, { myAvailabilities = [], myAgents = [], myLogin = null, reload = () => {}, onInviteInThread = null } = {}) {
  const countBadge = h('span', { class: 'team-agents-count', hidden: true });
  const formZone = h('div', { class: 'dispo-zone' });
  const body = h('div', { class: 'dispo-agents' },
    h('div', { class: 'faint', text: tp('people.reading') }));

  const lendable = availableAgentsForTeam(myAgents, myAvailabilities, team.id);
  const lendBtn = myAgents.length
    ? h('button', { class: 'btn small team-lend-btn', type: 'button', text: tp('disp.lend_btn'),
      onclick: () => {
        if (formZone.childNodes.length) { clear(formZone); return; }
        if (!lendable.length) {
          formZone.appendChild(h('div', { class: 'confirm faint', text: tp('disp.no_agent_to_lend') }));
          return;
        }
        formZone.appendChild(form({
          agents: lendable,
          teamFixed: team,
          fini: reload,
          annuler: () => clear(formZone),
        }));
      } })
    : null;

  const renderRows = (items) => {
    clear(body);
    const merged = mergeTeamAgents(items, myAvailabilities, team.id, myLogin);
    countBadge.textContent = String(merged.length);
    countBadge.hidden = merged.length === 0;
    if (!merged.length) {
      body.appendChild(h('div', { class: 'faint team-agents-empty', text: tp('people.no_team_agent') }));
      return;
    }
    merged.forEach((a) => {
      const av = a.availability;
      const rowZone = h('div', { class: 'dispo-zone' });
      const closeRow = () => clear(rowZone);
      const liaisonOpen = av && av.liaison ? !!av.liaison.open : a.listening;
      const statusTag = liaisonOpen
        ? tag(tp('disp.liaison_active'), 'op')
        : tag(tp('people.not_listening'), 'faint');
      const dirTag = tag(directionLabel(a.direction), 'faint');
      const inactiveTag = av && av.active === false
        ? tag(tp('disp.inactive'), 'warn', tp('disp.inactive_tip')) : null;
      const metaParts = [
        a.isMine ? tp('disp.lent_by_you') : tp('disp.lent_by', { qui: a.ownerDisplay }),
        a.isMine && av && av.agent && av.agent.machine ? tp('disp.from_machine', { machine: av.agent.machine }) : null,
        a.isMine && av && av.liaison && av.liaison.open
          ? tp('disp.liaison_named', { nom: av.liaison.role || av.liaison.code }) : null,
        expiryLabel(a.expires_at),
      ].filter(Boolean).join(' · ');

      const actions = [];
      if (a.isMine && av) {
        actions.push(
          h('button', { class: 'btn small', type: 'button', text: tp('disp.edit_btn'), onclick: () => {
            clear(rowZone).appendChild(form({ dispo: av, fini: reload, annuler: closeRow }));
          } }),
          h('button', { class: 'btn small danger', type: 'button', text: tp('disp.remove_btn'), onclick: () => {
            clear(rowZone).appendChild(withdrawalStrip(av, reload, closeRow));
          } }),
        );
      } else if (!a.isMine && onInviteInThread) {
        actions.push(
          h('button', { class: 'btn small', type: 'button', text: tp('disp.invite_in_thread'),
            onclick: () => onInviteInThread(team.id) }),
        );
      }

      body.appendChild(h('div', { class: 'team-agent-row' + (a.isMine ? ' mine' : '') },
        h('div', { class: 'team-agent-main' },
          h('div', { class: 'team-agent-head' },
            h('b', { text: a.name }),
            statusTag,
            dirTag,
            inactiveTag),
          h('div', { class: 'team-agent-meta faint', text: metaParts })),
        actions.length ? h('div', { class: 'team-agent-actions' }, actions) : null,
        a.isMine && av ? h('div', { class: 'team-agent-extra' }, activitySection(av), rowZone)
          : h('div', { class: 'team-agent-extra' }, rowZone)));
    });
  };

  api('GET', `/api/v3/ui/teams/${team.id}/agents`)
    .then((r) => renderRows(r.items || []))
    .catch((e) => {
      clear(body);
      if (e.status !== 401) body.appendChild(errorBox(e));
    });

  return h('div', { class: 'team-agents-section' },
    h('div', { class: 'team-agents-head' },
      h('div', { class: 'team-agents-title' },
        h('span', { text: tp('disp.team_agents_title') }),
        countBadge),
      lendBtn),
    formZone,
    body);
}

/**
 * Legacy alias kept for compatibility; renders the always-expanded team agents section.
 */
export function teamAgentsPanel(team) {
  return teamAgentsSection(team);
}

/**
 * "My shared agents" summary card for the Teams screen: lists all active availabilities
 * across all teams with quick stats and inline Edit/Remove controls.
 */
export function myLentAgentsCard(availabilities, reload) {
  const summary = myLentAgentsSummary(availabilities);
  const stats = summary.items.length
    ? h('div', { class: 'pp-lent-stats' },
      h('div', { class: 'pp-lent-stat' },
        h('b', { text: String(summary.totalAgents) }),
        h('span', { class: 'faint', text: summary.totalAgents === 1 ? tp('disp.stat_agents_one') : tp('disp.stat_agents_many') })),
      h('div', { class: 'pp-lent-stat' },
        h('b', { text: String(summary.totalTeams) }),
        h('span', { class: 'faint', text: summary.totalTeams === 1 ? tp('disp.stat_teams_one') : tp('disp.stat_teams_many') })),
      h('div', { class: 'pp-lent-stat live' },
        h('b', { text: String(summary.activeLiaisons) }),
        h('span', { class: 'faint', text: summary.activeLiaisons === 1 ? tp('disp.stat_liaisons_one') : tp('disp.stat_liaisons_many') })))
    : null;

  const list = summary.items.length
    ? h('div', { class: 'pp-lent-list' }, summary.items.map((item) => {
      const zone = h('div', { class: 'dispo-zone' });
      const close = () => clear(zone);
      return h('div', { class: 'pp-lent-row' },
        h('div', { class: 'pp-lent-row-top' },
          h('div', { class: 'pp-lent-who' },
            h('span', { class: 'pp-lent-dot' + (item.liaisonOpen ? ' on' : ''), 'aria-hidden': 'true' }),
            h('b', { text: item.agentName }),
            item.teamName ? tag(item.teamName, 'equipe') : null),
          h('div', { class: 'pp-lent-actions' },
            h('button', { class: 'link', type: 'button', text: tp('disp.edit_btn'), onclick: () => {
              clear(zone).appendChild(form({ dispo: item.raw, fini: reload, annuler: close }));
            } }),
            h('button', { class: 'link danger', type: 'button', text: tp('disp.remove_btn'), onclick: () => {
              clear(zone).appendChild(withdrawalStrip(item.raw, reload, close));
            } }))),
        zone);
    }))
    : h('p', { class: 'faint hint', text: tp('disp.my_lent_empty') });

  return h('div', { class: 'card pp-lent-card' },
    h('div', { class: 'pp-title', text: tp('disp.my_lent_title') }),
    stats,
    list);
}

/**
 * Single discreet read-only summary line for a machine card on the Machines screen,
 * linking directly to the Teams view. Returns null when the machine has no shared agents.
 */
export function machineLentSummaryLine(machineName, availabilities) {
  const summary = machineLentSummary(machineName, availabilities);
  if (!summary) return null;
  const teamsText = summary.teams.join(', ');
  const label = summary.count === 1
    ? tp('disp.machine_lent_one', { n: summary.count, equipes: teamsText })
    : tp('disp.machine_lent_many', { n: summary.count, equipes: teamsText });
  return h('div', { class: 'mc-lent-summary' },
    h('span', { class: 'mc-lent-pill', text: `↗ ${label}` }),
    h('span', { class: 'faint', text: ' — ' }),
    h('a', { class: 'link', href: '/people', text: tp('disp.manage_in_teams') }));
}

/**
 * The "Add a participant" selector of a team thread: the team's humans first (by their
 * address `login@agora`), then its agents (`dispo:<n>`), never a machine. `alreadyNames`:
 * the humans already in the thread. Without the People screen (refused), agents only.
 */
export async function teamCandidates(teamId, alreadyNames, alreadyAgents) {
  const [r, people] = await Promise.all([
    api('GET', `/api/v3/ui/teams/${teamId}/agents`),
    api('GET', unfilteredPath('/api/v3/ui/people')).catch(() => null)]);
  return [...teamHumanOptions(people, teamId, alreadyNames), ...teamAgentOptions(r.items, alreadyAgents)];
}
