/*
 * Odea v2 — the user's interface, participants.js:
 * Thread participants card: participant badges, cognitive tier patching, team owner marks,
 * guest presence rows, and hub re-exports of context gauge (`participants-gauge.js`) and
 * participant actions/strips/listening (`participants-actions.js`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, sessionAddress, api, modelBadge, h, HUMAN_TYPE, identText, doSessionName,
  textPresence, when } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { localizeServerText, tp } from './i18n-pure.js';
import { presenceLine, guestsSig, isGatewayParticipant } from './guest-presence-pure.js';
import { humanPresenceLine, humanLastMessageText } from './human-presence-pure.js';
import { hibernatedBadge, showsHibernatedBadge } from './warm-hibernate-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';
import { getCurrentUser } from './state.js';
import { authorName } from './messages.js';
import { cognitiveTierForSession } from './model-selection-pure.js';
import { effortLevel } from './model-pure.js';
import { updateOffersOpen } from './participant-picker.js';
import { teamParticipantTitle, participantOwnerLabel, groupTeamParticipants } from './layout-pure.js';
import { menuButton, closeMenu, humanItems, doOpenMenu } from './session-actions.js';
import { canRemoveParticipant, isMyLine } from './session-actions-pure.js';
import { participantMarkEl } from './activity.js';
import { t as tr } from './i18n.js';
import { gauge, measuresText, toolIcon } from './participants-gauge.js';
import { addButton, attachThreadStrip, leaveStrip, participantActions, readLaunch,
  setStrip } from './participants-actions.js';

export { GAUGE_THRESHOLD, gauge, measureAge, measuresText } from './participants-gauge.js';
export { openNewThread, orphelinesEndPropose, readListening, updateMarksListening } from './participants-actions.js';

const FOLD_PEOPLE = 6;

// -- the cognitive tier of a session -------------------------------------------------------

let arbitration = { at: 0, view: null, pending: false };

function readArbitration() {
  if (arbitration.view && Date.now() - arbitration.at < 60000) return arbitration.view;
  if (arbitration.pending) return arbitration.view;
  arbitration.pending = true;
  api('GET', '/api/v3/ui/model-selection')
    .then((view) => {
      arbitration = { at: Date.now(), view, pending: false };
      applyCognitiveTiers();
    })
    .catch(() => { arbitration.pending = false; });
  return arbitration.view;
}

/** The tier badge of a session participant, or null when nothing says its tier. */
function cognitiveBadge(p) {
  const t = cognitiveTierForSession(p, arbitration.view);
  if (!t) return null;
  return h('span', { class: 'tag modele ppl-niveau', text: t.label,
    title: t.tooltip || t.label, 'aria-label': t.tooltip || t.label });
}

/**
 * Puts the tier of each session of the participants card in place, once the arbitration
 * view is known: the raw model pill gives way to the cognitive tier (the exact model +
 * effort stays on hover); an unresolved model keeps its pill.
 */
function applyCognitiveTiers() {
  const card = $('.thread-people');
  if (!card || !arbitration.view) return;
  $$('.ppl[data-tier-model]', card).forEach((chip) => {
    const badge = $('.ppl-l2 .tag.modele', chip);
    if (!badge || badge.classList.contains('ppl-niveau')) return;
    const t = cognitiveTierForSession(
      { model: chip.dataset.tierModel, effort: chip.dataset.tierEffort || null,
        requested_level: chip.dataset.requestedLevel || null }, arbitration.view);
    if (!t) return;
    badge.classList.add('ppl-niveau');
    badge.textContent = t.label;
    badge.title = t.tooltip || t.label;
    badge.setAttribute('aria-label', t.tooltip || t.label);
  });
}

// -- team agents owner marks ---------------------------------------------------------------

const teamOwnersCache = new Map();

function readTeamAgentsOwners(teamId) {
  if (!teamId) return Promise.resolve(null);
  const c = teamOwnersCache.get(teamId);
  if (c && Date.now() - c.at < 30000) return Promise.resolve(c.owners);
  return api('GET', `/api/v3/ui/teams/${teamId}/agents`)
    .then((r) => {
      const owners = new Map();
      for (const a of (r && r.items) || []) {
        const who = a.owner && (a.owner.display_name || a.owner.login);
        if (a.name && who) owners.set(String(a.name).toLowerCase(), String(who));
      }
      teamOwnersCache.set(teamId, { at: Date.now(), owners });
      return owners;
    })
    .catch(() => (c ? c.owners : null));
}

