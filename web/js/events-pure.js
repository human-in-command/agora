/*
 * Agora v2 — the user's interface, events-pure.js: what the event lines of a thread say.
 * Each event carries its data (`event`, `event_data`): the readable sentence is built here,
 * on the interface side, from each one's display name, never again from the technical
 * address or the action number, which remain in the server's text (the unfoldable "detail").
 *
 * - `readableName`: an address ("ops-control-claude@workstation « Expert UX »", "…#Parti
 *   socialiste", "clara@agora") becomes a display name: the session's role, else the code
 *   after #, else the local part of the handle; a handle without a hyphen is a human's
 *   ("clara" -> "Clara"), agents always carry repository-tool (with hyphens).
 * - `eventRendering`: the line of a kind (`{famille, ton, texte, qui}`), the 22 kinds of the
 *   database, an unknown kind or an older line (without `event`) keeping the server's text
 *   (family `neutre`). `qui` is the name that opens the sentence (the pill puts it in bold);
 *   null when the sentence opens with none ("Une session a été lancée").
 * - `renduBloc` and the kinds `bloc_statut` / `bloc_remarque`: the discreet line of the
 *   human's feedback on a block of a review deck: who, which block (its excerpt), which
 *   decision (the label of the choice, as a tag) or "remarque"; `isBlockLine` recognizes
 *   the line, which the "voir" link opens at the deck. The kind `document_remarque` tells
 *   its remark on a whole document; `isDocumentRemarkLine` recognizes it, "voir" opens
 *   the document.
 * - `mergeEvents`: sequences that make a single thing make a single pill: the
 *   arrival of a spawned session (`lancement` + `lancement_fait` + `invitation`), the end of
 *   a session (`fin_demandee` + `fin_faite` + `retrait` by the system), the opening of the
 *   thread with its goal, the withdrawn question (the card of the request keeps its place,
 *   reduced; the group card + its `request_withdrawn` line carries the card in `demande`, the
 *   values of the withdrawal in `qui` and `raison`; the separate pill no longer exists when
 *   the card is there). A failure (`lancement_echec`, `fin_echec`) stays a line of its own.
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` and `tn` of
 * i18n-pure.js):
 * unit tests in tests/front/evenements-645.test.mjs.
 */

import { localizedPublicName } from './agent-name-pure.js';
import { mentionText as autoHandoffMention } from './auto-handoff-pure.js';
import { currentAppLanguage, tn, tp } from './i18n-pure.js';
import { dateTime } from './wakeups-display-pure.js';

// The parts of a "credit exhausted" line: the subscription, the window and when it resets.
const PROVIDER_NAMES = { anthropic: 'Claude', google: 'Gemini', zai: 'GLM', openai: 'ChatGPT' };

function creditProvider(d) {
  return d.provider_libelle || PROVIDER_NAMES[d.provider] || d.provider;
}

function creditWindow(d) {
  if (d.fenetre === 'week' || d.fenetre === 'semaine') return tp('machines.week');
  return d.fenetre || tp('ev.quota');
}

/** What a session out of credit waits for: on a client project, no other subscription. */
function creditWait(d) {
  return tp(d.client_zdr ? 'ev.client_zdr_waits' : 'ev.waiting_resume');
}

/** The subscription of a "not ZDR" line, and the sessions of the client's project on it. */
const zdrSubscription = (d) => PROVIDER_NAMES[d.subscription] || d.label;
const zdrSessions = (d) => (d.sessions || []).join(', ') || tp('ev.a_session');

function creditResumption(d) {
  const when = d.remise_paris || (d.resets_at ? dateTime(d.resets_at) : '');
  return when ? tp('ev.resumes', { quand: when }) : '';
}

/**
 * The display name of an `event_data` value, which until then carried technical addresses.
 * See the module header.
 */
export function readableName(s) {
  if (s == null) return tp('ev.a_session');
  const raw = String(s).trim();
  if (!raw) return tp('ev.a_session');
  // The session code after # ("…@nomade#Parti socialiste"), before anything: a role can
  // itself carry quotation marks ("Conducteur du cycle « … »").
  const hash = raw.indexOf('#');
  if (hash !== -1 && !raw.slice(hash + 1).includes('@')) {
    const code = raw.slice(hash + 1).trim();
    if (code) return code;
  }
  // The quoted role at the end of the address ("…@workstation « Expert UX »").
  const roleName = raw.match(/«\s*([^»]+)»\s*$/);
  if (roleName) return roleName[1].trim();
  const atSign = raw.indexOf('@');
  if (atSign === -1) return localizedPublicName(raw);
  const local = raw.slice(0, atSign).trim();
  if (!local) return raw;
  // A handle without a hyphen is a human's: their name, capitalized.
  if (!local.includes('-')) return local.charAt(0).toUpperCase() + local.slice(1);
  return local; // an agent: repository-tool, without the machine
}

/**
 * The session a value names: the readable name of an address that may carry the role
 * ("…@workstation « Expert UX »") or the code ("…#Lot 638").
 */
const sessionName = (s) => readableName(s);

/**
 * `event_data` of a message, always an object (the database carries JSON; an older line,
 * nothing).
 */
const payload = (m) => (m && typeof m.event_data === 'object' && m.event_data) || {};

/**
 * What an agent said when it imposed the tool, model or effort of a session it launched
 * (`because`, written by the server on the arrival line): ` : « … »`, or nothing. The text is
 * the agent's own, never verified: it goes through `textContent` like the rest of the line.
 */
function becauseNote(d) {
  const reason = d && typeof d.because === 'string' ? d.because.replace(/\s+/g, ' ').trim() : '';
  return reason ? tp('ev.because_note', { raison: reason }) : '';
}

const invitationByLaunch = (m) =>
  m && m.event === 'invited' && payload(m).par === 'lancement';
