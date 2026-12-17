// @ts-check
/*
 * Odea v2 — attachments-carrier-pure.js: the agents' line of a carrier message
 * ("1 attachment: …") read and grouped: what the human sees instead ("image", "file"),
 * the merge of consecutive carrier messages, and the grouping of a folder's files.
 * Pure: no DOM, no network — testable by node alone.
 */

import { tn, tp } from './i18n-pure.js';
import { formatSize, parisParts } from './formats-pure.js';

import { GENERIC, rendered } from './attachments-types-pure.js';

export const SEEN_FILES = 6;

// -- the agents' line of a carrier message
// ----------------------------------------------------

// "1 pièce jointe : <name> ([archive ZIP, ]<size>, <type>) — `odea piece <thread>
// <attachment>`" (legacy FR) or "1 attachment: <name> (<size>, <type>)[ — `odea piece T P`]" (EN).
const CARRIER = /^(?:1 pièce jointe :|1 attachment:) (.+) \((?:(?:archive ZIP|ZIP archive), )?([^()]+?), ([^,()\s]+)\) — `odea piece (\d+) (\d+)`$/;
const CARRIER_EN = /^1 attachment:\s+(.+?)\s+\((?:ZIP archive, )?([^()]+?),\s*([^,()\s]+)\)(?:\s+—\s+`(?:odea|agora) (?:piece|attachment) (\d+) (\d+)`)?$/;
// The same, cut by the limit of an excerpt (For You, 200 characters).
const CARRIER_CUT = /^(?:1 pièce jointe :|1 attachment:)\s+(.+?)\s+\((?:(?:archive ZIP|ZIP archive), )?([^()]+?),\s*([^,()\s]+)\)(?:\s+— .*)?$/;

/**
 * The agents' line as read: `{nom, taille, type, fil, piece}`, or null if the text is not
 * this line.
 */
export function readCarrier(text) {
  const s = String(text || '').trim();
  const m = CARRIER.exec(s);
  if (m) return { nom: m[1], taille: m[2], type: m[3], fil: Number(m[4]), piece: Number(m[5]) };
  const en = CARRIER_EN.exec(s);
  if (en) return { nom: en[1], taille: en[2], type: en[3], fil: en[4] ? Number(en[4]) : 0, piece: en[5] ? Number(en[5]) : 0 };
  return null;
}

/**
 * Spatial line added under the announcement of a PNG sketch for agents
 * (`domain/sketch.py`), hidden on the interface side.
 */
export function isAgentSketchLine(line) {
  return /^  \[croquis\] /.test(String(line || ''));
}

/**
 * The text of a carrier message without the agents' line: empty when it is the whole message
 * (name, size and "Download" are already on the attachment); text added around it stays.
 */
export function noCarrierText(text) {
  return String(text || '')
    .split('\n')
    .filter((l) => !readCarrier(l) && !isAgentSketchLine(l))
    .join('\n')
    .trim();
}

// -- an attachment on one line in the thread
// ------------------------------------------------
//
// The user wanted a message to be clickable to open it, and nothing more otherwise. By
// default an attachment fits on one line ("1 image: capture.png"); `affichage: "grand"`
// (server v67, on the message or the attachment) keeps the former preview.

/**
 * `grand` or `ligne`; absent, null or unknown (older message, server without v67): `ligne`.
 */
export function displayOf(m) {
  const a = (m && m.display) || (m && m.attachment && m.attachment.display);
  return a === 'large' ? 'large' : 'inline';
}

/**
 * The kind of an attachment for its line: image, pdf, archive (ZIP, Office), video, audio or
 * fichier (generic, or a type unknown to the interface).
 */
export function lineKind(attachment) {
  return rendered(attachment) || 'fichier';
}

export function lineHead(attachments) {
  const l = attachments || [];
  const kinds = new Set(l.map(lineKind));
  const g = kinds.size === 1 ? [...kinds][0] : 'fichier';
  return tn(`pieces.word_${g}`, l.length);
}

/** "1 image : capture.png", "3 images : a.png, b.png, c.png". */
export function lineLabel(attachments) {
  return `${lineHead(attachments)} : ${(attachments || []).map((p) => p.name).join(', ')}`;
}

/**
 * A message that only carries an attachment shown on a line: no text around it (the agents'
 * line does not count), no reply, summary, viewed document, measure, request or secret; live
 * attachment, neither hidden nor erased. Only it can be grouped with its neighbors.
 */
export function singleAttachment(m) {
  return !!m && m.kind === 'message' && !!m.attachment && !m.attachment.archived && !m.deleted && !m.hidden
    && !m.secret && !m.reply_to && !m.summary && !m.viewed_doc && !m.request
    && !(m.evidence && m.evidence.length) && displayOf(m) === 'inline' && !noCarrierText(m.content);
}