function applyTeamOwnersToDom(owners) {
  if (!owners || !owners.size) return;
  $$('.thread-people .ppl.lent[data-lent-agent]').forEach((chip) => {
    const owner = owners.get(chip.dataset.lentAgent);
    if (!owner) return;
    let badge = $('.ppl-lent', chip);
    if (!badge) {
      badge = h('span', { class: 'ppl-lent' });
      const l2 = $('.ppl-l2', chip);
      if (l2) l2.prepend(badge);
      else chip.appendChild(h('div', { class: 'ppl-l2' }, badge));
    }
    badge.textContent = tp('disp.lent_by', { qui: owner });
    badge.hidden = false;
  });
  $$('.messages .msg[data-lent-agent]').forEach((msgEl) => {
    const owner = owners.get(msgEl.dataset.lentAgent);
    if (!owner) return;
    msgEl.classList.add('msg-lent-agent');
    const who = $('.msg-who', msgEl);
    if (!who) return;
    let badge = $('.msg-lent', who);
    if (!badge) {
      badge = h('span', { class: 'msg-lent' });
      const nameEl = $('.msg-name', who);
      if (nameEl) nameEl.after(badge);
      else who.appendChild(badge);
    }
    badge.textContent = tp('disp.lent_by', { qui: owner });
    badge.hidden = false;
  });
}

// -- participant chips & card --------------------------------------------------------------

function pplChip(p, codes, actionsList, team, me, ownersMap) {
  const human = p.agent_type === HUMAN_TYPE;
  const fullAddr = human ? null : formatAgentAddress(p, { shortModel: false });
  const title = [human ? (p.handle || authorName(p)) : (fullAddr || sessionAddress(p)),
    human ? tp('ppl.human_reads', { nom: authorName(p) }) : [sessionAddress(p), identText(p)].filter(Boolean).join(' · '),
    human ? null
      : p.session_code ? textPresence(p)
      : p.session_id != null ? tp('ppl.session_n', { n: p.session_id })
      : tp('ppl.all_sessions_count'),
    p.role === 'creator' ? tp('ppl.thread_creator') : tp('ppl.member'),
    tp('ppl.joined', { quand: when(p.joined_at), par: p.added_by ? tp('ppl.added_by', { qui: p.added_by }) : '' }),
    p.reads_from ? tp('ppl.reads_from', { n: p.reads_from })
      : tp('ppl.sees_all')];
  if (!p.session_code && codes && codes.get(p.handle))
    title.push(tp('ppl.sessions_spoke', { codes: [...codes.get(p.handle)].map((c) => tp('ev.quoted', { texte: c })).join(', ') }));
  const hibernated = !human && showsHibernatedBadge(p);
  // A hibernated session's context measure predates its sleep: the badge tip
  // (handoff note only) replaces it, never a live share in the tooltip (#1039).
  if (p.metrics && !hibernated) title.push(measuresText(p.metrics));
  const hibBadge = hibernated ? hibernatedBadge(p) : null;
  const answerLine = human ? null : sessionAnswerLine(p.answer);
  if (hibBadge) title.push(hibBadge.tip);
  if (answerLine) title.push(answerLine);
  const text = team && !human
    ? [teamParticipantTitle(p), hibBadge ? hibBadge.tip : null].filter(Boolean).join('\n')
    : title.filter(Boolean).join('\n');
  const attrs = {
    class: 'ppl' + (human ? ' humain' : '') + (team && !human ? ' lent' : '') + (hibernated ? ' hibernated' : ''),
    title: text,
    dataset: { h: p.handle, titre: text },
  };
  if (hibernated) attrs.dataset.hibernated = '1';
  if (p.session_id != null) attrs.dataset.s = String(p.session_id);
  if (team && !human) {
    const bare = String(p.name || (p.handle || '').split('@')[0] || '').toLowerCase();
    if (bare) attrs.dataset.lentAgent = bare;
  }
  if (!human) attrs.class += ' agent';
  if (p.warning) { attrs.class += ' sourd'; attrs.title = text + '\n⚠ ' + localizeServerText(p.warning); }
  if (human) {
    const pres = me ? null : humanPresenceLine(p.presence);
    const lastMsg = me ? null : humanLastMessageText(p.last_message_at, p.last_message_since_s, { includeEmpty: false });
    const presText = [pres && pres.texte, lastMsg].filter(Boolean).join(' · ');
    const presState = (pres && pres.etat) || 'offline';
    if (presText) attrs.title = `${text}\n${presText}`;
    return h('span', attrs,
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { class: 'ppl-name', text: authorName(p) }),
      me ? h('span', { class: 'ppl-you', text: tp('ppl.you_dot') }) : null,
      presText ? h('span', { class: `ppl-presence ppl-presence-${presState}`, text: presText }) : null,
      actionsList ? menuButton(authorName(p), () => actionsList(p)) : null);
  }
  const owner = team ? participantOwnerLabel(p, ownersMap) : null;
  const tier = cognitiveBadge(p);
  if (!tier && p.model) {
    attrs.dataset.tierModel = p.model;
    if (p.requested_level != null) attrs.dataset.requestedLevel = String(p.requested_level);
    const eff = effortLevel(p.effort);
    if (eff) attrs.dataset.tierEffort = eff;
  }
  const meta = [
    hibBadge ? h('span', { class: 'ppl-hib', title: hibBadge.tip, text: hibBadge.text }) : null,
    owner ? h('span', { class: 'ppl-lent', text: tp('disp.lent_by', { qui: owner }) }) : null,
    tier || modelBadge(p.model, p.effort, p),
    !hibernated && p.metrics && (p.metrics.context_used != null || p.metrics.state === 'failed')
      ? gauge(p.metrics, true, { sansAgeFrais: true }) : null,
  ].filter(Boolean);
  return h('div', attrs,
    h('div', { class: 'ppl-l1' },
      h('span', { class: hibernated ? 'lm hibernated' : 'lm', 'aria-hidden': 'true' }),
      toolIcon(p.agent_type),
      h('span', { class: 'ppl-name' + (p.session_role ? ' role' : ''), text: doSessionName(p) }),
      hibernated ? null : participantMarkEl(p.session_id, p.handle),
      actionsList ? menuButton(doSessionName(p), () => actionsList(p)) : null),
    meta.length ? h('div', { class: 'ppl-l2' }, ...meta) : null);
}

