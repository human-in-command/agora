/*
 * Agora v2 — the user's interface, for-you-pure.js:
 * "For You" says who is speaking (the session name in plain words, then its address
 * `agent@machine#code` and its repository in small; for someone else's agent the server has
 * already removed machine and repository, nothing is reinvented here), and renders a pending
 * enrollment request.
 *
 * A session without a role is named "repository · code" (`displayName`, sessions-pure.js).
 *
 * A thread excerpt reads as plain text: without Markdown marks (**, `, #, links) nor the
 * agents' line of a carrier message (`readableExcerpt`).
 *
 * For You as cards: one card per decision. The title and body of a question, the option and
 * its impact, the order of the pile ("later" at the end), the progress bar and the
 * classification of a finger gesture (a swipe is never a click).
 *
 * The whole question on desktop, an unfold that survives the reread, and a reread that only
 * redraws the part that changed (`forYouParts`).
 *
 * "Choose, then send": the selection state of a card (`selectionState`), and the title of a
 * question that only raises a real first line, not a finished sentence ("The problem: …").
 *
 * An in-place update: the signatures of a question and of a thread, the comparison of what
 * is drawn with what must be drawn (`compareKeys`) and the fate of the top card
 * (`cardAction`): an unchanged card keeps its node, only a new question enters.
 *
 * Pure logic (neither DOM nor network; only imports sessions-pure.js and attachments-pure.js, also
 * pure): unit tests in tests/front/pourtoi-origine.test.mjs, nom-provisoire-535.test.mjs,
 * documents-584.test.mjs, pourtoi-cartes-611.test.mjs, pourtoi-628.test.mjs,
 * pourtoi-choisir-641.test.mjs and pourtoi-en-place-134.test.mjs.
 */

import { tn, tp, currentAppLanguage } from './i18n-pure.js';
import { normalizePermissions, permissionLabel } from './gateway-pure.js';
import { initials } from './formats-pure.js';
import { contextAlerts, displayName } from './sessions-pure.js';
import { externalAgentAddress, externalAgentDisplayName, isExternalAgent } from './agent-name-pure.js';
export { initials };
import { carrierSummary } from './attachments-pure.js';
import { permissionSignature } from './permission-pure.js';
import { threadWorkingInfo, threadBackgroundJobInfo } from './activity-pure.js';
import {
  contextLabels, filterByContext, filterDocuments, filterThreads, isFiltering,
  matchesContextFilter, otherContextMode, threadAwaitsHuman, threadVisible,
} from './context-filter-pure.js';

/** The reminder of the approval screen and of the "For You" alert. */
export const ENROLLMENT_REMINDER = 'N’approuve que le code affiché sur ta machine : '
  + 'si tu n’as rien lancé, refuse.';
/** The enrollment reminder in the active language. */
export function enrollmentReminder() { return tp('enrol.reminder'); }

/**
 * The author of a card, from `{handle, session_code, session_role, repo}`: the name (role,
 * else code, else agent), the address (`handle#code`, handle alone without a code), the
 * repository or null.
 */
export function cardAuthor(x) {
  if (isExternalAgent(x)) {
    const roleName = (x && x.session_role) || null;
    const pubName = externalAgentDisplayName(x);
    return { nom: roleName || pubName || tp('pt.an_agent'),
      adresse: externalAgentAddress(x),
      depot: null };
  }
  const handle = (x && x.handle) || '';
  const code = (x && x.session_code) || null;
  const roleName = (x && x.session_role) || null;
  const name = displayName(roleName, code, x && x.repo) || handle.split('@')[0] || tp('pt.an_agent');
  return { nom: name, adresse: code && handle ? `${handle}#${code}` : handle,
    depot: (x && x.repo) || null };
}

/** The small line under the question: the address (the repository is in the header). */
export function smallLine(a) {
  return a.adresse || '';
}

/**
 * The header of a card: the session name, then the repository. `nom` is the name already
 * formatted by the caller (`nomSession`).
 */
export function cardHead(name, a) {
  return { nom: name || tp('pt.an_agent'), depot: (a && a.depot) || null };
}

/** The author of a question (`questions` of `GET /api/v3/ui/for-you`). */
export function questionAuthor(q) {
  if (!q) return cardAuthor(null);
  return cardAuthor({
    handle: q.author_handle,
    name: q.author_external ? q.author_handle : undefined,
    agent_type: q.author_agent_type,
    session_code: q.author_session_code,
    session_role: q.author_session_role,
    repo: q.author_repo,
    external: !!q.author_external,
    public_name_source: q.author_public_name_source,
    owner_display_name: q.author_owner_display_name,
    ref: q.author_ref,
  });
}