/**
 * A legacy carrier message with no text of its own whose attachment(s) already belong to a
 * deck block (`in_deck` or `deck_id`): hidden in the thread view to avoid duplicate bubbles
 * alongside the deck's file-addition pill.
 */
export function isDeckCarrierBubble(m) {
  if (!m || m.kind !== 'message') return false;
  if (m.deleted || m.hidden || m.secret || m.reply_to || m.summary || m.viewed_doc
    || m.request || (m.evidence && m.evidence.length)) return false;
  const list = Array.isArray(m.attachments) && m.attachments.length
    ? m.attachments
    : (m.attachment ? [m.attachment] : []);
  if (!list.length) return false;
  if (!list.every((a) => !!(a && (a.in_deck || a.deck_id != null)))) return false;
  return !noCarrierText(m.content);
}

/** The gap beyond which two attachments of the same author are no longer grouped. */
export const GROUP_GAP_MS = 10 * 60 * 1000;

/** Window within which a human carrier message merges into the following text message. */
export const CARRIER_MERGE_WINDOW_MS = 90 * 1000;

function authorKey(m) {
  const a = (m && m.author) || {};
  return `${a.handle || ''}#${a.session_code || a.session_id || ''}`;
}

/**
 * Normalizes a file entry from either `m.files` (`{id, name, content_type, size_bytes, archived}`)
 * or legacy `m.attachment` (`{id, name, type, size, archived}`).
 */
export function normalizeMessageFile(f) {
  if (!f || f.id == null) return null;
  return {
    id: f.id,
    name: f.name || '',
    type: f.content_type || f.type || GENERIC,
    size: typeof f.size_bytes === 'number' ? f.size_bytes : (typeof f.size === 'number' ? f.size : 0),
    archived: !!f.archived,
    in_deck: !!f.in_deck,
    deck_id: f.deck_id != null ? f.deck_id : null,
  };
}

/**
 * Returns the normalized list of files carried by `m` (from `_mergedFiles`, `m.files`,
 * `m.attachments`, or `m.attachment`), deduplicated by attachment ID.
 */
export function messageFiles(m) {
  if (!m) return [];
  const raw = [];
  if (Array.isArray(m._mergedFiles) && m._mergedFiles.length) raw.push(...m._mergedFiles);
  if (Array.isArray(m.files) && m.files.length) raw.push(...m.files);
  else if (Array.isArray(m.attachments) && m.attachments.length) raw.push(...m.attachments);
  else if (m.attachment) raw.push(m.attachment);
  const seen = new Set();
  const out = [];
  for (const item of raw) {
    const f = normalizeMessageFile(item);
    if (!f || seen.has(f.id)) continue;
    seen.add(f.id);
    out.push(f);
  }
  return out;
}

/** Whether `m` was authored by a human participant. */
export function isHumanAuthor(m) {
  const t = m && m.author && (m.author.agent_type || m.author.type);
  return t === 'human' || t === 'operator';
}

/**
 * Whether `m` is a carrier message (either flagged `carrier: true` by the server,
 * or a legacy attachment-only message with no human text of its own).
 */
export function isCarrierMessage(m) {
  if (!m || m.kind !== 'message') return false;
  if (m.deleted || m.hidden || m.secret || m.reply_to || m.summary || m.viewed_doc
    || m.request || (m.evidence && m.evidence.length)) return false;
  if (m.carrier === true) return messageFiles(m).length > 0;
  const files = messageFiles(m);
  if (!files.length) return false;
  return !noCarrierText(m.content);
}

/**
 * Whether a non-deck human carrier message can be merged into `nextMsg` (a text message
 * from the same author posted within `windowMs`, 90 seconds by default).
 */
export function canMergeCarrierIntoText(carrier, nextMsg, windowMs = CARRIER_MERGE_WINDOW_MS) {
  if (!isCarrierMessage(carrier) || isDeckCarrierBubble(carrier)) return false;
  if (!isHumanAuthor(carrier)) return false;
  if (!nextMsg || nextMsg.kind !== 'message' || isCarrierMessage(nextMsg)) return false;
  if (nextMsg.deleted || nextMsg.hidden || nextMsg.secret) return false;
  if (!noCarrierText(nextMsg.content)) return false;
  if (authorKey(carrier) !== authorKey(nextMsg)) return false;
  if (typeof carrier.id === 'number' && typeof nextMsg.id === 'number' && !(nextMsg.id > carrier.id)) {
    return false;
  }
  const t1 = Date.parse(carrier.created_at);
  const t2 = Date.parse(nextMsg.created_at);
  if (Number.isNaN(t1) || Number.isNaN(t2)) return false;
  const gap = t2 - t1;
  return gap >= 0 && gap <= windowMs;
}

