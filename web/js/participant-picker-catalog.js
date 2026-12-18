/*
 * Odea v2 — participant-picker-catalog.js: the candidate cards, the
 * "Selected" chips and the picker footer (see participant-picker.js).
 *
 * Owns the "Open sessions" and "People" catalogues (raw cards, avatars,
 * groups), the selection chips with their detailed lines and 409 approval
 * request, the three door summaries, and the sentence/footer painting.
 *
 * Native ES module, no build tool; wired by participant-picker.js through a
 * shared context object.
 */

import { localizeServerText, tp } from './i18n-pure.js';
import { api, clear, h, hasRepo, HUMAN_TYPE, doSessionName, toolName } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { working } from './activity.js';
import {
  agentName, approvalBody, approvalRequested, connectedMachineBlockerLine, filterCards, footerText,
  inviteCards as cardsGuest, launchSentence, missingRefusal, noSessionFold,
  sessionInitials, splitSessionsByRepo,
} from './machines-pure.js';
import { exhaustedRefusal } from './participant-picker-models.js';
import { launchRefusalText } from './spawn-refusal-pure.js';

// The candidates name a human `human`; the routes not moved yet, `humain`.
const isHumanType = (t) => t === 'human' || t === HUMAN_TYPE;

export function createCatalog(ctx) {
  const {
    lines, created, inTeam, inThread, opts, chips, detailed, inside,
    doorL, doorS, doorP, partsHead, parts, initialMsgBlock,
    teamVisibilityBadge, teamNames, scope, summary, go,
  } = ctx;

  // -- "Open sessions" and "People" tabs
  // -----------------------------------------------------

  const cardsQ = h('input', {
    type: 'search', class: 'ppl-add-sel fp-filter',
    placeholder: tp('cp.filter_sessions_ph'),
    'aria-label': tp('cp.filter_sessions'),
  });
  const zoneSessions = h('div', { class: 'fp-zone' });
  const peopleZone = h('div', { class: 'fp-zone' });
  cardsQ.addEventListener('input', () => { ctx.filter = cardsQ.value; updateCards(); });
  ctx.cardsQ = cardsQ;
  ctx.zoneSessions = zoneSessions;
  ctx.peopleZone = peopleZone;

  const underOf = (c) => {
    if (isHumanType(c.agent_type)) return [hasRepo(c.repo) ? c.repo : null, tp('cp.human')].filter(Boolean).join(' · ');
    const addr = formatAgentAddress(c, { includeId: false });
    return [hasRepo(c.repo) ? c.repo : null, addr || toolName(c.agent_type)].filter(Boolean).join(' · ') || c.machine;
  };

  function rawCards() {
    const scoped = ctx.latest;
    const out = [];
    for (const c of (scoped && scoped.sessions) || []) {
      out.push({
        c, ref: c.ref, titre: doSessionName(c), sous: underOf(c),
        depot: hasRepo(c.repo) ? c.repo : null, outil: toolName(c.agent_type),
        machine: c.machine, humain: false, session_id: c.session_id,
        indisponible: null, avertissement: localizeServerText(c.warning),
      });
    }
    for (const c of (scoped && scoped.agents) || []) {
      out.push({
        c, ref: c.ref, titre: isHumanType(c.agent_type) ? doSessionName(c) : agentName(c),
        sous: underOf(c), depot: hasRepo(c.repo) ? c.repo : null,
        outil: isHumanType(c.agent_type) ? null : toolName(c.agent_type),
        machine: c.machine, humain: isHumanType(c.agent_type), session_id: null,
        indisponible: localizeServerText(c.unavailable) || null, avertissement: localizeServerText(c.warning),
      });
    }
    for (const o of (scoped && scoped.equipe) || []) {
      out.push({
        c: { agent_type: o.humain ? 'human' : null }, ref: o.ref, titre: o.libelle,
        sous: o.humain ? tp('cp.human') : tp('cp.lent_agent'),
        machine: '', humain: !!o.humain, prete: !o.humain, session_id: null,
        indisponible: o.actif ? null : tp('cp.lent_silent'), avertissement: null,
      });
    }
    return out;
  }

  function avatar(x, lg) {
    return h('span', {
      class: 'fp-av' + (lg ? ' lg' : '') + (x.init === undefined && x.session_id != null && working(x.session_id) ? ' on' : ''),
      'aria-hidden': 'true',
      text: x.init !== undefined ? x.init : x.humain ? '⊙' : sessionInitials(x.titre),
    });
  }

  function card(x) {
    const taken = lines.some((l) => l.ref === x.ref);
    const off = !!x.indisponible;
    return h('button', {
      type: 'button', class: 'fp-card' + (taken ? ' taken' : '') + (off ? ' off' : ''),
      'aria-pressed': taken ? 'true' : 'false', disabled: off,
      title: off ? x.prete ? x.indisponible : `${x.ref} — ${x.indisponible}` : [x.ref, x.avertissement].filter(Boolean).join('\n'),
      onclick: () => toggleCard(x),
    },
    avatar(x, true),
    h('span', { class: 'fp-card-t' },
      h('span', { class: 'fp-card-r', text: (x.avertissement ? '⚠ ' : '') + x.titre }),
      h('span', { class: 'fp-card-s', text: x.sous })),
    h('span', { class: 'fp-ck', 'aria-hidden': 'true', text: taken ? '✓' : '' }));
  }

  function cardsGroup(label, note, xs, cls = '') {
    if (!xs.length) return null;
    return h('div', { class: 'fp-grp' + (cls ? ` ${cls}` : '') },
      h('div', { class: 'fp-grp-t' },
        h('span', { class: 'fp-grp-n', text: label }),
        h('span', { class: 'fp-grp-m', text: String(xs.length) })),
      note ? h('div', { class: 'fp-caption', text: note }) : null,
      h('div', { class: 'fp-cards' }, xs.map(card)));
  }

  function groupWithoutSession(xs) {
    if (!xs.length) return null;
    const folded = noSessionFold(ctx.withoutOpen, ctx.filter);
    const head = h('button', {
      type: 'button', class: 'fp-grp-t fp-grp-toggle',
      'aria-expanded': folded ? 'false' : 'true',
      onclick: () => { ctx.withoutOpen = !ctx.withoutOpen; updateCards(); },
    },
    h('span', { class: 'fp-grp-n', text: tp('cp.idle_agents') }),
    h('span', { class: 'fp-grp-m', text: String(xs.length) }),
    h('span', { class: 'fp-grp-chevron', 'aria-hidden': 'true', text: folded ? '▸' : '▾' }));
    if (folded) return h('div', { class: 'fp-grp sans' }, head);
    return h('div', { class: 'fp-grp sans' }, head,
      h('div', { class: 'fp-caption', text: tp('cp.idle_agents_hint') }),
      h('div', { class: 'fp-cards' }, xs.map(card)));
  }

  function toggleCard(x) {
    const i = lines.findIndex((l) => l.ref === x.ref);
    if (i >= 0) { lines.splice(i, 1); ctx.paintAll(); return; }
    ctx.setLine({
      etat: x.session_id == null && !x.humain && !x.prete ? 'poste' : 'existante',
      titre: x.prete || (inTeam && x.humain) ? x.titre : '',
      ref: x.ref, c: x.c, machine: x.machine,
      outil: x.c ? x.c.agent_type : '', role: '',
    });
    ctx.paintAll();
  }

  function updateCards() {
    clear(zoneSessions);
    clear(peopleZone);
    if (ctx.pendingWait) {
      zoneSessions.appendChild(h('div', { class: 'fp-empty', text: ctx.pendingWait }));
      peopleZone.appendChild(h('div', { class: 'fp-empty', text: ctx.pendingWait }));
      return;
    }
    const allOnes = cardsGuest(rawCards());
    const g = filterCards(allOnes, ctx.filter);
    const refStart = ctx.referenceRepo();
    const { duDepot: ofRepo, autres: others } = splitSessionsByRepo(g.vivantes, refStart);
    if (!g.vivantes.length && !g.sans.length) {
      zoneSessions.appendChild(h('div', {
        class: 'fp-empty',
        text: ctx.filter ? tp('cp.no_match') : tp('cp.no_other'),
      }));
    } else {
      zoneSessions.append(...[
        ofRepo.length ? cardsGroup(tp('cp.sessions_on', { depot: refStart }), tp('cp.same_project'), ofRepo, 'contexte') : null,
        cardsGroup(ofRepo.length ? tp('cp.other_open_sessions') : tp('cp.open_sessions'), tp('cp.green_ring'), others),
        groupWithoutSession(g.sans),
      ].filter(Boolean));
    }

    if (!allOnes.humains.length && !allOnes.pretes.length) {
      peopleZone.appendChild(h('div', {
        class: 'fp-empty',
        text: created
          ? tp('cp.no_human')
          : inTeam ? tp('cp.all_team') : tp('cp.all_humans'),
      }));
    } else {
      peopleZone.append(...[
        cardsGroup(inTeam ? tp('ppl.team_people') : tp('cp.people'), tp('cp.humans_hint'), allOnes.humains),
        cardsGroup(tp('ppl.agents_available'), null, allOnes.pretes),
      ].filter(Boolean));
    }
  }

  // -- chips ("Selected") and 409 approval
  // ---------------------------------------------------

  function chip(l) {
    const c = l.c || {};
    const name = l.titre ? l.titre : l.etat === 'existante' ? (doSessionName(c) || l.ref)
      : l.etat === 'poste' ? (agentName(c) || l.ref) : (l.role.trim() || ctx.draftAutoRole(l));
    const chipTitle = {
      existante: tp('cp.chip_in'),
      poste: tp('cp.chip_idle'),
      nouvelle: tp('cp.chip_new'),
    }[l.etat];
    const attrs = { class: 'fp-chip-b', title: [l.ref, chipTitle, l.erreur].filter(Boolean).join('\n') };
    if (l.etat !== 'existante') {
      attrs.type = 'button';
      attrs.onclick = () => { l.ouvert = !l.ouvert; ctx.paintAll(); };
    }
    return h('span', { class: 'fp-chip' + (l.etat === 'existante' ? '' : ' neuf') },
      h(l.etat === 'existante' ? 'span' : 'button', attrs,
        avatar(l.etat === 'nouvelle' ? { init: '+' }
          : { titre: name, humain: isHumanType(c.agent_type), session_id: null }, false),
        h('span', { class: 'fp-chip-n', text: name }),
        l.etat === 'existante' ? null : h('span', { class: 'fp-chip-m', text: tp('cp.to_launch') })),
      h('button', {
        class: 'ppl-x fp-x', type: 'button', text: '×',
        title: tp('cp.remove'), 'aria-label': tp('cp.remove_name', { nom: name }), onclick: () => ctx.withdraw(l.id),
      }));
  }

  function approvalRequest(l) {
    const filePath = h('div', { class: 'mono cp-dem-path' });
    const yes = h('button', { class: 'btn primary small', type: 'button', text: tp('cp.trust_launch') });
    const no = h('button', { class: 'btn small', type: 'button', text: tp('cp.cancel') });
    const state = h('span', { class: 'ppl-err', role: 'status' });
    const who = h('div', { class: 'faint cp-dem-help' });
    const el = h('div', { class: 'cp-request', role: 'group', 'aria-label': tp('cp.trust_ask') },
      h('div', { class: 'cp-dem-q', text: tp('cp.trust_ask') }), filePath, who,
      h('div', { class: 'ppl-add-act' }, no, yes), state);
    const update = () => {
      const a = l.approbation;
      el.hidden = !a;
      if (!a) return;
      filePath.textContent = a.path;
      who.textContent = tp('cp.not_approved', { machine: a.machine, outil: toolName(a.tool || l.outil) });
      yes.disabled = no.disabled = false;
      yes.hidden = !opts.lancer;
      state.textContent = '';
    };
    no.addEventListener('click', () => {
      l.approbation = null;
      l.erreur = tp('cp.cancelled_untrusted');
      ctx.paintAll();
    });
    yes.addEventListener('click', async () => {
      const a = l.approbation;
      if (!a || !opts.lancer) return;
      yes.disabled = no.disabled = true;
      state.textContent = tp('cp.approving');
      try {
        await api('POST', '/api/v3/ui/machines/choices', approvalBody(a));
      } catch (e) {
        if (e.status === 401) return;
        yes.disabled = no.disabled = false;
        state.textContent = (e.body && e.body.why) || tp('cp.approval_refused');
        return;
      }
      state.textContent = tp('cp.launching');
      const reqBody = ctx.launchBody(l);
      try {
        await opts.lancer(reqBody);
      } catch (e) {
        if (e.status === 401) return;
        const ex = exhaustedRefusal(e);
        if (ex) { ctx.markExhausted(l.id, ex.why); return; }
        l.approbation = approvalRequested(e);
        l.erreur = missingRefusal(e, reqBody) || launchRefusalText(e, reqBody) || (e.body && e.body.why) || tp('cp.launch_refused');
        ctx.paintAll();
        return;
      }
      ctx.withdraw(l.id);
      if (opts.surLance) opts.surLance();
      if (!lines.length) ctx.close();
    });
    update();
    return el;
  }

  // A launch refused with 409 account_exhausted: the server's `why`, and a
  // "Launch anyway" button that resends the same body with confirm_exhausted.
  function exhaustedRequest(l) {
    const yes = h('button', { class: 'btn primary small', type: 'button', text: tp('cp.exhausted_launch') });
    const no = h('button', { class: 'btn small', type: 'button', text: tp('cp.cancel') });
    const state = h('span', { class: 'ppl-err', role: 'status' });
    const el = h('div', { class: 'cp-request', role: 'group', 'aria-label': tp('cp.exhausted_ask') },
      h('div', { class: 'cp-dem-q', text: tp('cp.exhausted_ask') }),
      h('div', { class: 'faint cp-dem-help', text: l.epuise || '' }),
      h('div', { class: 'ppl-add-act' }, no, yes), state);
    const update = () => {
      el.hidden = !l.epuise;
      yes.hidden = !opts.lancer;
      yes.disabled = no.disabled = false;
      state.textContent = '';
    };
    no.addEventListener('click', () => {
      l.epuise = null;
      l.erreur = tp('cp.cancelled_exhausted');
      ctx.paintAll();
    });
    yes.addEventListener('click', async () => {
      if (!l.epuise || !opts.lancer) return;
      yes.disabled = no.disabled = true;
      state.textContent = tp('cp.launching');
      const reqBody = { ...ctx.launchBody(l), confirm_exhausted: true };
      try {
        await opts.lancer(reqBody);
      } catch (e) {
        if (e.status === 401) return;
        const ex = exhaustedRefusal(e);
        if (ex) ctx.markExhausted(l.id, ex.why);
        else {
          l.epuise = null;
          l.erreur = missingRefusal(e, reqBody) || launchRefusalText(e, reqBody) || (e.body && e.body.why) || tp('cp.launch_refused');
          ctx.paintAll();
        }
        return;
      }
      ctx.withdraw(l.id);
      if (opts.surLance) opts.surLance();
      if (!lines.length) ctx.close();
    });
    update();
    return el;
  }

  function paintChipsAndDetailed() {
    inside.hidden = !lines.length;
    clear(chips);
    lines.forEach((l) => chips.appendChild(chip(l)));
    clear(detailed);
    for (const l of lines) {
      if (l.etat === 'poste') {
        const roleName = h('input', {
          type: 'text', class: 'ppl-add-sel cp-role', maxlength: 60,
          value: l.role || '', placeholder: tp('cp.launched_role_ph'),
          'aria-label': tp('cp.launched_role_aria', { ref: l.ref || '' }),
        });
        roleName.addEventListener('input', () => { l.role = roleName.value; updateSentenceAndFooter(); });
        const box = h('div', { class: 'fp-line poste' },
          h('div', { class: 'fp-line-t', text: agentName(l.c || {}) || l.ref }), roleName);
        if (opts.modelesPostes) {
          const selM = ctx.modelPicker(l, tp('cp.launched_model_aria', { ref: l.ref || '' }));
          l.majOffre = () => { selM.maj(); };
          box.appendChild(selM.el);
          selM.maj();
        }
        if (l.erreur) box.appendChild(h('div', { class: 'ppl-err cp-error', role: 'alert', text: l.erreur }));
        detailed.appendChild(box);
        continue;
      }
      if (l.etat !== 'nouvelle' || !l.ouvert) continue;
      const error = h('div', { class: 'ppl-err cp-error', role: 'alert', hidden: !l.erreur, text: l.erreur || '' });
      detailed.appendChild(h('div', { class: 'fp-line nouvelle' },
        h('div', { class: 'fp-sentence' },
          h('span', {
            text: launchSentence({
              outil: ctx.toolLib(l.outil), machine: l.machine,
              depot: l.depot, dossier: l.dossier && l.dossier.chemin, role: l.role, dansFil: inThread,
            }) || '',
          })),
        error,
        approvalRequest(l),
        exhaustedRequest(l)));
    }
  }

  // -- tabs, footer and overall painting
  // -----------------------------------------------------

  function updateCarries() {
    const g = cardsGuest(rawCards());
    const inLoading = !!ctx.pendingWait && !ctx.offers.length;
    const launched = ctx.offers.length > 0;
    const refStart = ctx.referenceRepo();
    const { duDepot: ofRepo } = splitSessionsByRepo(g.vivantes, refStart);

    clear(doorL).append(
      h('span', { class: 'fp-door-t' }, h('span', { text: tp('cp.launch_agent') })),
      h('span', {
        class: 'fp-door-d',
        text: inLoading ? tp('cp.reading_machines')
          : !launched ? (connectedMachineBlockerLine(ctx.machinesWithoutOffer) || tp('cp.no_machine'))
            : ctx.draft.depot ? tp('cp.ready_on', { depot: ctx.draft.depot }) : tp('cp.pick_project_model'),
      }),
    );
    clear(doorS).append(
      h('span', { class: 'fp-door-t' },
        h('span', { text: tp('cp.open_sessions') }),
        h('span', { class: 'fp-door-n', text: String(g.vivantes.length) })),
      h('span', {
        class: 'fp-door-d',
        text: ofRepo.length ? tp('cp.count_on', { n: ofRepo.length, depot: refStart, total: g.vivantes.length })
          : g.vivantes.length ? tp('cp.listening', { n: g.vivantes.length }) : tp('cp.none_open'),
      }),
    );
    clear(doorP).append(
      h('span', { class: 'fp-door-t' },
        h('span', { text: tp('cp.people') }),
        h('span', { class: 'fp-door-n', text: String(g.humains.length + g.pretes.length) })),
      h('span', { class: 'fp-door-d', text: inTeam ? tp('cp.team_and_lent') : g.humains.length ? tp('cp.human_accounts') : tp('cp.team_guest') }),
    );

    doorL.disabled = !inLoading && !launched;
    doorL.title = (inLoading || launched) ? '' : (ctx.unavailableOnes[0] && ctx.unavailableOnes[0].reason)
      || tp('cp.launch_off');
    if (ctx.door === 'lancer' && !inLoading && !launched) ctx.door = 'sessions';

    for (const [el, name] of [[doorL, 'lancer'], [doorS, 'sessions'], [doorP, 'personnes']]) {
      const on = ctx.door === name;
      el.classList.toggle('on', on);
      el.setAttribute('aria-pressed', on ? 'true' : 'false');
    }
  }

  function updateSentenceAndFooter() {
    const team = ctx.teamZone();
    partsHead.hidden = team;
    parts.hidden = team;
    if (team) inside.hidden = true;

    const effective = team ? [] : ctx.linesAll();
    const nbLaunch = effective.filter((l) => l.etat !== 'existante').length;
    const nbInv = effective.length - nbLaunch;

    if (initialMsgBlock) {
      // Shown when creating a thread with invitees without a spawn (for spawns, the "First
      // instructions" field already serves as the 1st message).
      initialMsgBlock.hidden = team || !(nbInv > 0 && nbLaunch === 0);
    }

    if (team) {
      const selectedTeamName = teamNames.get(scope.value)
        || (scope.selectedOptions && scope.selectedOptions[0] && scope.selectedOptions[0].textContent) || '';
      const visibleText = selectedTeamName ? tp('cp.team_visible_to', { team: selectedTeamName }) : tp('cp.team_note');
      if (teamVisibilityBadge) {
        teamVisibilityBadge.textContent = visibleText;
        teamVisibilityBadge.hidden = false;
      }
      summary.textContent = visibleText;
      go.textContent = tp('cp.create_team');
      go.disabled = false;
      return;
    }
    if (teamVisibilityBadge) teamVisibilityBadge.hidden = true;

    summary.textContent = effective.length
      ? footerText({ participants: effective.length, lancees: nbLaunch, creation: created })
      : created ? tp('cp.nothing_selected') : tp('cp.pick_or_add');

    if (created) {
      go.textContent = nbLaunch > 0 ? (effective.length > 1 ? tp('cp.create_launch_n', { n: effective.length }) : tp('cp.create_launch'))
        : nbInv > 0 ? tp('cp.create_n', { n: nbInv }) : tp('cp.create');
      go.disabled = !!ctx.why(effective);
    } else {
      go.textContent = nbLaunch > 0 && nbInv === 0
        ? (nbLaunch > 1 ? tp('cp.launch_n', { n: nbLaunch }) : tp('cp.launch_here'))
        : effective.length > 1 ? tp('cp.add_n_arrow', { n: effective.length }) : tp('cp.add_to_thread');
      go.disabled = effective.length === 0 || !!ctx.why(effective);
    }
  }

  function updateFooter() { updateSentenceAndFooter(); }

  return {
    rawCards, avatar, updateCards, updateCarries, updateSentenceAndFooter, updateFooter,
    paintChipsAndDetailed,
  };
}
