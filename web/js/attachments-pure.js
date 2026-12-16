// @ts-check
/*
 * Odea v2 — attachments-pure.js: the attachments of a thread. What the interface checks before
 * sending (type announced by the browser, size), the name of a pasted capture, the readable
 * size, the rendering of an attachment and its routes. The server remains the judge: it
 * reads the type from the content (domain/attachments.py). The ZIP archive, which an Office file
 * also is; Odea never opens it. No imports, neither DOM nor network: testable by node alone
 * (tests/front/pieces.test.mjs).
 *
 * The line of the carrier message intended for agents ("1 attachment: … — `odea piece F
 * P`", domain/attachments.texte_porteur) is read here, so as not to show it to the human; the
 * screen says "image" or "file".
 *
 * Any file can be attached. What the server does not recognize from the content becomes a
 * generic file (`application/octet-stream`): a "file" card, always downloaded, without
 * preview.
 */

/** The type of a file the server does not recognize. */
import { tn, tp } from './i18n-pure.js';
import { formatSize, parisParts } from './formats-pure.js';
export const GENERIC = 'application/octet-stream';

/** The recognized types, and their extension (the first one is the one set). */
export const TYPES = {
  'image/png': ['png'],
  'image/jpeg': ['jpg', 'jpeg'],
  'image/gif': ['gif'],
  'image/webp': ['webp'],
  'application/pdf': ['pdf'],
  'application/zip': ['zip'],
  // Video, played in the thread (inline player, nothing starts by itself). A QuickTime .mov
  // and an .m4v are MP4s.
  'video/mp4': ['mp4', 'm4v', 'mov'],
  'video/webm': ['webm'],
  // Audio, likewise (OGG carries Opus; M4A is an MP4 with an AAC brand, an .m4b audiobook is
  // one).
  'audio/mpeg': ['mp3'],
  'audio/wav': ['wav'],
  'audio/mp4': ['m4a', 'm4b'],
  'audio/ogg': ['ogg', 'oga', 'opus'],
  'audio/flac': ['flac'],
  // Text, recognized from its bytes by the server: it keeps its name as is (.md, .py,
  // .patch… already speak for themselves).
  'text/plain': [],
};
/**
 * An Office file is a ZIP archive: it is attached as an archive, under its name
 * (domain/attachments.EXTENSIONS_OFFICE).
 */
const OFFICE = ['docx', 'docm', 'dotx', 'dotm', 'xlsx', 'xlsm', 'xlsb', 'xltx', 'xltm', 'pptx', 'pptm',
  'potx', 'potm', 'ppsx', 'ppsm', 'odt', 'ods', 'odp', 'odg'];
/**
 * The types a browser announces for a ZIP archive or an Office file (the server decides from
 * the content).
 */
const ZIP_ADVERTISED = new Set(['application/zip', 'application/x-zip-compressed',
  'application/x-zip']);
const OFFICE_ADVERTISED = /^application\/vnd\.(openxmlformats-officedocument\.|oasis\.opendocument\.|ms-(word|excel|powerpoint)\.[a-z.]*macroenabled\.)/i;
function advertisedArchive(type) { return ZIP_ADVERTISED.has(type) || OFFICE_ADVERTISED.test(type); }
/**
 * The `accept` attribute of the file selector: empty, any file is offered.
 */
export const ACCEPT = '';
/** The cap of an attachment (pieces.taille_max of odea.yaml, 100 MB). */
export const SIZE_MAX = 100 * 1024 * 1024;
const SHORT_KEY = {
  'application/zip': 'pieces.type_zip',
  'video/mp4': 'pieces.type_mp4', 'video/webm': 'pieces.type_webm',
  'audio/mpeg': 'pieces.type_mp3', 'audio/wav': 'pieces.type_wav', 'audio/mp4': 'pieces.type_m4a',
  'audio/ogg': 'pieces.type_ogg', 'audio/flac': 'pieces.type_flac',
  'text/plain': 'pieces.type_text', [GENERIC]: 'pieces.type_file',
};
const SHORT = { 'image/png': 'PNG', 'image/jpeg': 'JPEG', 'image/gif': 'GIF',
  'image/webp': 'WebP', 'application/pdf': 'PDF' };

