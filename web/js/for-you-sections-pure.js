// @ts-check
/*
 * Odea v2 — for-you-sections-pure.js: the interactive side of "For You": selection and
 * stacking of questions, gestures, progress, reconnection and signature/change detection of
 * the cards. Pure: no DOM, no network.
 */

import { tn, tp, currentAppLanguage } from './i18n-pure.js';
import { normalizePermissions, permissionLabel } from './gateway-pure.js';
import { initials } from './formats-pure.js';
import { contextAlerts } from './sessions-pure.js';
import { permissionSignature } from './permission-pure.js';
import { threadWorkingInfo, threadBackgroundJobInfo } from './activity-pure.js';

/** Put `id` "later": it goes last. */
export function later(tard, id) {
  return (tard || []).filter((x) => x !== id).concat([id]);
}


export const MAX_SEGMENTS = 16;

/**
 * The progress bar: `faits` decided here, `aTrancher` with the top card at rank `ici` (-1:
 * none), `tard` put later. Returns the list of segments (`fait`, `ici`, `''`, `tard`), or `{
 * part }` (0 to 1) when there would be too many to read.
 */
export function progressValue(facts, toDecide, tard, here) {
  const total = facts + toDecide + tard;
  if (!total) return { segments: [] };
  if (total > MAX_SEGMENTS) return { part: facts / total };
  const s = [];
  for (let i = 0; i < facts; i++) s.push('fait');
  for (let i = 0; i < toDecide; i++) s.push(i === here ? 'ici' : '');
  for (let i = 0; i < tard; i++) s.push('tard');
  return { segments: s };
}

/** Below this (px), a press that moves remains a tap. */
export const CLICK_THRESHOLD = 10;
/** Beyond this (px), a clear swipe counts as a gesture. */
export const GESTURE_THRESHOLD = 80;

/**
 * The gesture of a finger, from its final displacement (`dx`, `dy`) and the largest gap
 * reached (`parcouru`): `clic` if it never exceeded the tap threshold, `tard` (to the left),
 * `suivante` (upward), otherwise `rien`. A finger that slid then came back is not a click:
 * an option never leaves from a swipe.
 */
export function classifyGesture(dx, dy, traveled) {
  const ax = Math.abs(dx), ay = Math.abs(dy);
  const far = Math.max(traveled || 0, Math.hypot(dx, dy));
  if (far < CLICK_THRESHOLD) return 'clic';
  if (dx <= -GESTURE_THRESHOLD && ax > ay) return 'tard';
  if (dy <= -GESTURE_THRESHOLD && ay > ax) return 'suivante';
  return 'rien';
}

/**
 * Who is waiting for an answer, in one sentence: the distinct names (three at most, then
 * "and N others"), and how many are overdue.
 */
export function whoWaits(names, late) {
  const u = [...new Set((names || []).filter(Boolean))];
  if (!u.length) return '';
  const list = u.length === 1 ? u[0]
    : u.length <= 3 ? `${u.slice(0, -1).join(', ')}${tp('pt.and')}${u[u.length - 1]}`
      : tp('pt.list_others', { liste: u.slice(0, 2).join(', '), n: u.length - 2 });
  const sentence = u.length > 1 ? tp('pt.qui_attend_many', { liste: list }) : tp('pt.qui_attend_one', { liste: list });
  if (!late) return sentence;
  return `${sentence} ${tn('pt.late_count', late)}`;
}

/**
 * Two letters for an author's badge: the initials of the first two words, else the first two
 * letters of the only word.
 */
/** The French plural of a count: "1 fil", "3 fils". */
function account(n, one, several) { return `${n} ${n > 1 ? several : one}`; }

/**
 * The "the rest" line under the pile on phones: what waits under the cards, as counts; empty
 * when there is nothing.
 */
export function remainderSummary(c) {
  const p = [];
  if (c.acces) p.push(tn('pt.rest_access', c.acces));
  if (c.demandes) p.push(tn('pt.rest_requests', c.demandes));
  if (c.sessions) p.push(tn('pt.rest_sessions', c.sessions));
  if (c.assemblages) p.push(tn('pt.rest_decks', c.assemblages));
  if (c.documents) p.push(tn('pt.rest_docs', c.documents));
  if (c.fils) p.push(tn('pt.rest_threads', c.fils));
  return p.join(' · ');
}

// -- Enter on phones ----------------------------------------------------------------

/**
 * Enter typed in the text field of a card: does it send the answer? On desktop yes, without
 * Shift; on phones never: Enter makes a new line and the answer leaves by its button.
 */