/**
 * The author of an entry request (`join_requests`): `ref` is already their address, masked
 * for someone else's agent.
 */
export function requestAuthor(d) {
  if (isExternalAgent(d)) {
    const pubName = externalAgentDisplayName(d);
    return { nom: d.session_role || pubName || tp('pt.an_agent'),
      adresse: externalAgentAddress(d), depot: null };
  }
  const code = d.session_code || null;
  return { nom: displayName(d.session_role, code, d.repository) || d.agent || d.who,
    adresse: d.ref || d.who || '', depot: d.repository || null };
}

/**
 * The text of a pending enrollment request (`nowStampMs`: the corrected server clock; the age no
 * longer comes from the body).
 */
export function enrollmentText(e, nowStampMs) {
  const what = e.kind === 'application' ? tp('pt.enrol_app') : tp('pt.enrol_machine');
  const ip = e.requested_ip ? tp('pt.enrol_from_ip', { ip: e.requested_ip }) : tp('pt.enrol_from_unknown');
  return tp('pt.enrol_line', { quoi: what, machine: e.machine, ip, code: e.user_code, min: ageMinute(e.requested_at, nowStampMs) });
}

/**
 * A thread excerpt (200 characters at most, cut anywhere) read as plain text: the excerpt is
 * too short for a Markdown rendering (a cut bold does not close), so marks are removed
 * (bold, italic, code, headings, quotes, links and images (their text stays), bullets ("·"))
 * and an orphan mark from a cut. The agents' line of a carrier message becomes "Image: name
 * (size)". Lines follow one another on a single one.
 */
export function readableExcerpt(text) {
  const raw = String(text == null ? '' : text);
  const carrier = carrierSummary(raw);
  if (carrier) return carrier;
  const lines = raw.replace(/\r\n?/g, '\n').replace(/```[^\n]*/g, '').split('\n').map((l) => {
    const chip = /^\s*(?:[-*+]|\d+[.)])\s+/.test(l);
    const x = l.replace(/^\s*#{1,6}\s+/, '').replace(/^\s*>\s?/, '').replace(/^\s*(?:[-*+]|\d+[.)])\s+/, '').trim();
    return x ? { x, puce: chip } : null;
  }).filter(Boolean);
  const s0 = lines.map((l, i) => (i && l.puce ? `· ${l.x}` : l.x)).join(' ');
  const s = s0.replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/(\*\*|__)(\S(?:.*?\S)?)\1/g, '$2')
    .replace(/(^|[^\w*])\*(\S(?:.*?\S)?)\*(?!\w)/g, '$1$2')
    .replace(/\*\*|`/g, '');
  return s.replace(/\s+/g, ' ').trim();
}

// -- For You as cards --------------------------------------------------------------

/** Beyond this, the first line of a question stays in the body. */
export const TITLE_MAX = 160;

/**
 * The title and body of a question (`content`, Markdown): the first line as a title, in
 * plain text, if it is short, is not a structure line (list, table, code, quote) and is not
 * a finished sentence: a final period means a running statement, not a title: "The problem:
 * …" stays in the body. Otherwise no title and the whole text as body. The server gives no
 * separate title.
 */