/** The type in a short word ("vidéo MP4", "PDF"), as is if unknown. */
export function brief(type) {
  if (SHORT_KEY[type]) return tp(SHORT_KEY[type]);
  return SHORT[type] || type;
}

/**
 * The announcements and extensions of a video the server recognizes (QuickTime `qt` is an
 * MP4; an .mkv is not).
 */
const VIDEO_ADVERTISED = new Set(['video/mp4', 'video/webm', 'video/quicktime']);
const EXT_VIDEO = /\.(mp4|m4v|mov|webm)$/i;

/**
 * The announcements and extensions of an audio the server recognizes. The announcement
 * promises nothing: an ADTS .aac is not re-read by the server, it remains a generic file.
 */
const AUDIO_ADVERTISED = new Set(['audio/mpeg', 'audio/mp3', 'audio/wav', 'audio/x-wav',
  'audio/wave', 'audio/mp4', 'audio/x-m4a', 'audio/aac', 'audio/ogg', 'application/ogg',
  'audio/flac', 'audio/x-flac']);
const EXT_AUDIO = /\.(mp3|wav|m4a|m4b|oga|ogg|opus|flac)$/i;

/**
 * The announcements and extensions of a text the server recognizes from its bytes (UTF-8
 * without control characters).
 */
const TEXT_ADVERTISED = new Set(['text/plain', 'text/markdown', 'text/html', 'text/css',
  'text/javascript', 'application/javascript', 'application/json', 'application/x-sh',
  'application/xml', 'text/x-diff', 'text/x-python']);
const EXT_TEXT = new RegExp('\\.(md|markdown|txt|text|log|patch|diff|csv|tsv|json|ya?ml|toml'
  + '|ini|cfg|conf|js|mjs|cjs|ts|py|pyw|sh|bash|zsh|go|rs|java|rb|php|c|h|cpp|hpp|cs|swift|kt'
  + '|sql|css|scss|html?|xml|svg|vue|svelte|env|gitignore|dockerfile|makefile|lock)$', 'i');

/**
 * A `.md` (or `.markdown`): the name chooses a RENDERING (the safe engine of messages),
 * never a type: the server read it from the bytes, and the fallback rendering (escaped text)
 * is just as safe.
 */
export function isMarkdown(name) {
  return /\.(md|markdown)$/i.test(name || '');
}

/** 240 Ko, 1,5 Mo, 512 o (FR) or 240 KB, 1.5 MB, 512 B (EN), base 1024. */
export function readableSize(n) {
  return formatSize(n);
}

/** The help text of the add button and the drop zone. */
export const HELP_ADD = `Tout fichier, ${readableSize(SIZE_MAX)} au plus : `
  + 'images, PDF, vidéo et audio se montrent, le texte se lit, le reste se télécharge';
export function addHelp() {
  return tp('pieces.add_help', { max: readableSize(SIZE_MAX) });
}

/**
 * null if the file can leave, otherwise the reason and what to do. Any type leaves (the
 * server reads it from the content); only emptiness and the cap are said before sending.
 */
export function refusalBeforeSend(f) {
  const name = (f && f.name) || tp('pieces.this_file');
  if (!f || !f.size) return tp('pieces.err_empty', { nom: name });
  if (f.size > SIZE_MAX) {
    return tp('pieces.err_too_big', { nom: name, taille: readableSize(f.size), max: readableSize(SIZE_MAX) });
  }
  return null;
}

function two(n) { return String(n).padStart(2, '0'); }

/**
 * The name of a pasted capture: the clipboard one is often called "image.png" (or nothing),
 * so it becomes capture-YYYY-MM-DD-HHMMSS.<ext>, in Paris time; a pasted file with a real
 * name keeps it.
 */