const withdrawalBySystem = (m) =>
  m && m.event === 'removed' && payload(m).par === 'systeme';
const isDeckFileAddition = (m) => {
  if (!m || m.kind !== 'system' || m.event !== 'document') return false;
  const d = payload(m);
  return Number(d.fichiers) > 0 && d.document != null;
};

/** The label of a ⏳ line whose messages are delivered. */
export const DELIVERED_LABEL = 'remis ✅';

/**
 * Does the ⏳ line carry the session's ✅ (`reactions`: the pills of the message, `{emoji,
 * …}`)?
 */
export function awaitingDelivery(m) {
  return !!(m && m.event === 'waiting_turn'
    && (m.reactions || []).some((p) => p && p.emoji === '✅'));
}

/**
 * The withdrawal line of a question, WITHOUT its card (the card is outside the pages read):
 * the pill "Question retirée par X — raison" stays. Without the title: it lives on the card,
 * absent from the pages read. `retiree` is the line.
 */
function loneWithdrawnQuestionRendering(withdrawn) {
  const d = payload(withdrawn);
  const who = readableName(d.qui);
  return {
    famille: 'question', ton: null, qui: null,
    texte: tp('ev.question_withdrawn_by', { qui: who }) + (d.raison ? ` — ${d.raison}` : ''),
    demande: null, titre: null,
  };
}

/**
 * The life of a guest by code (`par == 'passerelle'`, `domain/events.py::_passerelle`):
 * `qui` there is the GUEST, `par_qui` the person acting, not the fields of a session
 * invitation.
 */
function gatewayRendering(event, d) {
  const guest = String(d.qui || '');
  const par = d.par_qui ? readableName(d.par_qui) : '';
  const step = d.etape || (event === 'joined' ? 'entree' : null);
  const line = (family, tone, who, key) => ({ famille: family, ton: tone, qui: who,
    texte: tp(`ev.guest_${key}`, { qui: guest, par, dans: d.dans || '' }) });
  if (step === 'code') return line('arrivee', null, par, 'code');
  if (step === 'entree') return line('arrivee', 'live', guest, 'entree');
  if (step === 'revoque') return line('sortie', null, par, 'revoque');
  if (step === 'prolonge') return line('arrivee', null, par, 'prolonge');
  if (step === 'bientot') return line('echec', 'warn', null, 'bientot');
  if (step === 'expiree') return line('sortie', null, null, d.jamais_entre ? 'jamais' : 'expiree');
  return null;
}

function formatSpawnRefusalHeadline(d) {
  const isEn = currentAppLanguage() === 'en';
  const failed = d.state === 'failed';
  const role = String(d.role || '').trim();
  const machine = String(d.machine || '').trim();
  const tool = String(d.tool || '').trim();
  const model = String(d.model || '').trim();
  const toolModel = tool && model ? `${tool}/${model}` : (tool || model);
  let headline = isEn
    ? (role ? `Spawn ${failed ? 'failed' : 'refused'} for "${role}"` : `Spawn ${failed ? 'failed' : 'refused'}`)
    : `Lancement ${failed ? 'échoué' : 'refusé'}${role ? ` pour « ${role} »` : ''}`;
  if (machine) headline += isEn ? ` on ${machine}` : ` sur ${machine}`;
  if (toolModel) headline += ` (${toolModel})`;
  return headline;
}

/** The cause of a failure, then what to do when Agora knows it. */
function failureReason(d) {
  const reason = String(d.reason || d.raison || '').trim();
  if (!d.sign_in) return reason;
  const what = tp('ev.sign_in_again', { outil: d.tool || '', suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '' });
  return reason ? `${reason}. ${what}` : what;
}

function renderSpawnRefusal(d) {
  const isEn = currentAppLanguage() === 'en';
  const headline = formatSpawnRefusalHeadline(d);
  const reason = failureReason(d);
  const texte = reason ? (isEn ? `${headline}: ${reason}` : `${headline} : ${reason}`) : headline;
  return { famille: 'echec', ton: 'warn', qui: null, texte };
}

function isStructuredSpawnRefusal(event, d) {
  if (event === 'spawn_refused') return true;
  return event === 'launch_failed' && (d.kind === 'spawn_refused' || !!(d.role || d.tool || d.model));
}

/**
 * The line of an event (or of an already merged group). Returns `{famille, ton, texte, qui,
 * ...}`: `qui` the bold name of the pill; `demande` the card of a withdrawn question of the
 * group; block actions carry `libelle` (the label of the decision), `document` and `bloc`.
 * null if `m` is not an event line (normal rendering applies). An unknown kind keeps the
 * server's text (`neutre`).
 */
export function eventRendering(m) {
  if (!m || m.kind !== 'system') return null;
  return groupRendering([m]);
}

/**
 * The scheduling line of a wake-up, from its server sentence ("Wakeup #41 scheduled for
 * 2026-12-08T08:28:04Z."), as a short local line ("Réveil 41 programmé pour le 08/12
 * 09:28", Paris time); null for any other content.
 */
function scheduledWakeupRendering(m) {
  const sm = /^Wakeup #(\d+) scheduled for (\S+?)\.?$/.exec((m && m.content) || '');
  const quand = sm ? dateTime(sm[2]) : '';
  return quand ? { famille: 'reveil', ton: null, qui: null,
    texte: tp('ev.wakeup_scheduled', { n: sm[1], quand }) } : null;
}

/**
 * The line of an event group: the sentence of the sequence, or that of the kind alone. Pure.
 */