export function questionTitle(content) {
  const raw = String(content == null ? '' : content).replace(/\r\n?/g, '\n').trim();
  const i = raw.indexOf('\n');
  const firstOne = (i < 0 ? raw : raw.slice(0, i)).trim();
  if (!firstOne || /^(```|\||[-*+]\s|\d+[.)]\s|>)/.test(firstOne)) return { titre: null, corps: raw };
  const title = readableExcerpt(firstOne);
  if (!title || title.length > TITLE_MAX || /[.;]$/.test(title)) return { titre: null, corps: raw };
  return { titre: title, corps: i < 0 ? '' : raw.slice(i + 1).trim() };
}

/**
 * "Choose, then send". The state of a card after a gesture, without DOM: `coches`: the boxes
 * checked before (indices); `touchee`: the tapped option; `annuler`: Escape; `multi`: the
 * "several choices" mode. Returns `{ o, libelle }`: the boxes to check afterwards and the
 * label of the send button. Tapping an option selects it alone and renames the button ("Send
 * B"); nothing leaves. In "several choices", tapping checks or unchecks and the button stays
 * "Send". Escape unchecks everything. Nothing to send: "Send".
 */
export function selectionState({ coches: checkedList = [], touchee: touched = null, annuler: cancel = false, multi = false } = {}) {
  const letter = (i) => String.fromCharCode(65 + i);
  const guard = (checkedList || []).filter((i) => Number.isInteger(i) && i >= 0);
  if (multi) {
    if (touched == null) return { o: guard, libelle: tp('pt.send') };
    const o = guard.includes(touched)
      ? guard.filter((i) => i !== touched)
      : guard.concat([touched]).sort((a, b) => a - b);
    return { o, libelle: tp('pt.send') };
  }
  if (cancel) return { o: [], libelle: tp('pt.send') };
  if (touched != null) return { o: [touched], libelle: tp('pt.send_letter', { l: letter(touched) }) };
  return { o: guard, libelle: guard.length ? tp('pt.send_letter', { l: letter(guard[0]) }) : tp('pt.send') };
}

/**
 * An option "choice — its impact" (the format the agents' welcome sheet asks for): the
 * choice, then the impact in small. Without an em dash (or en dash) surrounded by spaces,
 * the text alone. A choice that is only a marker ("A — …", "2) — …") would repeat the badge:
 * the impact becomes the label.
 */
export function splitOption(text) {
  const s = String(text == null ? '' : text).trim();
  const m = /\s[—–]\s/.exec(s);
  if (!m || m.index === 0) return { titre: s, detail: null };
  const title = s.slice(0, m.index).trim();
  const detail = s.slice(m.index + m[0].length).trim();
  if (!detail) return { titre: s, detail: null };
  if (/^[\p{L}\p{N}][.):]?$/u.test(title)) return { titre: detail, detail: null };
  return { titre: title, detail };
}

/**
 * The order of the pile: the question that has waited the longest first (the age is read
 * from the timestamp, `age_min` is no longer sent; an unreadable timestamp goes first, like
 * the former missing age); those put "later" (ids, from oldest gesture to most recent) go
 * last, in their order.
 */
export function stackOrder(questions, tard) {
  const age = (q) => {
    const d = Date.parse(String(q.created_at || '').replace(/(\.\d{3})\d+/, '$1'));
    return Number.isFinite(d) ? d : -Infinity;
  };
  const sortBy = (questions || []).slice().sort((a, b) => age(a) - age(b) || a.request_id - b.request_id);
  const rank = new Map((tard || []).map((id, i) => [id, i]));
  return {
    aTrancher: sortBy.filter((q) => !rank.has(q.request_id)),
    tard: sortBy.filter((q) => rank.has(q.request_id)).sort((a, b) => rank.get(a.request_id) - rank.get(b.request_id)),
  };
}

/**
 * The top card: the previous one if still to be decided, otherwise the first; null when the
 * pile is empty.
 */
export function currentItem(ids, before) {
  if (before != null && ids.includes(before)) return before;
  return ids.length ? ids[0] : null;
}

/** "Next": the following card, the first after the last. */
export function following(ids, id) {
  const i = ids.indexOf(id);
  if (i < 0) return ids.length ? ids[0] : null;
  return ids[(i + 1) % ids.length];
}

/**
 * The card taking the place of `id`, gone (answered, closed, put later): the one after in
 * the old order, otherwise the first; null if `id` was alone.
 */
export function afterWithdrawal(ids, id) {
  const remainder = ids.filter((x) => x !== id);
  if (!remainder.length) return null;
  const i = ids.indexOf(id);
  return i >= 0 && i < remainder.length ? remainder[i] : remainder[0];
}

/** Put `id` "later": it goes last. */
export function later(tard, id) {
  return (tard || []).filter((x) => x !== id).concat([id]);
}

/** Bring `id` back from "later" into the pile. */
export function bringBackLate(tard, id) {
  return (tard || []).filter((x) => x !== id);
}

/** The "later" ids still open; the others do not accumulate. */
export function keepAlive(tard, aliveList) {
  const v = new Set(aliveList);
  return (tard || []).filter((x) => v.has(x));
}

/** Beyond this, progress is a continuous bar, no longer segments. */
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
export function enterSends(keyStroke, maj, phone) {
  return keyStroke === 'Enter' && !maj && !phone;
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
      x.factor_changes || [],
      (x.decks || []).map((d) => [d.id, d.to_review]),
      (x.permissions || []).map(permissionSignature),
      (x.disconnections || []).map((d) => [d.id, d.body, d.reason]),
      (x.project_alerts || []).map((a) => [a.id, a.kind, a.new_version]),
      (x.pending_agent_invites || []).map((i) => [i.id, i.thread_id, i.target_agent_id, i.team_id, i.reason]),
      (x.gateway_proposals || []).map((g) => [g.id, g.thread_id, g.action || 'create', g.target_gateway_id || null, g.read_up_to || null, g.name, g.duration_h, g.history_scope, g.permissions || 'read_write']),
      (x.unapproved_repositories || []).map((r) => [r.machine, r.key, r.path, r.name, (r.tools || []).join(',')]),
      x.hidden_pending || 0], noAge),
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

/**
 * Applies the Work / Personal context filter to every project-, thread- or session-scoped
 * section of a For You payload — including items awaiting a human response (`questions`,
 * `permissions`, `join_requests`, `pending_agent_invites`, `gateway_proposals`,
 * `unapproved_repositories`, `decks`, `compactions`, `abandoned_handoffs`, `project_alerts`,
 * `documents`, `context_sessions`, and `threads`) — while keeping untagged/dual-tagged items
 * and account-wide security or disconnection alerts (`new_logins`, `short_code`,
 * `factor_changes`, `enrollments`, `disconnections`) visible.
 *
 * Subtracts only hidden server-badge buckets (`ui_parity.go` + `unapproved_repositories`
 * added in `handlers_ui.go`) from `badge`. Reports `hidden_pending` for the tab badge and
 * header guardrail ("2 en attente dans Perso" / "2 waiting in Personal"), adding hidden
 * awaiting threads (`awaits_me` / `my_wakeup`, deduplicated against hidden questions on the
 * same thread) and hidden documents awaiting review (`to_review > 0`, deduplicated against
 * hidden decks) without subtracting those non-badge buckets from `badge`.
 */
export function filterForYouByContext(data, filter) {
  if (!data || !isFiltering(filter)) return data;
  const keepList = (arr) => filterByContext(arr || [], filter);
  const questions = keepList(data.questions);
  const permissions = keepList(data.permissions);
  const joinRequests = keepList(data.join_requests);
  const pendingAgentInvites = keepList(data.pending_agent_invites);
  const gatewayProposals = keepList(data.gateway_proposals);
  const unapprovedRepositories = keepList(data.unapproved_repositories);
  const decks = filterDocuments(data.decks || [], filter).shown;
  const compactions = keepList(data.compactions);
  const abandonedHandoffs = keepList(data.abandoned_handoffs);
  const projectAlerts = keepList(data.project_alerts);
  const documents = filterDocuments(data.documents || [], filter).shown;
  const contextSessions = keepList(data.context_sessions);
  const hasThreads = Array.isArray(data.threads);
  const threadsCtx = hasThreads ? filterThreads(data.threads, filter, null) : null;

  const hiddenCount = (orig, kept) => Math.max(0, (Array.isArray(orig) ? orig.length : 0) - kept.length);
  const hiddenBadge = hiddenCount(data.questions, questions)
    + hiddenCount(data.permissions, permissions)
    + hiddenCount(data.join_requests, joinRequests)
    + hiddenCount(data.pending_agent_invites, pendingAgentInvites)
    + hiddenCount(data.gateway_proposals, gatewayProposals)
    + hiddenCount(data.unapproved_repositories, unapprovedRepositories)
    + hiddenCount(data.decks, decks)
    + hiddenCount(data.compactions, compactions)
    + hiddenCount(data.abandoned_handoffs, abandonedHandoffs)
    + hiddenCount(data.project_alerts, projectAlerts);

  const hiddenQuestionThreads = new Set();
  for (const q of Array.isArray(data.questions) ? data.questions : []) {
    if (q && q.thread_id != null && !matchesContextFilter(q.context_tags, filter)) {
      hiddenQuestionThreads.add(String(q.thread_id));
    }
  }
  let hiddenAwaitingThreads = 0;
  const countedHiddenThreads = new Set();
  if (hasThreads) {
    for (const th of data.threads) {
      if (!th || threadVisible(th, filter, null) || !threadAwaitsHuman(th)) continue;
      const tid = th.thread_id != null ? th.thread_id : th.id;
      if (tid != null) {
        const key = String(tid);
        if (hiddenQuestionThreads.has(key) || countedHiddenThreads.has(key)) continue;
        countedHiddenThreads.add(key);
      }
      hiddenAwaitingThreads += 1;
    }
  }

  const hiddenDeckIds = new Set();
  for (const d of Array.isArray(data.decks) ? data.decks : []) {
    if (d && d.id != null && !matchesContextFilter(d.context_tags, filter)) {
      hiddenDeckIds.add(String(d.id));
    }
  }
  let hiddenReviewDocs = 0;
  const countedHiddenDocs = new Set();
  for (const d of Array.isArray(data.documents) ? data.documents : []) {
    if (!d || matchesContextFilter(d.context_tags, filter) || (d.to_review | 0) <= 0) continue;
    if (d.id != null) {
      const key = String(d.id);
      if (hiddenDeckIds.has(key) || countedHiddenDocs.has(key)) continue;
      countedHiddenDocs.add(key);
    }
    hiddenReviewDocs += 1;
  }

  const hiddenPending = hiddenBadge + hiddenAwaitingThreads + hiddenReviewDocs;
  const badge = data.badge != null ? Math.max(0, (Number(data.badge) || 0) - hiddenBadge) : data.badge;
  const out = {
    ...data,
    questions,
    permissions,
    join_requests: joinRequests,
    pending_agent_invites: pendingAgentInvites,
    gateway_proposals: gatewayProposals,
    unapproved_repositories: unapprovedRepositories,
    decks,
    compactions,
    abandoned_handoffs: abandonedHandoffs,
    project_alerts: projectAlerts,
    documents,
    context_sessions: contextSessions,
    badge,
    hidden_pending: hiddenPending,
  };
  if (threadsCtx) {
    out.threads = threadsCtx.shown;
    out.threads_hidden = threadsCtx.hidden;
  }
  return out;
}

/**
 * Guardrail text announcing pending For You items hidden in the other context
 * (e.g. "2 en attente dans Perso" / "2 waiting in Personal"); empty when none are hidden.
 */
export function hiddenPendingLabel(hiddenPending, filter, lang) {
  const n = Math.max(0, Number(hiddenPending) || 0);
  const other = otherContextMode(filter);
  if (!n || !other) return '';
  return tn('pt.hidden_pending', n, { context: contextLabels(lang)[other] });
}

/**
 * Presentation model for the "For You" tab badge and page title when a Work / Personal
 * filter is active: keeps visible count primary, adds "+H" when other-context items wait,
 * and shows a discreet muted "+H" badge with full tooltip even when visibleCount is 0.
 */
export function forYouBadgeView(visibleCount, hiddenPending, filter, lang) {
  const vis = Math.max(0, Number(visibleCount) || 0);
  const hid = isFiltering(filter) ? Math.max(0, Number(hiddenPending) || 0) : 0;
  const label = hiddenPendingLabel(hid, filter, lang);
  if (vis === 0 && hid === 0) {
    return { visible: false, text: '0', muted: false, title: '', ariaLabel: '', docTitle: 'Agora' };
  }
  if (vis > 0 && hid === 0) {
    return { visible: true, text: String(vis), muted: false, title: '', ariaLabel: String(vis), docTitle: tp('pt.doc_title', { n: vis }) };
  }
  if (vis > 0 && hid > 0) {
    const full = `${vis} · ${label}`;
    return { visible: true, text: `${vis} +${hid}`, muted: false, title: full, ariaLabel: full, docTitle: tp('pt.doc_title', { n: vis }) };
  }
  return { visible: true, text: `+${hid}`, muted: true, title: label, ariaLabel: label, docTitle: `(${label}) — Agora` };
}

/**
 * Filters a GET /api/v3/ui/silent-sessions response under the Work / Personal context filter,
 * excluding threads and sessions from the hidden context and recomputing the session total.
 */
export function filterSilentSessions(payload, filter) {
  if (!payload || !isFiltering(filter)) return payload;
  const keptThreads = [];
  let totalSessions = 0;
  for (const th of payload.threads || []) {
    if (!th || !matchesContextFilter(th.context_tags, filter)) continue;
    const rawSessions = Array.isArray(th.sessions) ? th.sessions : [];
    const sessions = rawSessions.filter((s) => matchesContextFilter(s && s.context_tags, filter));
    if (rawSessions.length > 0 && sessions.length === 0) continue;
    keptThreads.push({ ...th, sessions });
    totalSessions += sessions.length;
  }
  return { ...payload, threads: keptThreads, sessions: totalSessions };
}