export function pasteName(f, date) {
  const name = (f && f.name) || '';
  if (name && !/^image\.(png|jpe?g|gif|webp)$/i.test(name)) return name;
  const ext = (TYPES[f && f.type] || ['png'])[0];
  const shares = parisParts(date);
  return `capture-${shares.year}-${shares.month}-${shares.day}-` +
    `${two(shares.hour)}${shares.minute}${shares.second}.${ext}`;
}

/**
 * 'image' (preview), 'pdf', 'archive', 'video' (inline player), 'audio' (likewise), 'texte'
 * (read escaped) or 'fichier' (generic: download only), or null (a type the server does not
 * render).
 */
export function rendered(attachment) {
  if (attachment && attachment.type === GENERIC) return 'fichier';
  if (!attachment || !TYPES[attachment.type]) return null;
  if (attachment.type === 'application/pdf') return 'pdf';
  if (attachment.type === 'application/zip') return 'archive';
  if (attachment.type.startsWith('video/')) return 'video';
  if (attachment.type.startsWith('audio/')) return 'audio';
  if (attachment.type === 'text/plain') return 'texte';
  return 'image';
}

/**
 * Does the attachment have a preview to request from the server? Never a generic file, nor
 * audio nor text (the server derives nothing from them, they play or read in the thread).
 * Video does have one (its dimensions and server thumbnail frame the thumbnail and player).
 */
export function hasPreview(attachment) {
  return !!attachment && !!TYPES[attachment.type] && !attachment.type.startsWith('audio/')
    && attachment.type !== 'text/plain';
}

/**
 * What a file pending sending shows: 'image' (thumbnail), 'pdf', 'archive' (ZIP or Office,
 * by the announced type or, failing that, the extension), 'video' (MP4 or WebM) and 'audio'
 * (MP3, M4A…), likewise: the server decides from the bytes; or 'fichier' (type unknown to
 * the browser: the server will decide).
 */
export function fileKind(f) {
  const type = (f && f.type) || '';
  if (type === 'application/pdf') return 'pdf';
  if (type.startsWith('image/') && TYPES[type]) return 'image';
  if (advertisedVideo(type)) return 'video';
  if (advertisedAudio(type)) return 'audio';
  if (advertisedText(type)) return 'texte';
  if (advertisedArchive(type)) return 'archive';
  const name = (f && f.name) || '';
  const ext = (/\.([a-z0-9]+)$/i.exec(name) || [])[1];
  if (!type && ext) {
    const e = ext.toLowerCase();
    if (e === 'zip' || OFFICE.includes(e)) return 'archive';
    if (EXT_VIDEO.test(name)) return 'video';
    if (EXT_AUDIO.test(name)) return 'audio';
    if (EXT_TEXT.test(name)) return 'texte';
  }
  return 'fichier';
}

/**
 * Does an announcement (or an extension without announcement) say a video the server
 * recognizes? An .mkv announced `video/x-matroska` is not one.
 */
export function advertisedVideo(type) {
  return VIDEO_ADVERTISED.has(type);
}

/** Same for audio (an `audio/…` announcement of the browser). */
export function advertisedAudio(type) {
  return AUDIO_ADVERTISED.has(type);
}

/** Same for text (a `text/…` or json announcement of the browser). */
export function advertisedText(type) {
  return TEXT_ADVERTISED.has(type);
}

/** "rapport.pdf · 2 Ko · PDF". */
export function label(attachment) {
  return `${attachment.name} · ${readableSize(attachment.size)} · ${brief(attachment.type)}`;
}

/** The line of an archived attachment in its message. */
export function archivedLabel(attachment) {
  return attachment && attachment.name ? tp('pieces.archived_named', { nom: attachment.name }) : tp('pieces.archived');
}

/**
 * `display`: `inline` or `large`, for this send; absent, the sender's default
 * (or an older server).
 */