function groupRendering(members) {
  const first = members[0];
  const d = payload(first);
  if (d.par === 'passerelle' && ['invited', 'joined', 'removed'].includes(first.event)) {
    const rendered = gatewayRendering(first.event, d);
    if (rendered) return rendered;
  }

  // -- merged sequences
  // -------------------------------------------------------------------------
  // The arrival of a spawned session: "X a rejoint le fil — lancée par Y".
  const invitationData = members.find(invitationByLaunch);
  if (invitationData) {
    const launch = members.find((m) => m.event === 'launch');
    const launchedBy = launch ? tp('ev.launched_by', { qui: readableName(payload(launch).qui) }) : '';
    const who = sessionName(payload(invitationData).invite);
    return { famille: 'arrivee', ton: 'live', qui: who,
      texte: tp('ev.joined_thread', { qui: who }) + launchedBy + becauseNote(payload(invitationData)) };
  }
  // The end of a session: "X terminée par Y et sortie du fil".
  const endDone = members.find((m) => m.event === 'end_done');
  const endRequested = members.find((m) => m.event === 'end_requested');
  const withdrawal = members.find(withdrawalBySystem);
  if (members.length > 1 && (endDone || endRequested || withdrawal)) {
    const session = sessionName((endDone && payload(endDone).session)
      || (endRequested && payload(endRequested).session) || payload(withdrawal).retire);
    const par = endRequested ? tp('ev.by', { qui: readableName(payload(endRequested).qui) }) : '';
    return { famille: 'sortie', ton: null, qui: session,
      texte: tp('ev.ended', { qui: session }) + par + (withdrawal ? tp('ev.and_left') : '') };
  }
  // The opening of the thread and its goal: "Clara a ouvert le fil — but : « … »".
  const goal = members.find((m) => m.event === 'goal');
  if (goal && first.event === 'opened') {
    const who = readableName(d.qui);
    return { famille: 'fil', ton: null, qui: who,
      texte: tp('ev.opened_thread_goal', { qui: who, but: payload(goal).but }) };
  }
  // The withdrawn question: its line alone (the card is elsewhere), or the group card +
  // line: the card keeps its place, reduced.
  if (first.event === 'request_withdrawn') return loneWithdrawnQuestionRendering(first);
  if (first.kind === 'request' && members.length > 1) {
    const withdrawn = members[1];
    const rd = payload(withdrawn);
    const announcement = first.request && first.request.announcement;
    const title = first.summary
      || String(first.content || '').split('\n')[0].trim();
    const whoWithdraws = readableName(rd.qui);
    return {
      famille: 'question', ton: null, qui: null,
      texte: tp(announcement ? 'ev.announcement_withdrawn_by' : 'ev.question_withdrawn_by', { qui: whoWithdraws })
        + (rd.raison ? ` — ${rd.raison}` : ''),
      demande: first, annonce: !!announcement,
      quiRetire: whoWithdraws, raison: rd.raison || null, titre: title,
    };
  }

  // Consecutive file-addition pills for the same deck and author collapse into a single
  // grouped pill summing their file counts.
  if (members.length > 1 && isDeckFileAddition(first)) {
    const totalFiles = members.reduce((sum, x) => sum + (Number(payload(x).fichiers) || 0), 0);
    const lastPayload = payload(members[members.length - 1]);
    const mergedData = { ...d, ...lastPayload, fichiers: totalFiles };
    const who = readableName(mergedData.qui);
    return { famille: 'document', ton: 'accent', qui: who, texte: documentText(mergedData), mergedData };
  }

  // The scheduling line of a wake-up carries no payload, and the API then leaves out its
  // `event` too: recognized by its server sentence.
  if (!first.event) {
    const scheduled = scheduledWakeupRendering(first);
    if (scheduled) return scheduled;
  }

  // -- kinds alone
  // ------------------------------------------------------------------------------
  switch (first.event) {
    case 'opened': {
      // "Without me": opened for others, the creator does not enter.
      const link = d.hors ? tp('ev.for') : tp('ev.with');
      const withIt = Array.isArray(d.avec) ? `${link}${d.avec.map(readableName).join(', ')}` : '';
      const forWhom = d.lancement ? tp('ev.to_launch') : withIt;
      const who = readableName(d.qui);
      return { famille: 'fil', ton: null, qui: who, texte: tp('ev.opened_thread', { qui: who }) + forWhom };
    }
    case 'goal': {
      const who = readableName(d.qui);
      if (d.confirmed || d.reconfirme) {
        return { famille: 'fil', ton: null, qui: who,
          texte: tp('ev.goal_confirmed', { qui: who, but: d.but }) };
      }
      return { famille: 'fil', ton: null, qui: who,
        texte: tp(d.ancien ? 'ev.goal_replaced' : 'ev.goal_set', { qui: who, but: d.but }) };
    }
    case 'launch': {
      const roleName = d.role ? ` ${tp('ev.quoted', { texte: d.role })}` : '';
      const who = readableName(d.qui);
      return { famille: 'arrivee', ton: 'live', qui: who,
        texte: tp('ev.requested_session', { qui: who }) + roleName };
    }
    case 'launch_done':
      return { famille: 'arrivee', ton: 'live', qui: null,
        texte: tp('ev.session_launched') + (d.machine ? tp('ev.on_machine', { machine: d.machine }) : '') };
    case 'spawn_refused':
      return renderSpawnRefusal(d);
    case 'launch_failed':
      if (isStructuredSpawnRefusal(first.event, d)) {
        return renderSpawnRefusal(d);
      }
      return { famille: 'echec', ton: 'warn', qui: null,
        texte: tp('ev.launch_failed', { suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '', raison: d.raison }) };
    case 'invited': {
      // Alert in the thread of a session blocked on exhausted credit.
      if (d.par === 'credit_epuise') {
        const who = sessionName(d.session);
        if (d.suspended) {
          return { famille: 'echec', ton: 'warn', qui: who,
            texte: tp('ev.waits_suspended', { qui: who, fournisseur: creditProvider(d) }) };
        }
        const u = Math.round(Number(d.utilisation) || 100);
        const resumption = creditResumption(d);
        const next = d.outil_cible ? tp('ev.auto_switch_to', { outil: d.outil_cible }) : creditWait(d);
        return { famille: 'echec', ton: 'warn', qui: who,
          texte: tp('ev.credit_exhausted', { qui: who, fournisseur: creditProvider(d), fenetre: creditWindow(d), pct: u, reprise: resumption, suite: next }) };
      }
      if (d.par === 'zdr') {
        // A client's project meets a subscription that is not ZDR (domain/thread_zdr.go).
        return d.client
          ? { famille: 'echec', ton: 'warn', qui: null,
            texte: tp('ev.zdr_client', { qui: zdrSessions(d), abonnement: zdrSubscription(d) }) }
          : { famille: 'zdr', ton: 'warn', qui: null,
            texte: tp('ev.zdr_talk', { abonnement: zdrSubscription(d) }) };
      }
      if (d.par === 'wake_failed') {
        return { famille: 'echec', ton: 'warn', qui: sessionName(d.session),
          texte: tp('ev.wake_failed', { qui: sessionName(d.session), raison: failureReason(d) }) };
      }
      if (d.par === 'relais' || d.by === 'handoff') {
        // The session keeps its name across a handoff: it is said once. Without a name, its
        // agent says more than its code (the codes stay in the detail).
        const next = String(d.releve || d.invited || '');
        const prev = String(d.ancienne || d.predecessor || '');
        const same = readableName(next) === readableName(prev);
        const who = same ? readableName(next) : readableName(prev.includes('«') ? prev : next.split('#')[0]);
        // Asked by hand: by whom, and the reason when one was given.
        const asked = d.requested_by === 'agent' && !d.requester ? tp('ev.asked_by_itself')
          : d.requested_by ? tp('ev.asked_by', { qui: readableName(d.requester) }) : '';
        const why = d.reason ? (asked ? tp('ev.colon') : tp('ev.sep')) + d.reason : '';
        const extra = [
          // An automatic handoff says so, with its measure and threshold.
          d.account_switch ? tp('ev.account_switch') : autoHandoffMention(d),
          ...Object.entries(d.changes || {})
            .map(([what, [from, to]]) => tp('ev.changed_' + what, { avant: from, apres: to })),
          // The tool, model and effort chosen at the handoff (older lines).
          'outil' in d && d.outil ? tp('ev.tool_of', { outil: d.outil }) : null,
          'modele' in d ? tp('ev.model_of', { modele: d.modele || tp('ev.tool_default_short') }) : null,
          'raisonnement' in d ? tp('ev.effort_of', { effort: d.raisonnement || tp('ev.tool_default_short') }) : null,
          // Arbitration trace (model chosen, pressure, discarded ones).
          d.arbitrage ? tp('ev.arbitration', { trace: d.arbitrage }) : null,
        ].filter(Boolean).map((x) => tp('ev.sep') + x).join('');
        return { famille: 'arrivee', ton: 'live', qui: who,
          texte: tp('ev.fresh_session', { qui: who }) + asked + why + extra };
      }
      if (d.attente === 'expiree') {
        return { famille: 'arrivee', ton: null, qui: null,
          texte: tp('ev.invitation_expired', { invite: readableName(d.invite), qui: readableName(d.qui) }) };
      }
      if (d.attente === 'acceptee') {
        const who = readableName(d.invite);
        return { famille: 'arrivee', ton: 'live', qui: who,
          texte: tp('ev.joined_thread_invited_by', { qui: who, par: readableName(d.qui) }) };
      }
      const pendingWait = d.attente === 'posee' ? tp('ev.pending_dash') : '';
      const who = readableName(d.invite);
      return { famille: 'arrivee', ton: d.attente === 'posee' ? null : 'live', qui: who,
        texte: tp('ev.invited_by', { qui: who, par: readableName(d.qui) }) + pendingWait };
    }
    case 'joined': {
      const who = readableName(d.qui);
      // A launched session whose launcher imposed a choice: by whom, and why.
      const note = d.by === 'launch' ? becauseNote(d) : '';
      const launcher = note && d.who ? tp('ev.launched_by', { qui: readableName(d.who) }) : '';
      return { famille: 'arrivee', ton: 'live', qui: who,
        texte: tp('ev.joined_thread', { qui: who }) + launcher + note };
    }
    case 'removed': {
      const who = readableName(d.retire);
      return { famille: 'sortie', ton: null, qui: who, texte: withdrawalText(d) };
    }
    case 'left': {
      if (d.auto) break; // automatic departure: the server's text (neutral)
      const who = readableName((d.qui || {}).nom);
      return { famille: 'sortie', ton: null, qui: who,
        texte: tp('ev.left_thread', { qui: who }) + (d.raison ? tp('ev.reason_label', { raison: d.raison }) : '') };
    }
    case 'end_requested':
      return { famille: 'sortie', ton: null, qui: null,
        texte: tp('ev.end_requested', { qui: readableName(d.qui), session: sessionName(d.session) }) };
    case 'end_done': {
      const who = sessionName(d.session);
      return { famille: 'sortie', ton: null, qui: who, texte: tp('ev.ended', { qui: who }) };
    }
    case 'end_failed':
      return { famille: 'echec', ton: 'warn', qui: null,
        texte: tp('ev.end_failed', { session: sessionName(d.session), raison: d.raison }) };
    case 'closed': {
      const who = readableName(d.qui);
      // Conclusion proposed, not required: without it, "Clara a fermé le fil", nothing
      // invented.
      return { famille: 'fermeture', ton: null, qui: who,
        texte: tp('ev.closed_thread', { qui: who }) + (d.conclusion ? tp('ev.conclusion', { texte: d.conclusion }) : '') };
    }
    case 'closed_cold':
      return { famille: 'echec', ton: 'warn', qui: null,
        texte: tp('ev.auto_closed', { jours: d.jours }) };
    case 'reopened': {
      const who = readableName(d.qui);
      return { famille: 'fil', ton: null, qui: who, texte: tp('ev.reopened_thread', { qui: who, motif: d.motif }) };
    }
    case 'renamed': {
      if ('session' in d) {
        const who = sessionName(d.session);
        return { famille: 'fil', ton: null, qui: who,
          texte: tp('ev.session_renamed', { qui: who, role: d.role, par: readableName(d.qui) }) };
      }
      const who = readableName(d.qui);
      return { famille: 'fil', ton: null, qui: who,
        texte: tp('ev.thread_renamed', { qui: who, ancien: d.ancien, nouveau: d.nouveau }) };
    }
    case 'document': {
      const who = readableName(d.qui);
      return { famille: 'document', ton: 'accent', qui: who, texte: documentText(d) };
    }
    case 'block_status': {
      const who = readableName(d.qui);
      const v = statusVerb(d.statut);
      return { famille: 'document', ton: 'accent', qui: who,
        texte: tp('ev.bloc_status', { qui: who, verbe: v.avant, extrait: d.extrait, apres: v.apres }),
        libelle: localizeBlockStatusLabel(d.statut, d.libelle), document: d.document || null, bloc: d.bloc || null };
    }
    case 'block_remark': {
      const who = readableName(d.qui);
      return { famille: 'document', ton: 'accent', qui: who,
        texte: tp('ev.remark_on_bloc', { qui: who, extrait: d.extrait }),
        libelle: null, document: d.document || null, bloc: d.bloc || null };
    }
    case 'document_remark': {
      const who = readableName(d.qui);
      return { famille: 'document', ton: 'accent', qui: who,
        texte: tp('ev.remark_on_doc', { qui: who, titre: d.titre }),
        libelle: null, document: d.document || null };
    }
    case 'wake': {
      if (d.n == null) {
        return scheduledWakeupRendering(first)
          || { famille: 'reveil', ton: null, qui: null, texte: first.content || '' };
      }
      if (d.quoi === 'pose') {
        return { famille: 'reveil', ton: null, qui: null,
          texte: tp('ev.wakeup_set', { n: d.n, qui: readableName(d.qui), texte: d.texte, cadence: d.cadence }) };
      }
      if (d.quoi === 'arret') {
        return { famille: 'reveil', ton: null, qui: null,
          texte: tp('ev.wakeup_stopped', { n: d.n, raison: d.raison }) };
      }
      return { famille: 'reveil', ton: null, qui: null, texte: tp('ev.wakeup', { n: d.n, texte: d.texte }) };
    }
    case 'question_closed': {
      const who = readableName(d.qui);
      return { famille: 'question', ton: null, qui: who, texte: tp('ev.closed_question', { qui: who }) };
    }
    case 'mandate': {
      const who = readableName(d.qui);
      return { famille: 'mandat', ton: null, qui: who,
        texte: tp('ev.holds_mandate', { qui: who }) };
    }
    case 'waiting_turn':
      // The server's text; "remis ✅" when the session has received the messages (its ✅
      // reaction on the line).
      return { famille: 'neutre', ton: null, qui: null, texte: first.content || '',
        libelle: awaitingDelivery(first) ? tp('ev.remis') : null };
    case 'secret_for_human': {
      const who = readableName(d.qui);
      const label = d.label != null ? String(d.label).trim() : '';
      return {
        famille: 'secret',
        ton: 'accent',
        qui: who,
        texte: label
          ? tp('ev.secret_for_human', { qui: who, label })
          : tp('ev.secret_for_human_bare', { qui: who }),
      };
    }
    case 'invite_pending': {
      const owner = String(d.owner_name || '').trim() || tp('ev.a_session');
      const agent = String(d.agent_name || '').trim() || tp('ev.a_session');
      const requester = readableName(d.requester_handle);
      return {
        famille: 'arrivee',
        ton: 'warn',
        qui: null,
        texte: tp('ev.invite_pending', { owner, agent, requester }),
      };
    }
    case 'gateway_proposal': {
      const action = d.action === 'rearm' || d.action === 'extend' || d.action === 'revoke' ? d.action : 'create';
      const rawContent = String((first && first.content) || '');
      let name = String(d.name || '').trim();
      if (!name) {
        const m = rawContent.match(/"([^"]+)"/);
        if (m) name = m[1].trim();
      }
      if (!name) break;
      const rawAuthor = first && first.author && (first.author.session_role || first.author.session_code || first.author.handle || first.author.name);
      let rawRequester = d.requester || d.qui || rawAuthor || '';
      if (!rawRequester) {
        const m = rawContent.match(/^(\S+)\s+proposed\b/);
        if (m) rawRequester = m[1];
      }
      const who = readableName(rawRequester);
      const hours = Number(d.duration_h) || 0;
      const duration = hours && hours % 24 === 0
        ? tp('pt.gw_prop_days', { n: hours / 24 })
        : tp('pt.gw_prop_hours', { n: hours });
      return {
        famille: 'arrivee',
        ton: 'warn',
        qui: who,
        texte: tp(`ev.gw_prop_${action}`, { qui: who, nom: name, duree: duration }),
      };
    }
    case 'gateway_proposal_decided': {
      let action = d.action === 'rearm' || d.action === 'extend' || d.action === 'revoke' ? d.action : 'create';
      let state = d.state === 'rejected' ? 'rejected' : 'approved';
      let name = String(d.name || '').trim();
      let decidedBy = String(d.decided_by || d.par_qui || '').trim();
      let reason = String(d.reason || '').trim();
      if (!name || !decidedBy) {
        const rawContent = String((first && first.content) || '');
        const m = rawContent.match(/^Guest gateway "([^"]+)" (?:(rearm|extension|revocation) )?proposed by \S+ was (approved|declined) by ([^:]+?)(?::\s*(.+))?$/);
        if (m) {
          if (!name) name = m[1].trim();
          if (m[2] === 'rearm') action = 'rearm';
          else if (m[2] === 'extension') action = 'extend';
          else if (m[2] === 'revocation') action = 'revoke';
          if (!d.state) state = m[3] === 'declined' ? 'rejected' : 'approved';
          if (!decidedBy) decidedBy = m[4].trim();
          if (!reason && m[5]) reason = m[5].trim();
        }
      }
      if (!name || !decidedBy) break;
      const par = readableName(decidedBy);
      const texte = tp(`ev.gw_prop_${state}_${action}`, { par, nom: name })
        + (state === 'rejected' && reason ? ` — ${reason}` : '');
      return {
        famille: state === 'approved' ? 'arrivee' : 'sortie',
        ton: state === 'approved' ? 'live' : null,
        qui: par,
        texte,
      };
    }
  }
  // An unknown kind, or an older line without an event: the server's text, as is (neutral
  // rendering).
  return { famille: 'neutre', ton: null, qui: null,
    texte: (first && first.content) || '' };
}