export function enterSends(keyStroke, maj, phone, repeat = false) {
  // A held key never sends: the Enter that chose an option moved the focus to the field, its
  // repeats land there.
  return keyStroke === 'Enter' && !maj && !phone && !repeat;
}

// -- the card no longer closes ------------------------------------------------------

/**
 * The body of a question: on desktop, in full; on phones, folded if it overflows, and an
 * opened fold stays open.
 */
export function bodyMode(phone, expanded, overflows) {
  if (!phone) return 'entier';
  if (expanded) return 'deplie';
  return overflows ? 'replie' : 'entier';
}

/**
 * The title of "For You" when a tool is cut off on a machine (without a waiting decision).
 */
export function disconnectionsTitle(deco) {
  if (deco.length === 1) return tp('pt.deco_one', { outil: deco[0].tool_name, machine: deco[0].machine });
  return tp('pt.deco_many', { n: deco.length });
}

/**
 * What the card of a cut-off tool shows of its reconnection (`flux`: GET
 * /api/v3/ui/reconnects/<id>, or null). `vue`: `bouton` (Reconnect, or Retry after a
 * failure), `attente` (the machine is working), `lien` (open the page; `code`: paste the
 * code), `fait`. `ligne`: the state sentence; `suivre`: reread the flow.
 */
export function reconnectState(stream, machineName) {
  const machineEntry = machineName || tp('pt.reco_machine');
  if (!stream) return { vue: 'bouton', bouton: tp('pt.reco_btn'), ligne: '', suivre: false };
  switch (stream.step) {
    case 'request':
    case 'requested':
      return { vue: 'attente', ligne: tp('pt.reco_starting', { poste: machineEntry }), suivre: true, annuler: true };
    case 'link':
      return { vue: 'lien', code: !!stream.awaiting_code, suivre: true, annuler: true,
        ligne: stream.awaiting_code ? '' : tp('pt.reco_waiting_page') };
    case 'code':
    case 'verification':
      return { vue: 'attente', ligne: tp('pt.reco_checking', { poste: machineEntry }), suivre: true, annuler: false };
    case 'done':
      return { vue: 'fait', ligne: tp('pt.reco_done', { msg: stream.message || tp('pt.reco_reconnected') }),
        suivre: false };
    default: {
      const what = { failed: tp('pt.reco_failed'), expired: tp('pt.reco_expired'), cancelled: tp('pt.reco_cancelled') }[stream.step] || tp('pt.reco_stopped');
      return { vue: 'bouton', bouton: tp('pt.reco_retry'), suivre: false, erreur: stream.step !== 'cancelled',
        ligne: `${what}${stream.message ? ` : ${stream.message}` : ''}` };
    }
  }
}

/**
 * What the card of a cut-off tool draws, as one string: the card is redrawn only when it
 * changes. A redraw under the mouse swallows a click and wipes a field being typed in, and
 * the flow is reread every 2 s while it is followed.
 */
export function reconnectPaintKey(stream, sending, error) {
  const f = stream || {};
  return JSON.stringify([f.id || '', f.step || '', f.url || '', f.user_code || '',
    !!f.awaiting_code, f.message || '', !!sending, error ? (error.status || 1) : 0]);
}

/**
 * The questions of a read to notify: those whose `request_id` was never seen. Each one is
 * marked seen (`seen`, a Set, is updated). A quiet read (`quiet`: the first read, or the
 * first one after a Work / Personal filter change, whose questions arrive all at once) marks
 * without notifying.
 */
export function newQuestionsToNotify(questions, seen, quiet) {
  const out = [];
  for (const q of questions || []) {
    if (!q || seen.has(q.request_id)) continue;
    seen.add(q.request_id);
    if (!quiet) out.push(q);
  }
  return out;
}

/**
 * What "For You" displays, in two parts compared from one reread to the next: `haut` (the
 * decisions still open outside `fait`, access, requests, sessions beyond the threshold,
 * documents) and `fils`. Ages move every minute and are updated in place: they do not count.
 * A reread that only changes threads only redraws the threads: the top card, its fold and
 * its input stay.
 */