export function depositPath(tid, name, displayMode) {
  const choice = displayMode === 'inline' || displayMode === 'large' ? `&display=${displayMode}` : '';
  return `/api/v3/ui/threads/${tid}/attachments?name=${encodeURIComponent(name)}${choice}`;
}

export function attachmentPath(tid, id) {
  return `/api/v3/threads/${tid}/attachments/${id}`;
}

/**
 * The read token of a media attachment (the interface requests it, the `<video>` or
 * `<audio>` tag carries it in its URL, since it cannot carry the `X-Agora-Interface`
 * header).
 */
export function tokenPath(tid, id) {
  return `/api/v3/threads/${tid}/attachments/${id}/token`;
}

// -- previews: what the server reads from an attachment, and its thumbnails ----------------

export function previewPath(tid, id) {
  return `/api/v3/threads/${tid}/attachments/${id}/preview`;
}

/** The thumbnail `taille` (s, m, l); `page`: that of a PDF (1 by default). */
export function thumbnailPath(tid, id, size, page) {
  return `/api/v3/threads/${tid}/attachments/${id}/thumbnail?size=${size}${page > 1 ? `&page=${page}` : ''}`;
}

/**
 * The preview shows: ready, with what its kind needs. Otherwise (a server without previews,
 * "unavailable", an Office file): the former sheet.
 */
export function showablePreview(a) {
  if (!a || a.state !== 'ready') return false;
  if (a.pdf) return a.pdf.pages > 0;
  if (a.zip) return !a.zip.office && Array.isArray(a.zip.list);
  return !!a.image;
}

/** "1 page", "6 pages". */
export function pagesLabel(n) {
  return tn('pieces.pages', n);
}

/**
 * The files of an archive (folders do not count); truncated list: the announced number of
 * entries.
 */
export function fileCount(zip) {
  if (!zip) return 0;
  const l = zip.list || [];
  return zip.truncated ? Math.max(zip.entries || 0, l.length) : l.filter((x) => !x.directory).length;
}

/** "14 fichiers · 312 Ko": the archive in one line (the size is that of the archive). */
export function zipSummary(zip, size) {
  const n = fileCount(zip);
  const t = typeof size === 'number' ? readableSize(size) : null;
  const account = zip && zip.truncated
    ? tn('pieces.zip_more', n)
    : tn('pieces.files', n);
  return [account, t].filter(Boolean).join(' · ');
}

/**
 * The list of an archive arranged for the eye: a group per first-level folder (`{ nom:
 * 'salon/', fichiers, n }`), root files after (`{ nom, taille, chiffre, suspect }`), in
 * archive order. The path of a filed file is said from its folder.
 */
export function zipTree(list) {
  const groups = new Map();
  const root = [];
  for (const x of list || []) {
    const name = String(x.name || '');
    const i = name.indexOf('/');
    const f = { nom: name, taille: x.size || 0, chiffre: !!x.encrypted, suspect: !!x.suspect_path };
    if (i < 0 || i === name.length - 1) {
      if (x.directory || i === name.length - 1) {
        if (!groups.has(name)) groups.set(name, { nom: name, fichiers: [] });
        continue;
      }
      root.push(f);
      continue;
    }
    const d = name.slice(0, i + 1);
    if (!groups.has(d)) groups.set(d, { nom: d, fichiers: [] });
    if (!x.directory) groups.get(d).fichiers.push({ ...f, nom: name.slice(i + 1) });
  }
  const out = [...groups.values()].map((g) => ({ ...g, n: g.fichiers.length }));
  return { dossiers: out, racine: root };
}

/** "8 fichiers", "1 fichier", "vide". */
export function filesLabel(n) {
  return n ? tn('pieces.files', n) : tp('pieces.empty');
}

/** What an archive line flags: encrypted, suspicious path. */
export function entryMarks(f) {
  return [f.chiffre ? tp('pieces.encrypted') : null, f.suspect ? tp('pieces.suspicious_path') : null].filter(Boolean);
}

/** How many files of a folder show before "… N others". */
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