/**
 * Leaving the thread, all routes ("domain/events.py::_retrait"), with the display name; the
 * consequences (creation passed on, mandate lifted) stay in the detail.
 */
function withdrawalText(d) {
  const who = readableName(d.retire);
  if (d.quitte) return tp('ev.left_thread', { qui: who });
  if (d.par === 'systeme') return tp('ev.left_thread_session_ended', { qui: who });
  if (d.par === 'depart') return tp('ev.left_thread_org_departure', { qui: who });
  if (d.par === 'equipe') return tp('ev.left_thread_team_removal', { qui: who });
  if (d.par === 'disposition') return tp('ev.no_longer_available_to', { qui: who, equipe: d.equipe });
  if (d.sortie) return tp('ev.went_out', { qui: who });
  return tp('ev.removed_by', { qui: who, par: readableName(d.qui) });
}

/**
 * The deposit of a document, the opening of a deck, adding files, archiving, deletion
 * ("domain/events.py::_document").
 */
function documentText(d) {
  const who = readableName(d.qui);
  const said = (key) => tp(key, { qui: who, titre: d.titre });
  if (d.action === 'ready') return said('ev.ready_doc');
  if (d.action === 'attach') {
    const ro = d.effective_access_mode === 'read' || d.access_mode === 'read';
    return tp(ro ? 'ev.attached_doc_ro' : 'ev.attached_doc', { qui: who, titre: d.titre, origin: d.origin_thread_id || '' });
  }
  if (d.action === 'detach') return said('ev.detached_doc');
  if (d.fichiers) {
    return tp('ev.added_files_to', { qui: who, fichiers: tn('ev.n_files', d.fichiers), titre: d.titre });
  }
  // A new version of the document (`deposer --remplace`).
  if (d.version != null) return tp('ev.updated_doc', { qui: who, titre: d.titre, version: d.version });
  if (d.archive_doc === 'restaurer') return said('ev.restored_doc');
  // The human's "I'm done"
  if (d.archive_doc === 'archiver' && d.fini) return said('ev.done_with_doc');
  if (d.archive_doc === 'archiver') return said('ev.archived_doc');
  // Pin or unpin a document of the thread
  if (d.epingle_doc === 'epingler') return said('ev.pinned_doc');
  if (d.epingle_doc === 'desepingler') return said('ev.unpinned_doc');
  if (d.retours) return said('ev.sent_feedback') + (d.resume ? ` (${d.resume})` : '');
  if (d.travail) return said('ev.opened_assembly');
  if (d.supprime) return said('ev.deleted_doc');
  return said('ev.deposited_doc');
}

