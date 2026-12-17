// @ts-check
/*
 * Odea v2 — the user's interface, for-you-pure.js:
 * "For You" says who is speaking (the session name in plain words, then its address
 * `agent@machine#code` and its repository in small; for someone else's agent the server has
 * already removed machine and repository, nothing is reinvented here), and renders a pending
 * enrollment request.
 *
 * A session without a role is named "repository · code" (`displayName`, sessions-pure.js).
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
 * B"); tapping it again clears it; nothing leaves. In "several choices", tapping checks or
 * unchecks and the button stays "Send". Escape unchecks everything. Nothing to send: "Send".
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
  if (touched != null && guard.length === 1 && guard[0] === touched) return { o: [], libelle: tp('pt.send') };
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

import { ageMinute } from './for-you-sections-pure.js';

export {
  MAX_SEGMENTS, progressValue, CLICK_THRESHOLD, GESTURE_THRESHOLD, classifyGesture, whoWaits, remainderSummary, enterSends, bodyMode, disconnectionsTitle, reconnectState, reconnectPaintKey, newQuestionsToNotify, forYouParts, questionSignature, threadSignature, compareKeys, cardAction, ageMinute, RESTARTS, forYouBadgeCount, pendingInviteView, gatewayProposalView, forYouThreadWorking, forYouThreadBackgroundJob, forYouThreadTakesPart, unapprovedRepositoryView, unapprovedRepositoriesTitle, unapprovedRepositoriesHero,
} from './for-you-sections-pure.js';
