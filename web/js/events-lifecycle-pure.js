// @ts-check
/*
 * Odea v2 — events-lifecycle-pure.js: the lines about the life of a thread and of its participants: opening,
 * goal, launches, invitations, arrivals, departures, ends, closing, renames.
 * Each renderer takes the `event_data` and the line, and returns `{famille, ton, qui, texte,
 * ...}`, or null to leave the line to the neutral rendering (the server's text). Pure.
 */

import { renderHandoffEvent } from './handoff-events-pure.js';
import { tp } from './i18n-pure.js';
import { failureReason, isStructuredSpawnRefusal, renderSpawnRefusal } from './spawn-refusal-pure.js';
import { becauseNote, chainNote, creditProvider, creditResumption, creditWait, creditWindow, entryReason, readableName, sessionName, zdrSessions, zdrSubscription } from './events-shared-pure.js';


/**
 * The life of a guest by code (`par == 'passerelle'`, `domain/events.py::_passerelle`):
 * `qui` there is the GUEST, `par_qui` the person acting, not the fields of a session
 * invitation.
 */
export function gatewayRendering(event, d) {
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

/** The renderers of the thread itself (opening, goal, closing, renames), by event kind. */
const THREAD_RENDERERS = {
  opened: (d) => {
    // "Without me": opened for others, the creator does not enter.
    const link = d.hors ? tp('ev.for') : tp('ev.with');
    const withIt = Array.isArray(d.avec) ? `${link}${d.avec.map(readableName).join(', ')}` : '';
    const forWhom = d.lancement ? tp('ev.to_launch') : withIt;
    const who = readableName(d.qui);
    return { famille: 'fil', ton: null, qui: who, texte: tp('ev.opened_thread', { qui: who }) + forWhom };
  },
  goal: (d) => {
    const who = readableName(d.qui);
    if (d.confirmed || d.reconfirme) {
      return { famille: 'fil', ton: null, qui: who,
        texte: tp('ev.goal_confirmed', { qui: who, but: d.but }) };
    }
    return { famille: 'fil', ton: null, qui: who,
      texte: tp(d.ancien ? 'ev.goal_replaced' : 'ev.goal_set', { qui: who, but: d.but }) };
  },
  closed: (d) => {
    const who = readableName(d.qui);
    // Conclusion proposed, not required: without it, "Emma a fermé le fil", nothing
    // invented.
    return { famille: 'fermeture', ton: null, qui: who,
      texte: tp('ev.closed_thread', { qui: who }) + (d.conclusion ? tp('ev.conclusion', { texte: d.conclusion }) : '') };
  },
  closed_cold: (d) => {
    return { famille: 'echec', ton: 'warn', qui: null,
      texte: tp('ev.auto_closed', { jours: d.jours }) };
  },
  closed_no_agent: (d) => {
    // The wake-ups the close cancelled are named, never dropped silently.
    const list = Array.isArray(d.wakeups) ? d.wakeups : [];
    const named = list.map((w) => `#${w.number} « ${w.start} »`).join(', ');
    return { famille: 'echec', ton: 'warn', qui: null,
      texte: tp('ev.closed_no_agent') + (list.length ? tp('ev.closed_no_agent_wakeups', { n: list.length, liste: named }) : '') };
  },
  reopened: (d) => {
    const who = readableName(d.qui);
    return { famille: 'fil', ton: null, qui: who, texte: tp('ev.reopened_thread', { qui: who, motif: d.motif }) };
  },
  renamed: (d) => {
    if ('session' in d) {
      const who = sessionName(d.session);
      return { famille: 'fil', ton: null, qui: who,
        texte: tp('ev.session_renamed', { qui: who, role: d.role, par: readableName(d.qui) }) };
    }
    const who = readableName(d.qui);
    return { famille: 'fil', ton: null, qui: who,
      texte: tp('ev.thread_renamed', { qui: who, ancien: d.ancien, nouveau: d.nouveau }) };
  },
  mandate: (d) => {
    const who = readableName(d.qui);
    return { famille: 'mandat', ton: null, qui: who,
      texte: tp('ev.holds_mandate', { qui: who }) };
  },
};

/** The renderers of its participants (launches, invitations, arrivals, departures, ends). */
const PARTICIPANT_RENDERERS = {
  launch: (d) => {
    const roleName = d.role ? ` ${tp('ev.quoted', { texte: d.role })}` : '';
    const who = readableName(d.qui);
    return { famille: 'arrivee', ton: 'live', qui: who,
      texte: tp('ev.requested_session', { qui: who }) + roleName };
  },
  launch_done: (d) => {
    return { famille: 'arrivee', ton: 'live', qui: null,
      texte: tp('ev.session_launched') + (d.machine ? tp('ev.on_machine', { machine: d.machine }) : '') };
  },
  spawn_refused: (d) => {
    return renderSpawnRefusal(d);
  },
  launch_failed: (d, first) => {
    if (isStructuredSpawnRefusal(first.event, d)) {
      return renderSpawnRefusal(d);
    }
    return { famille: 'echec', ton: 'warn', qui: null,
      texte: tp('ev.launch_failed', { suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '', raison: d.raison }) };
  },
  invited: (d) => {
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
      return renderHandoffEvent(d, readableName);
    }
    if (d.attente === 'expiree') {
      return { famille: 'arrivee', ton: null, qui: null,
        texte: tp('ev.invitation_expired', { invite: readableName(d.invite), qui: readableName(d.qui) }) };
    }
    if (d.attente === 'acceptee') {
      const who = readableName(d.invite);
      return { famille: 'arrivee', ton: 'live', qui: who,
        texte: tp('ev.invited_by', { qui: who, par: readableName(d.qui) }) + entryReason(d) };
    }
    const pendingWait = d.attente === 'posee' ? tp('ev.pending_dash') : '';
    const who = readableName(d.invite);
    return { famille: 'arrivee', ton: d.attente === 'posee' ? null : 'live', qui: who,
      texte: tp('ev.invited_by', { qui: who, par: readableName(d.qui) }) + entryReason(d) + pendingWait };
  },
  joined: (d) => {
    const who = readableName(d.qui);
    // A launched session whose launcher imposed a choice: by whom, and why.
    const note = d.by === 'launch' ? becauseNote(d) + chainNote(d) : '';
    const launcher = note && d.who ? tp('ev.launched_by', { qui: readableName(d.who) }) : '';
    if (d.by === 'launch') {
      return { famille: 'arrivee', ton: 'live', qui: who,
        texte: tp('ev.joined_thread', { qui: who }) + launcher + note };
    }
    // Came in by itself: the line says so, and why (#943).
    return { famille: 'arrivee', ton: 'live', qui: who,
      texte: tp('ev.came_on_own', { qui: who }) + entryReason(d) };
  },
  removed: (d) => {
    const who = readableName(d.retire);
    return { famille: 'sortie', ton: null, qui: who, texte: withdrawalText(d) };
  },
  left: (d) => {
    if (d.auto) return null; // automatic departure: the server's text (neutral)
    const who = readableName((d.qui || {}).nom);
    return { famille: 'sortie', ton: null, qui: who,
      texte: tp('ev.left_thread', { qui: who }) + (d.raison ? tp('ev.reason_label', { raison: d.raison }) : '') };
  },
  end_requested: (d) => {
    return { famille: 'sortie', ton: null, qui: null,
      texte: tp('ev.end_requested', { qui: readableName(d.qui), session: sessionName(d.session) }) };
  },
  end_done: (d) => {
    const who = sessionName(d.session);
    return { famille: 'sortie', ton: null, qui: who, texte: tp('ev.ended', { qui: who }) };
  },
  end_failed: (d) => {
    return { famille: 'echec', ton: 'warn', qui: null,
      texte: tp('ev.end_failed', { session: sessionName(d.session), raison: d.raison }) };
  },
};

/** The renderers of this family, keyed by event kind. */
export const LIFECYCLE_RENDERERS = { ...THREAD_RENDERERS, ...PARTICIPANT_RENDERERS };