/**
 * The action of a decision on a block: the wording that says the status. The default choices
 * have their verb, their feminine variants too (keys come from the set label: "Retenue" →
 * `retenue`), and a free choice reads "has decided" (its label is shown next to it). Pure.
 */
function localizeBlockStatusLabel(status, label) {
  if (!label) return null;
  const folded = String(label).trim().toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
  if ((status === 'retenu' || status === 'kept') && (folded === 'retained' || folded === 'kept' || folded === 'keep' || folded === 'retenu' || folded === 'garder')) {
    return tp('trv.st_kept');
  }
  if ((status === 'a_refaire' || status === 'to_redo') && (folded === 'to redo' || folded === 'redo' || folded === 'a refaire' || folded === 'reprendre')) {
    return tp('trv.st_redo');
  }
  if ((status === 'ecarte' || status === 'discarded') && (folded === 'discarded' || folded === 'discard' || folded === 'ecarte' || folded === 'ecarter')) {
    return tp('trv.st_discarded');
  }
  return label;
}

function statusVerb(status) {
  switch (status) {
    case 'retenu': case 'retenue': case 'kept': return { avant: tp('ev.v_kept'), apres: '' };
    case 'ecarte': case 'ecartee': case 'discarded': return { avant: tp('ev.v_rejected'), apres: '' };
    case 'a_refaire': case 'to_redo': return { avant: tp('ev.v_marked'), apres: tp('ev.to_redo') };
    case 'a_revoir': return { avant: tp('ev.v_marked'), apres: tp('ev.to_review') };
    case 'a_voir': case 'to_review': return { avant: tp('ev.v_deferred'), apres: tp('ev.to_see') };
    default: return { avant: tp('ev.v_decided'), apres: '' };
  }
}