/**
 * Render-time grouping pass over visible thread messages:
 * - If one or more consecutive non-deck human carrier messages are followed within
 *   `windowMs` (90 s) by a text message from the same author, attaches their files onto
 *   a shallow clone of that text message (`_mergedFiles`) so it renders as one bubble.
 * - Otherwise keeps the carrier message as-is so the renderer displays it as a compact
 *   1-line centered system capsule instead of a full chat bubble.
 */
export function groupHumanCarriers(items, windowMs = CARRIER_MERGE_WINDOW_MS) {
  const list = Array.isArray(items) ? items : [];
  const out = [];
  let i = 0;
  while (i < list.length) {
    const m = list[i];
    if (isCarrierMessage(m) && !isDeckCarrierBubble(m) && isHumanAuthor(m)) {
      const batch = [m];
      let j = i + 1;
      while (j < list.length && isCarrierMessage(list[j]) && !isDeckCarrierBubble(list[j])
        && isHumanAuthor(list[j]) && authorKey(list[j]) === authorKey(m)) {
        const gap = Date.parse(list[j].created_at) - Date.parse(batch[batch.length - 1].created_at);
        if (!(gap >= 0 && gap <= windowMs)) break;
        batch.push(list[j]);
        j += 1;
      }
      const nextMsg = j < list.length ? list[j] : null;
      if (nextMsg && canMergeCarrierIntoText(batch[batch.length - 1], nextMsg, windowMs)) {
        const mergedFiles = [];
        for (const c of batch) mergedFiles.push(...messageFiles(c));
        mergedFiles.push(...messageFiles(nextMsg));
        out.push({
          ...nextMsg,
          _mergedFiles: mergedFiles,
          _mergedCarrierIds: batch.map((c) => c.id),
        });
        i = j + 1;
        continue;
      }
      for (const c of batch) out.push(c);
      i = j;
      continue;
    }
    out.push(m);
    i += 1;
  }
  return out;
}

/**
 * Whether `m` should render as a compact 1-line centered file capsule (standalone carrier
 * message that was not merged into a following text message).
 */
export function isStandaloneCarrier(m) {
  return isCarrierMessage(m) && !isDeckCarrierBubble(m);
}

/**
 * Does `b` follow `a` on the same line: two lone attachments, same author (same session),
 * `b` after `a` by less than GROUP_GAP_MS.
 */
export function continuationOf(a, b) {
  if (!singleAttachment(a) || !singleAttachment(b) || authorKey(a) !== authorKey(b) || !(b.id > a.id)) return false;
  const gap = Date.parse(b.created_at) - Date.parse(a.created_at);
  return gap >= 0 && gap <= GROUP_GAP_MS;
}

/**
 * The preference read (GET /api/v3/ui/me/display): `ligne` or `grand`; null if the response
 * does not say.
 */
export function readDisplay(r) {
  const a = r && r.display;
  return a === 'inline' || a === 'large' ? a : null;
}

/**
 * "Image : maquette.png (277 Ko)", "Vidéo : clip.mp4 (3,2 Mo)", "Audio : voix.mp3 (491 Ko)",
 * "Texte : notes.md (27 Ko)", "Fichier : devis.zip (2 Ko)": the agents' line said to the
 * human (a message preview); null if the text does not start with it. A command cut by the
 * limit of an excerpt does not prevent reading the name.
 */
export function carrierSummary(text) {
  const m = CARRIER_CUT.exec(String(text || '').trim().split('\n')[0]);
  if (!m) return null;
  const kind = /^image\//.test(m[3]) ? tp('pieces.kind_image') : /^video\//.test(m[3]) ? tp('pieces.kind_video')
    : /^audio\//.test(m[3]) ? tp('pieces.kind_audio') : m[3] === 'text/plain' ? tp('pieces.kind_text') : tp('pieces.kind_file');
  return tp('pieces.carrier_summary', { genre: kind, nom: m[1], taille: m[2] });
}

// -- waiting in a thread's composer -------------------------------------------------------

/**
 * The attachments waiting in the composer of a thread, for the life of the page: one list per
 * thread, shared by identity. A composer rebuilt (the human goes to another thread and comes
 * back, the sheet redraws) finds what was waiting, like the text draft — which, it, goes
 * further and survives a reload in storage; a File does not go there, and a capture is
 * bulky, so the wait stops at the page.
 */
export function pendingAttachments() {
  const perThread = new Map();
  return {
    /**
     * The waiting list of `tid`, created empty: the array itself, so that every composer of
     * the thread (add, withdraw, send) mutates the same list.
     */
    of(tid) {
      let waiting = perThread.get(tid);
      if (!waiting) { waiting = []; perThread.set(tid, waiting); }
      return waiting;
    },
  };
}