export function forYouParts(d, done) {
  const x = d || {};
  const noAge = (k, v) => (k === 'age_min' || k === 'measured_at' ? undefined : v);
  const openOnes = (x.questions || []).filter((q) => !(done && done.has(q.request_id)));
  const alerts = contextAlerts(x.context_sessions).map((s) => [s.session_id, s.metrics.percent]);
  return {
    haut: JSON.stringify([openOnes, x.compactions || [], alerts, x.join_requests || [],
      x.new_logins || [], !!x.short_code, x.enrollments || [], x.abandoned_handoffs || [],
      x.factor_changes || [], !!x.welcome,
      (x.decks || []).map((d) => [d.id, d.to_review, d.spaces || [], !!d.all_spaces]),
      (x.permissions || []).map((p) => [permissionSignature(p), p.spaces || [], !!p.all_spaces]),
      (x.disconnections || []).map((d) => [d.id, d.body, d.reason]),
      (x.project_alerts || []).map((a) => [a.id, a.kind, a.new_version, a.spaces || [], !!a.all_spaces]),
      (x.pending_agent_invites || []).map((i) => [i.id, i.thread_id, i.target_agent_id, i.team_id, i.reason, i.spaces || [], !!i.all_spaces]),
      (x.gateway_proposals || []).map((g) => [g.id, g.thread_id, g.action || 'create', g.target_gateway_id || null, g.read_up_to || null, g.name, g.duration_h, g.history_scope, g.permissions || 'read_write', g.spaces || [], !!g.all_spaces]),
      (x.unapproved_repositories || []).map((r) => [r.machine, r.key, r.path, r.name, (r.tools || []).join(','), r.spaces || [], !!r.all_spaces])], noAge),
    fils: JSON.stringify(x.threads || [], noAge),
  };
}

// -- an in-place update, what stays and what changes --------------------------------

/**
 * The fields that move every minute: they update in place and do not count in a signature.
 */
const noAge = (k, v) => (k === 'age_min' || k === 'measured_at' ? undefined : v);

/**
 * The signature of a question as a card displays it, ages aside; `but` is the goal of its
 * thread (the thread tooltip on the card). Two reads giving the same signature give the same
 * card.
 */
export function questionSignature(q, goal) {
  return JSON.stringify([q || null, goal || null], noAge);
}

/**
 * The signature of a thread as a card displays it, ages aside. `unread`: the "new" state
 * comes from the browser (what it has read), not from the server.
 */
export function threadSignature(f, unread) {
  return JSON.stringify([f || null, !!unread], noAge);
}

/**
 * Compares what is displayed with what must be. `avant`: Map key → signature (what is drawn,
 * in order); `apres`: list of `{ cle, sig }` in the wanted order. Returns `gardees` (same
 * key, same signature: the node stays), `modifiees` (same key, other signature: the node is
 * redone), `nouvelles`, `parties` (to remove), and `ordre` (true if the kept cards no longer
 * follow one another in the same order: they must be placed again).
 */
export function compareKeys(before, after) {
  const keptOnes = [], modifiedOnes = [], newEntries = [];
  const wantedOnes = new Set();
  for (const { cle: key, sig } of after || []) {
    wantedOnes.add(key);
    if (!before || !before.has(key)) newEntries.push(key);
    else if (before.get(key) === sig) keptOnes.push(key);
    else modifiedOnes.push(key);
  }
  const drawnOnes = before ? [...before.keys()] : [];
  const parts = drawnOnes.filter((c) => !wantedOnes.has(c));
  const remain = new Set([...keptOnes, ...modifiedOnes]);
  const previousOne = drawnOnes.filter((c) => remain.has(c));
  const newItem = (after || []).map((x) => x.cle).filter((c) => remain.has(c));
  const order = previousOne.length !== newItem.length || previousOne.some((c, i) => c !== newItem[i]);
  return { gardees: keptOnes, modifiees: modifiedOnes, nouvelles: newEntries, parties: parts, ordre: order };
}

/**
 * What becomes of the top card after a reread. `avant`: the one drawn (`{ rid, sig }`, or
 * null); `apres`: the one needed (or null). `garder`: same question, nothing changed: the
 * node stays, with its text, fold and selection; `refaire`: same question, a field changed:
 * the card is redone in place, without entering again; `entrer`: another question (or the
 * first): only that one plays its entrance; `rien`: no more card.
 */
export function cardAction(before, after) {
  if (!after) return 'rien';
  if (!before || before.rid !== after.rid) return 'entrer';
  return before.sig === after.sig ? 'garder' : 'refaire';
}

/**
 * The age of a timestamp in whole minutes (`nowStampMs`: the corrected server clock): the count
 * the server's `age_min` used to show. Computed here, the field is no longer sent (it
 * prevented the 304 of the poll). null: unreadable timestamp.
 */
export function ageMinute(iso, nowStampMs) {
  // Some browsers only read 3 fraction digits (noyau.parse): the server's microseconds are
  // trimmed.
  const d = Date.parse(String(iso == null ? '' : iso).replace(/(\.\d{3})\d+/, '$1'));
  return Number.isFinite(d) ? Math.max(0, Math.floor((nowStampMs - d) / 60000)) : null;
}