/**
 * The line of a human action on a block of a review deck: `block_status` (the decision) or
 * `block_remark`. Pure.
 */
export function isBlockLine(m) {
  return !!m && m.kind === 'system'
    && (m.event === 'block_status' || m.event === 'block_remark');
}

/**
 * The line of the human's remark on a whole document: `document_remark`. Pure.
 */
export function isDocumentRemarkLine(m) {
  return !!m && m.kind === 'system' && m.event === 'document_remark';
}

/**
 * The messages of a page as groups to render: sequences that make a single thing together
 * (`rendu` non-null), the others as they are (`rendu` null: the normal message rendering).
 * Each group: `{m, membres, rendu}`: `m` is the representative (the anchor, the time),
 * `membres` the whole sequence. Pure, tested with real data from the database.
 */
export function mergeEvents(items) {
  const out = [];
  for (const m of items || []) {
    const latest = out[out.length - 1];
    if (latest && groupAccepts(latest, m)) {
      latest.membres.push(m);
      latest.rendu = groupRendering(latest.membres);
      continue;
    }
    out.push({ m, membres: [m], rendu: eventRendering(m) });
  }
  return out;
}

/**
 * The withdrawal of a question, read from a whole page: the card of a withdrawn request
 * takes the values of ITS `request_withdrawn` line (who (role) and reason) wherever it is in
 * the page (messages are often written between the question and its withdrawal), and the
 * line that has its card in the page is no longer rendered: the separate "Question retirée"
 * pill disappears. The line alone (card outside pages) stays a pill. Pure. Returns
 * `{valeurs: Map(idDemande -> {qui, raison}), absorbees: Set(line id)}`.
 */