export function peopleCard(t, codes) {
  const removable = t.state !== 'archived';
  const addition = removable ? addButton(t) : null;
  const zone = h('div', { class: 'ppl-confirme', hidden: true });
  attachThreadStrip(t.id, zone);
  const quit = removable ? () => setStrip(t.id, leaveStrip(t)) : null;
  const meUser = getCurrentUser();
  const team = t.scope === 'team';
  const actionsOf = (p) => {
    if (p.agent_type !== HUMAN_TYPE) {
      if (!removable) return null;
      if (p.is_mine === false && !canRemoveParticipant(t, p, meUser)) return null;
      return (q) => participantActions(t, q);
    }
    return isMyLine(t, p, meUser) ? () => ({ titre: tp('ppl.you_in_thread'), items: humanItems(t, quit) }) : null;
  };
  const all = (t.participants || []).filter((p) => !isGatewayParticipant(p));
  const maLine = all.find((p) => isMyLine(t, p, meUser)) || null;
  const maPill = maLine ? (() => {
    const b = h('button', {
      class: 'ppl-you-pill', type: 'button',
      'aria-haspopup': 'menu', 'aria-expanded': 'false',
      title: tp('ppl.you_take_part', { nom: authorName(maLine) }),
    },
    h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
    h('span', { text: tr('threads.you') }),
    h('span', { class: 'ppl-you-chevron', 'aria-hidden': 'true', text: '▾' }));
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (b.getAttribute('aria-expanded') === 'true') { closeMenu(); return; }
      doOpenMenu(b, () => ({ titre: tp('ppl.x_in_thread', { nom: authorName(maLine) }), items: humanItems(t, quit) }));
    });
    return b;
  })() : null;
  const teamId = team && t.team ? t.team.id : null;
  const cachedOwners = teamId && teamOwnersCache.get(teamId) ? teamOwnersCache.get(teamId).owners : null;
  readArbitration();
  const body = h('div', { class: 'people' + (team ? ' people-team' : '') });
  if (team) {
    const grouped = groupTeamParticipants(all, HUMAN_TYPE, t.pending_invites);
    if (!grouped.humans.length && !grouped.agents.length && !grouped.pending.length) {
      body.appendChild(h('p', { class: 'faint ppl-empty', text: tp('ppl.no_participant') }));
    } else {
      if (grouped.humans.length) {
        body.appendChild(h('div', { class: 'ppl-group' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_people')} · ${grouped.humans.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.humans.map((p) => pplChip(p, codes, actionsOf(p), true, isMyLine(t, p, meUser), cachedOwners)))));
      }
      if (grouped.agents.length) {
        body.appendChild(h('div', { class: 'ppl-group' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_lent_agents')} · ${grouped.agents.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.agents.map((p) => pplChip(p, codes, actionsOf(p), true, false, cachedOwners)))));
      }
      if (grouped.pending.length) {
        body.appendChild(h('div', { class: 'ppl-group ppl-group-pending' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_pending')} · ${grouped.pending.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.pending.map((inv) => h('div', { class: 'ppl ppl-pending', dataset: { invId: String(inv.id) } },
              h('div', { class: 'ppl-l1' },
                h('span', { class: 'ppl-pending-av', 'aria-hidden': 'true',
                  text: inv.agentName.slice(0, 1).toUpperCase() }),
                h('span', { class: 'ppl-name', text: inv.agentName })),
              h('div', { class: 'ppl-l2 ppl-pending-meta', text: inv.subtitle }),
              inv.canDecide
                ? h('div', { class: 'ppl-pending-act' },
                  h('a', { class: 'link ppl-pending-decide', href: '/for-you',
                    text: tp('ppl.pending_decide_link') }))
                : null)))));
      }
    }
    if (teamId) {
      readTeamAgentsOwners(teamId).then((owners) => { if (owners) applyTeamOwnersToDom(owners); });
    }
  } else {
    const visible = all.filter((p) => !isMyLine(t, p));
    const chips = visible.map((p) => pplChip(p, codes, actionsOf(p), false, false, null));
    if (!chips.length) {
      body.appendChild(h('p', { class: 'faint ppl-empty',
        text: maLine ? tp('ppl.no_agent_yet') : tp('ppl.no_participant') }));
    } else if (chips.length > FOLD_PEOPLE) {
      const more = h('button', { class: 'ppl plus', type: 'button' });
      const putDown = (expanded) => {
        chips.forEach((c, i) => c.classList.toggle('replie', !expanded && i >= FOLD_PEOPLE));
        more.textContent = expanded ? tp('ppl.collapse') : `+${chips.length - FOLD_PEOPLE}`;
      };
      more.addEventListener('click', () => putDown(body.classList.toggle('deplies')));
      putDown(false);
      body.append(...chips, more);
    } else body.append(...chips);
  }
  const underAccount = all.length ? `· ${all.length}` : '';
  const card = h('div', { class: 'card thread-people' },
    h('div', { class: 'section-title' },
      h('span', { text: `Participants${underAccount ? ' ' + underAccount : ''}` }),
      maPill,
      h('span', { class: 'pt-fill' }),
      h('span', { class: 'ppl-actions' }, addition)),
    body, threadGuests(t), zone);
  if (addition) card.majLancement = () => {
    readLaunch(t.id).then((data) => { if (data) updateOffersOpen(data); });
  };
  return card;
}

/**
 * The guests by code of the thread, under the participants, in place of a session's details.
 */
function threadGuests(t) {
  const l = (t.guests || []);
  if (!l.length) return null;
  const el = h('div', { class: 'ppl-guests' },
    ...l.map((i) => {
      const p = presenceLine(i);
      return h('div', { class: 'ppl-guest', title: tp('ppl.guest_by_code', { nom: i.name }) },
        h('span', { class: `lm-inv ${p.etat}`, 'aria-hidden': 'true' }),
        h('strong', { text: i.name }), h('span', { class: 'pass-tag', text: tp('msg.guest') }),
        h('span', { class: 'ppl-guest-p', text: p.texte }));
    }));
  el.dataset.sig = guestsSig(l);
  return el;
}

/**
 * Refreshes in place the `.ppl-guests` section in `.thread-people` without rebuilding the card.
 */
export function updateGuestsOfThread(card, t) {
  if (!card || !t) return;
  const sig = guestsSig(t.guests);
  const current = $('.ppl-guests', card);
  if (!sig) {
    if (current) current.remove();
    return;
  }
  if (current && current.dataset.sig === sig) return;
  const neu = threadGuests(t);
  if (!neu) return;
  if (current) current.replaceWith(neu);
  else {
    const anchor = $('.people', card);
    if (anchor) anchor.after(neu);
    else card.appendChild(neu);
  }
}