/**
 * The two follow-ups under a question: one click answers with this fixed text and asks the
 * agent to ask the same question differently.
 */
export const RESTARTS = [
  { get libelle() { return tp('pt.relance_concise'); },
    get texte() { return tp('pt.relance_concise_text'); } },
  { get libelle() { return tp('pt.relance_context'); },
    get texte() { return tp('pt.relance_context_text'); } },
];

/**
 * Computes the effective badge count for the "For You" tab, ensuring pending team agent
 * invites are always reflected even if the server badge is absent or behind.
 */
export function forYouBadgeCount(data, openQuestionsCount = 0) {
  const pending = ((data && data.pending_agent_invites) || []).length +
    ((data && data.gateway_proposals) || []).length +
    ((data && data.unapproved_repositories) || []).length;
  if (data && data.badge != null) {
    return Math.max(Number(data.badge) || 0, pending);
  }
  return (Number(openQuestionsCount) || 0) + pending;
}

/**
 * Formats a pending team agent invite record into display fields for the 1-click approval card.
 */
export function pendingInviteView(inv) {
  const rawReq = String((inv && inv.requester_handle) || '').trim();
  const requester = (rawReq.includes('@') ? rawReq.split('@')[0] : rawReq) || tp('pt.an_agent');
  const agentName = String((inv && inv.target_agent_name) || '').trim() || tp('pt.an_agent');
  const machineName = String((inv && inv.target_machine_name) || '').trim();
  const threadSubject = String((inv && inv.thread_subject) || '').trim();
  const teamName = String((inv && inv.team_name) || '').trim();
  const reason = inv && inv.reason ? String(inv.reason).trim() : '';
  return {
    id: inv ? inv.id : null,
    requester,
    agentName,
    machineName,
    threadId: inv ? inv.thread_id : null,
    threadSubject,
    teamId: inv ? inv.team_id : null,
    teamName,
    reason,
    createdAt: inv ? inv.created_at : null,
    title: tp('pt.pending_invite_title', { requester, agent: agentName, subject: threadSubject }),
    agentMeta: [machineName, tp('pt.pending_invite_private')].filter(Boolean).join(' · '),
    teamMeta: teamName ? tp('pt.pending_invite_team', { team: teamName }) : '',
  };
}

/**
 * Formats a pending guest gateway proposal into display fields for its approval card.
 */
export function gatewayProposalView(p) {
  const rawReq = String((p && p.requester_handle) || '').trim();
  const requester = (rawReq.includes('@') ? rawReq.split('@')[0] : rawReq) || tp('pt.an_agent');
  const action = p && (p.action === 'rearm' || p.action === 'extend' || p.action === 'revoke') ? p.action : 'create';
  const name = String((p && p.name) || '').trim();
  const hours = Number(p && p.duration_h) || 0;
  const duration = hours && hours % 24 === 0 ? tp('pt.gw_prop_days', { n: hours / 24 }) : tp('pt.gw_prop_hours', { n: hours });
  const historyLabel = p && p.history_scope === 'all' ? tp('pt.gw_prop_history_all') : tp('pt.gw_prop_history_since');
  const permissions = normalizePermissions(p && p.permissions);
  const permissionsLabel = permissionLabel(permissions);
  const targetGatewayId = p && p.target_gateway_id != null ? Number(p.target_gateway_id) : null;
  const targetSuffix = targetGatewayId ? ` (#${targetGatewayId})` : '';
  const readUpTo = p && p.read_up_to != null && Number(p.read_up_to) > 0 ? Number(p.read_up_to) : null;
  const eyebrow = action === 'rearm' ? tp('pt.gw_prop_eyebrow_rearm')
    : action === 'extend' ? tp('pt.gw_prop_eyebrow_extend')
    : action === 'revoke' ? tp('pt.gw_prop_eyebrow_revoke')
    : tp('pt.gw_prop_eyebrow');
  const title = action === 'rearm' ? tp('pt.gw_prop_title_rearm', { requester, name })
    : action === 'extend' ? tp('pt.gw_prop_title_extend', { requester, name })
    : action === 'revoke' ? tp('pt.gw_prop_title_revoke', { requester, name, target: targetSuffix })
    : tp('pt.gw_prop_title', { requester, name });
  const hint = action === 'rearm' ? tp('pt.gw_prop_hint_rearm')
    : action === 'extend' ? tp('pt.gw_prop_hint_extend')
    : action === 'revoke' ? tp('pt.gw_prop_hint_revoke')
    : tp('pt.gw_prop_hint');
  const approvedTitle = action === 'rearm' ? tp('pt.gw_prop_approved_rearm', { name })
    : action === 'extend' ? tp('pt.gw_prop_approved_extend', { name })
    : action === 'revoke' ? tp('pt.gw_prop_approved_revoke', { name })
    : tp('pt.gw_prop_approved', { name });
  return {
    action,
    targetGatewayId,
    readUpTo,
    readUpToLabel: readUpTo ? tp('pt.gw_prop_read_up_to', { id: readUpTo }) : null,
    eyebrow,
    title,
    hint,
    approvedTitle,
    requester,
    name,
    threadSubject: String((p && p.thread_subject) || '').trim() || `#${(p && p.thread_id) || ''}`,
    duration,
    historyLabel,
    permissions,
    permissionsLabel,
  };
}