export function pageWithdrawals(groups) {
  const values = new Map();
  const lines = new Map(); // request id -> id of the line that carries the withdrawal
  for (const g of groups || []) {
    const m = g && g.m;
    if (m && m.event === 'request_withdrawn' && !(g.rendu && g.rendu.demande)) {
      const d = payload(m);
      values.set(Number(d.demande), { qui: readableName(d.qui), raison: d.raison || null });
      lines.set(Number(d.demande), m.id);
    }
  }
  const absorbed = new Set();
  for (const g of groups || []) {
    const m = g && g.m;
    if (m && m.kind === 'request' && m.removed_at && lines.has(m.id)
      && !(g.rendu && g.rendu.demande)) {
      absorbed.add(lines.get(m.id));
    }
  }
  return { valeurs: values, absorbees: absorbed };
}

/**
 * The question as the server would return it now that it is withdrawn. The open thread holds
 * its question in memory from before the withdrawal; without setting there the withdrawal of
 * ITS line (time and reason: what the server writes in the question at the time of the
 * action), the card rendered at the heartbeat stayed full, only reduced on reload. Pure,
 * does not touch the received question.
 */
export function withdrawnQuestion(question, line) {
  const d = payload(line);
  return { ...question, removed_at: line.created_at, removal_reason: d.raison || null };
}

/**
 * A human's answer arrives, and the question in memory dates from before it. Set its answer
 * on it (as `withdrawnQuestion` sets the withdrawal): the card loses its answer controls.
 * Pure, touches neither the question nor the answer received.
 */
export function answeredQuestion(question, answer) {
  return { ...question, answered_at: answer.created_at };
}

/**
 * Does the current group accept `m` as a continuation? Pure. The group of a question
 * (rendering still null) only accepts its withdrawal line.
 */
function groupAccepts(group, m) {
  const firstOnes = group.membres;
  const first = firstOnes[0];
  const events = firstOnes.map((x) => x.event);
  if (!eventRendering(m)) return false; // a normal message closes any group
  if (!group.rendu) {
    return first.kind === 'request' && firstOnes.length === 1
      && m.event === 'request_withdrawn' && payload(m).demande === first.id;
  }
  // Arrival: spawn, then spawn done, then entry.
  if (events.includes('launch')) {
    return (firstOnes.length === 1 && (m.event === 'launch_done' || invitationByLaunch(m)))
      || (firstOnes.length === 2 && events.includes('launch_done') && invitationByLaunch(m));
  }
  if (invitationByLaunch(first)) return false;
  // End: end requested, then end done, then removal by the system.
  if (events.includes('end_requested') || events.includes('end_done')) {
    if (events.includes('end_done')) return firstOnes.length === 2 && withdrawalBySystem(m);
    return m.event === 'end_done' || withdrawalBySystem(m);
  }
  if (withdrawalBySystem(first)) return false;
  // Opening followed by its goal.
  if (first.event === 'opened') return firstOnes.length === 1 && m.event === 'goal';
  // Withdrawn question: the card, then its line.
  if (first.kind === 'request') {
    return firstOnes.length === 1 && m.event === 'request_withdrawn'
      && payload(m).demande === first.id;
  }
  // Consecutive file-addition pills for the same deck and author.
  if (isDeckFileAddition(first) && isDeckFileAddition(m)) {
    const d1 = payload(first);
    const d2 = payload(m);
    return Number(d1.document) === Number(d2.document)
      && readableName(d1.qui) === readableName(d2.qui);
  }
  return false;
}

/**
 * Classifies a system line into 3 levels of attention (the proposal the user chose):
 *  - `action` (Level 1, double-decker cyan pill): new review deck to decide, files added to
 *    a deck to decide, new document or new version deposited for the human (never a
 *    `--note`, never one's own feedback/archives/deletions).
 *  - `alerte` (Level 2, double-decker amber pill): session blocked on exhausted credit,
 *    spawn/end failure, automatic closing when cold, expired invitation.
 *  - `null` (Level 3): stays a discreet 1-line pill (handoffs, human feedback,
 *    entries/exits, renames, efforts, ⏳…).
 *  Returns `{ niveau, qui, action, sousTitre }` or `null`. Pure.
 */
/**
 * Whether `m` is a file-addition pill for a document currently in `draft` state.
 * Draft file additions are hidden in the thread view; historical pills without a draft state stay visible.
 */
export function isDraftFilePill(m, docState = null) {
  if (!m || m.kind !== 'system' || m.event !== 'document') return false;
  const d = payload(m);
  if (!(Number(d.fichiers) > 0) || d.action === 'ready') return false;
  return d.state === 'draft' || !!(docState && docState.state === 'draft');
}