/**
 * Computes the spinning-diamond activity view for a thread card in For You,
 * using the server-computed transitive working state fields (`has_working_agent`,
 * `working_via`, `working_agents`).
 */
export function forYouThreadWorking(f) {
  return threadWorkingInfo(f);
}

/**
 * Computes the background-job pulsing-dots view for a thread card in For You,
 * using the server-computed transitive background job fields (`has_background_job`,
 * `background_job_agents`).
 */
export function forYouThreadBackgroundJob(f) {
  return threadBackgroundJobInfo(f);
}

/**
 * Does the signed-in human take part in this "For You" thread? The server says it
 * (`me_participant`, the rule of the thread list), which files a thread between agents apart
 * from their own threads, as the thread column does. A thread only followed (`suivi`) is not
 * participated. The field absent (older server): participated, as before.
 */
export function forYouThreadTakesPart(f) {
  if (!f || f.suivi) return false;
  return f.me_participant !== false;
}

/**
 * Formats an unapproved repository entry into localized display fields for the
 * 1-click Approve / Ignore card in "For You".
 */
export function unapprovedRepositoryView(repo, lang = currentAppLanguage()) {
  const isFr = lang === 'fr';
  const machine = String((repo && repo.machine) || '').trim();
  const path = String((repo && (repo.path || repo.key)) || '').trim();
  const key = String((repo && (repo.key || repo.path)) || '').trim();
  const cleanPath = path.replace(/\\+/g, '/').replace(/\/+$/, '');
  const fallbackName = cleanPath ? cleanPath.slice(cleanPath.lastIndexOf('/') + 1) : '';
  const name = String((repo && repo.name) || '').trim() || fallbackName || key;
  const tools = Array.isArray(repo && repo.tools) ? repo.tools.filter(Boolean) : [];
  const requestedAt = (repo && repo.requested_at) || null;
  const id = `${machine}:${key}`;
  const title = isFr
    ? (machine ? `Approuver le dépôt ${name} sur ${machine} ?` : `Approuver le dépôt ${name} ?`)
    : (machine ? `Approve repository ${name} on ${machine}?` : `Approve repository ${name}?`);
  return {
    id,
    machineId: (repo && repo.machine_id) || null,
    machine,
    key,
    path,
    name,
    tools,
    requestedAt,
    eyebrow: isFr ? 'Approbation de dépôt' : 'Repository approval',
    title,
    approveLabel: isFr ? 'Approuver' : 'Approve',
    ignoreLabel: isFr ? 'Ignorer' : 'Ignore',
    approvedToast: isFr
      ? (machine ? `Dépôt ${name} approuvé sur ${machine}.` : `Dépôt ${name} approuvé.`)
      : (machine ? `Approved repository ${name} on ${machine}.` : `Approved repository ${name}.`),
    ignoredToast: isFr
      ? (machine ? `Dépôt ${name} ignoré sur ${machine}.` : `Dépôt ${name} ignoré.`)
      : (machine ? `Ignored repository ${name} on ${machine}.` : `Ignored repository ${name}.`),
  };
}

/**
 * Hero title for "For You" when unapproved repositories await owner approval.
 */
export function unapprovedRepositoriesTitle(count, lang = currentAppLanguage()) {
  const n = Number(count) || 0;
  if (lang === 'fr') {
    return n === 1 ? '1 dépôt à approuver' : `${n} dépôts à approuver`;
  }
  return n === 1 ? '1 repository to approve' : `${n} repositories to approve`;
}

/**
 * Hero subtitle for "For You" when unapproved repositories await owner approval.
 */
export function unapprovedRepositoriesHero(lang = currentAppLanguage()) {
  return lang === 'fr'
    ? 'Approuve ou ignore ces dépôts pour autoriser ou bloquer les sessions agents dessus.'
    : 'Approve or ignore these repositories to allow or block agent sessions on them.';
}