export function classifyEvent(m, docState = null) {
  if (!m || m.kind !== 'system' || !m.event) return null;
  const d = payload(m);
  if (m.event === 'document') {
    if (d.retours || d.archive_doc || d.epingle_doc || d.supprime || d.destinataire === 'note') return null;
    if (isDraftFilePill(m, docState)) return null;
    // A document or deck already decided / filed / archived / empty, or a deck opening
    // followed by files added to the same deck, goes back down to a discreet Level 3 pill.
    if (docState && docState.regle) return null;
    const who = readableName(d.qui);
    const title = d.titre || null;
    if (d.action === 'ready') {
      const round = Number(d.round) > 1 ? Number(d.round) : null;
      const nature = d.nature === 'decide' ? 'decide' : 'read';
      const attachmentIds = Array.isArray(d.attachment_ids)
        ? d.attachment_ids.filter((id) => Number.isInteger(Number(id)) && Number(id) > 0).map(Number)
        : (Array.isArray(d.attachments)
          ? d.attachments.filter((id) => Number.isInteger(Number(id)) && Number(id) > 0).map(Number)
          : []);
      return {
        niveau: 'action',
        qui: who,
        action: tp('ev.action_ready_doc'),
        sousTitre: title,
        nature,
        round,
        attachmentIds,
      };
    }
    if (d.travail && !d.fichiers && docState && docState.suiviFichiers) return null;
    if (d.fichiers) {
      const n = d.fichiers;
      return { niveau: 'action', qui: who,
        action: tp('ev.action_added_files', { fichiers: tn('ev.n_files', n) }), sousTitre: title };
    }
    if (d.version != null) {
      return { niveau: 'action', qui: who,
        action: tp('ev.action_updated', { version: d.version }), sousTitre: title };
    }
    if (d.travail) {
      return { niveau: 'action', qui: who,
        action: tp('ev.action_opened_assembly'), sousTitre: title };
    }
    return { niveau: 'action', qui: who,
      action: tp('ev.action_added_doc'), sousTitre: title };
  }
  if (m.event === 'invited' && d.par === 'credit_epuise') {
    const who = sessionName(d.session);
    if (d.suspended) {
      return { niveau: 'alerte', qui: who,
        action: tp('ev.action_waits_suspended', { fournisseur: creditProvider(d) }),
        sousTitre: tp('ev.suspended_resume_hint') };
    }
    const u = Math.round(Number(d.utilisation) || 100);
    const resumption = creditResumption(d);
    const next = d.outil_cible ? tp('ev.switch_to', { outil: d.outil_cible }) : creditWait(d);
    return { niveau: 'alerte', qui: who,
      action: tp('ev.action_blocked', { fournisseur: creditProvider(d) }),
      sousTitre: tp('ev.subtitle_window', { fenetre: creditWindow(d), pct: u, reprise: resumption, suite: next }) };
  }
  if (isStructuredSpawnRefusal(m.event, d)) {
    const reason = failureReason(d);
    return {
      niveau: 'alerte',
      qui: null,
      action: formatSpawnRefusalHeadline(d),
      sousTitre: reason || null,
    };
  }
  if (m.event === 'launch_failed') {
    return { niveau: 'alerte', qui: null,
      action: tp('ev.action_launch_failed', { suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '' }),
      sousTitre: d.raison || null };
  }
  if (m.event === 'invited' && d.par === 'zdr' && d.client) {
    return { niveau: 'alerte', qui: zdrSessions(d),
      action: tp('ev.action_zdr_client', { abonnement: zdrSubscription(d) }),
      sousTitre: tp('ev.zdr_client_hint') };
  }
  if (m.event === 'invited' && d.par === 'wake_failed') {
    return { niveau: 'alerte', qui: sessionName(d.session),
      action: tp('ev.action_wake_failed'), sousTitre: failureReason(d) || null };
  }
  if (m.event === 'end_failed') {
    return { niveau: 'alerte', qui: null,
      action: tp('ev.action_end_failed', { session: sessionName(d.session) }),
      sousTitre: d.raison || null };
  }
  if (m.event === 'closed_cold') {
    return { niveau: 'alerte', qui: null,
      action: tp('ev.action_auto_closed'),
      sousTitre: d.jours != null ? tp('ev.no_message_for', { jours: d.jours }) : null };
  }
  if (m.event === 'invited' && d.attente === 'expiree') {
    return { niveau: 'alerte', qui: null,
      action: tp('ev.action_invitation_expired'),
      sousTitre: tp('ev.invited_by_paren', { qui: readableName(d.invite), par: readableName(d.qui) }) };
  }
  if (m.event === 'invite_pending') {
    const owner = String(d.owner_name || '').trim() || tp('ev.a_session');
    const agent = String(d.agent_name || '').trim() || tp('ev.a_session');
    const requester = readableName(d.requester_handle);
    return {
      niveau: 'alerte',
      qui: null,
      action: tp('ev.action_invite_pending', { owner }),
      sousTitre: tp('ev.invite_pending_sub', { agent, requester }),
    };
  }
  return null;
}

/**
 * Returns whether an `invite_pending` event targets the currently signed-in user as owner.
 */
export function isPendingInviteForCurrentUser(eventData, currentUser) {
  if (!eventData || !currentUser) return false;
  if (eventData.owner_user_id != null && currentUser.id != null) {
    return Number(eventData.owner_user_id) === Number(currentUser.id);
  }
  const owner = String(eventData.owner_name || '').trim().toLowerCase();
  if (!owner) return false;
  const candidates = [currentUser.display_name, currentUser.login]
    .filter(Boolean)
    .map((s) => String(s).trim().toLowerCase());
  return candidates.includes(owner);
}
