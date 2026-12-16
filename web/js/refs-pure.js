// @ts-check
/*
 * Odea v2 — refs-pure.js: clickable references to Odea objects in agent text.
 * Pure logic, tested by tests/front/refs.test.mjs: neither DOM nor network.
 *
 * Two forms are recognized in running text:
 *  - the explicit full-address syntax `[[thread:635]]`, `[[msg:635/150705]]`,
 *    `[[doc:635/12]]`, `[[card:635/150910]]`, with an optional label
 *    (`[[msg:635/150705|the launch message]]`), plus the legacy bare explicit
 *    forms (`[[msg:150705]]`, `[[doc:12]]`, `[[card:150910]]`) for history;
 *  - the plain forms agents already write: `msg 5913`, `message #5913`, `fil 635`,
 *    `thread #635`, `thread 4005`, `doc #12` (a document needs its `#`).
 *
 * Resolution is server-enriched in one batched query per response, applying the
 * viewer's visibility rules on each target's owning thread:
 *  - resolved and matching its declared thread -> link with title/author/time;
 *  - thread-mismatched, or checked by the server and not returned -> plain text
 *    (no link, no title leak, no existence leak);
 *  - not yet checked by the server (screens that do not receive `refs`, such as
 *    handoff notes, previews or search) -> link without title, access checked on
 *    click via `/threads/N` or `/go/<kind>/N`.
 */

import { tp } from './i18n-pure.js';

/** The kinds a reference can name. A card is the message that carries it. */
export const KINDS = ['thread', 'msg', 'doc', 'card'];

const EXPLICIT = /\[\[(thread|msg|doc|card):(\d{1,12})(?:\/(\d{1,12}))?(?:\|([^\][\n]{1,80}))?\]\]/gi;
const EXPLICIT_SOLE = /^\[\[(thread|msg|doc|card):(\d{1,12})(?:\/(\d{1,12}))?(?:\|([^\][\n]{1,80}))?\]\]$/i;

// Plain forms. Not preceded by a word character or one of `#/@.-` (so `agora#79`,
// `PR #77`, `x.msg 3` and URLs are left alone), not followed by a word character
// (`msg 12abc`), by `/` or `%` (`thread 1/2`) nor by a unit or "of" (`msg 5 min`,
// `message 2 of 3`). The `#` is captured: `message` and `doc` need it (`error message 404`
// is not a reference), `thread` needs it under three digits (`thread 4005` is one).
const PLAIN = /(?<![\w#/@.\-])(?:(msg|message|fil|thread)(?:\s+(#?)|(#))|(doc)\s?(#))(\d{1,12})(?![\w/%])(?!\s*(?:min|mins|minutes?|h|hr|hours?|s|sec|secs|seconds?|ms|of|on|out)\b)/gi;

const PLAIN_KIND = { msg: 'msg', message: 'msg', fil: 'thread', thread: 'thread', doc: 'doc' };

function bucketFor(kind) {
  if (kind === 'thread') return 'threads';
  if (kind === 'doc') return 'documents';
  return 'messages';
}

function parseExplicitMatch(m) {
  const kind = m[1].toLowerCase();
  const first = Number(m[2]);
  const hasSecond = m[3] != null;
  const second = hasSecond ? Number(m[3]) : null;
  if (kind === 'thread' && hasSecond) return null;
  const threadId = hasSecond ? first : null;
  const id = hasSecond ? second : first;
  if (id < 1 || (threadId != null && threadId < 1)) return null;
  const customLabel = m[4] ? m[4].trim() : '';
  const fallbackLabel = customLabel || (threadId != null ? `${kind} ${threadId}/${id}` : `${kind} ${id}`);
  return { at: m.index, end: m.index + m[0].length, kind, id, threadId, customLabel, fallbackLabel };
}

function parseRefHits(s) {
  const hits = [];
  for (const m of s.matchAll(EXPLICIT)) {
    const hit = parseExplicitMatch(m);
    if (hit) hits.push(hit);
  }

  for (const m of s.matchAll(PLAIN)) {
    const at = m.index, end = at + m[0].length;
    if (hits.some((x) => at < x.end && end > x.at)) continue;
    const word = (m[1] || m[4]).toLowerCase();
    const hash = Boolean(m[2] || m[3] || m[5]);
    if (!hash && (word === 'message' || (word === 'thread' && m[6].length < 3))) continue;
    const id = Number(m[6]);
    if (id < 1) continue;
    hits.push({ at, end, kind: PLAIN_KIND[word], id, threadId: null, customLabel: '', fallbackLabel: m[0] });
  }

  hits.sort((a, b) => a.at - b.at);
  return hits;
}

/** Creates an empty in-memory store of server-resolved references and checked IDs. */
export function createRefsStore() {
  return {
    threads: new Map(),
    messages: new Map(),
    documents: new Map(),
    decks: new Map(),
    checked: { threads: new Set(), messages: new Set(), documents: new Set() },
  };
}

/**
 * Merges a server response's `refs` object into `store`. When `checkedTexts` is passed,
 * every candidate reference ID in those texts is recorded as server-checked so any ID
 * omitted by the server (unknown or inaccessible) renders as plain text.
 */
export function mergeRefs(store, incoming, checkedTexts = []) {
  if (!store) return store;
  if (incoming && typeof incoming === 'object') {
    for (const bucket of ['threads', 'messages', 'documents', 'decks']) {
      const src = incoming[bucket];
      const dst = store[bucket];
      if (!src || !dst) continue;
      const entries = src instanceof Map ? src.entries() : Object.entries(src);
      for (const [k, v] of entries) {
        if (v && typeof v === 'object') dst.set(String(k), v);
      }
    }
  }
  if (store.checked && Array.isArray(checkedTexts)) {
    for (const raw of checkedTexts) {
      if (typeof raw !== 'string' || !raw) continue;
      for (const hit of parseRefHits(raw)) {
        const set = store.checked[bucketFor(hit.kind)];
        if (set) set.add(String(hit.id));
      }
    }
  }
  return store;
}

function lookupEntry(bucket, id) {
  if (!bucket) return null;
  const key = String(id);
  if (bucket instanceof Map) return bucket.get(key) || null;
  return Object.prototype.hasOwnProperty.call(bucket, key) ? bucket[key] : null;
}

function isCheckedMissing(store, kind, id) {
  if (!store || !store.checked) return false;
  const set = store.checked[bucketFor(kind)];
  if (!set) return false;
  const key = String(id);
  return set instanceof Set ? set.has(key) : Boolean(set[key]);
}

/** Collapses whitespace and truncates a title cleanly with an ellipsis. */
export function truncateRef(str, max) {
  const s = String(str || '').replace(/\s+/g, ' ').trim();
  if (!max || s.length <= max) return s;
  return `${s.slice(0, Math.max(1, max - 1)).trimEnd()}…`;
}

/** Formats a message timestamp as `HH:MM` (same local day as `now`) or `DD/MM HH:MM`. */
export function formatRefTime(iso, now = new Date()) {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n) => String(n).padStart(2, '0');
  const hhmm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const refNow = now instanceof Date ? now : new Date(now);
  if (!Number.isNaN(refNow.getTime())
    && d.getFullYear() === refNow.getFullYear()
    && d.getMonth() === refNow.getMonth()
    && d.getDate() === refNow.getDate()) {
    return hhmm;
  }
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)} ${hhmm}`;
}

/**
 * The in-app path a reference leads to. Threads have a direct path; messages and documents
 * go directly to their thread-scoped address when `threadId` is known, or through `/go/`.
 */
export function refPath(kind, id, threadId = null) {
  const k = String(kind).toLowerCase();
  if (k === 'thread') return `/threads/${id}`;
  if (threadId && Number(threadId) > 0) return resolvedPath(k === 'card' ? 'msg' : k, id, Number(threadId));
  return `/go/${k === 'card' ? 'msg' : k}/${id}`;
}

/** The kind and id of a `/go/<kind>/<id>` path, or null. */
export function parseGoPath(filePath) {
  const m = /^\/go\/(msg|doc)\/(\d{1,12})\/?$/.exec(String(filePath || ''));
  return m ? { kind: m[1], id: Number(m[2]) } : null;
}

/** Where a resolved object lives: its thread-side address. */
export function resolvedPath(kind, id, threadId) {
  if (kind === 'legacy_doc') return `/threads/${threadId}/doc/d${id}`;
  if (kind === 'deck' || kind === 'doc') return `/threads/${threadId}/doc/t${id}`;
  return `/threads/${threadId}#m${id}`;
}

/**
 * Formats a resolved reference label prefixed with its type using the active i18n catalog.
 * Examples (FR / EN):
 *  - thread:   `fil « Titre »` / `thread “Title”`
 *  - doc:      `document « Titre » dans « Fil »` / `document “Title” in “Thread”`
 *  - msg:      `message de louis, 21:54 dans « Titre »` / `message from louis at 21:54 in “Title”`
 *  - card:     `carte de louis dans « Titre »` / `card from louis in “Title”`
 */
export function formatRefLabel(kind, { id = 0, title = '', threadTitle = '', author = '', time = '' } = {}) {
  const k = String(kind || '').toLowerCase();
  const cleanTitle = String(title || '').trim();
  const cleanThread = String(threadTitle || '').trim();
  const cleanAuthor = String(author || '').trim();
  const cleanTime = String(time || '').trim();

  if (k === 'thread') {
    return cleanTitle ? tp('ref.thread', { title: cleanTitle }) : '';
  }
  if (k === 'doc') {
    if (!cleanTitle) return '';
    return cleanThread
      ? tp('ref.doc_in_thread', { title: cleanTitle, thread: cleanThread })
      : tp('ref.doc', { title: cleanTitle });
  }
  if (k === 'card') {
    if (cleanThread) {
      return cleanAuthor
        ? tp('ref.card_author_in_thread', { author: cleanAuthor, thread: cleanThread })
        : tp('ref.card_in_thread', { id, thread: cleanThread });
    }
    return cleanAuthor
      ? tp('ref.card_author', { author: cleanAuthor })
      : tp('ref.card_id', { id });
  }
  // Message (`msg`).
  if (cleanThread) {
    if (cleanAuthor && cleanTime) return tp('ref.msg_author_time_in_thread', { author: cleanAuthor, time: cleanTime, thread: cleanThread });
    if (cleanAuthor) return tp('ref.msg_author_in_thread', { author: cleanAuthor, thread: cleanThread });
    if (cleanTime) return tp('ref.msg_time_in_thread', { time: cleanTime, thread: cleanThread });
    return tp('ref.msg_in_thread', { id, thread: cleanThread });
  }
  if (cleanAuthor && cleanTime) return tp('ref.msg_author_time', { author: cleanAuthor, time: cleanTime });
  if (cleanAuthor) return tp('ref.msg_author', { author: cleanAuthor });
  if (cleanTime) return tp('ref.msg_time', { time: cleanTime });
  return tp('ref.msg_id', { id });
}

/** The API read that resolves `kind`/`id` to its thread (access-checked server-side). */
export function resolvePath(kind, id) {
  return kind === 'doc' ? `/api/v3/ui/decks/${id}/thread` : `/api/v3/ui/messages/${id}/thread`;
}

/**
 * Resolves a parsed reference against `store`:
 *  - returns `{ kind, id, threadId, path, label, title }` when resolved in `store`;
 *  - returns `null` when thread-mismatched or server-checked and absent (stays plain text);
 *  - returns `{ kind, id, threadId: null, path, label, title: '' }` (fallback link without
 *    title, access checked on click) when never checked by the server.
 */
export function resolveRef(ref, store, now = new Date()) {
  if (!ref) return null;
  const customLabel = ref.customLabel ? String(ref.customLabel).trim() : '';

  if (store && ref.kind === 'thread') {
    const entry = lookupEntry(store.threads, ref.id);
    if (entry && entry.title) {
      const title = String(entry.title).trim();
      if (title) {
        const fullTitle = formatRefLabel('thread', { id: ref.id, title });
        const defaultLabel = formatRefLabel('thread', { id: ref.id, title: truncateRef(title, 60) });
        return {
          kind: 'thread',
          id: ref.id,
          threadId: ref.id,
          path: `/threads/${ref.id}`,
          label: customLabel || defaultLabel,
          title: fullTitle,
        };
      }
    }
  } else if (store && ref.kind === 'doc') {
    // Unified documents live in `decks` (including multi-thread attachments keyed by `T/D`);
    // legacy Markdown documents live in `documents`.
    let entry = null;
    let targetKind = 'doc';
    if (store.decks) {
      const scoped = ref.threadId != null ? lookupEntry(store.decks, `${ref.threadId}/${ref.id}`) : null;
      const bare = lookupEntry(store.decks, ref.id);
      if (scoped && Number(scoped.thread_id) === ref.threadId) {
        entry = scoped;
        targetKind = 'deck';
      } else if (bare && (ref.threadId == null || Number(bare.thread_id) === ref.threadId)) {
        entry = bare;
        targetKind = 'deck';
      }
    }
    if (!entry && store.documents) {
      const docEntry = lookupEntry(store.documents, ref.id);
      if (docEntry && (ref.threadId == null || Number(docEntry.thread_id) === ref.threadId)) {
        entry = docEntry;
        targetKind = 'legacy_doc';
      } else if (docEntry && ref.threadId != null) {
        return null;
      }
    }
    const tid = entry ? Number(entry.thread_id) : 0;
    if (entry && entry.title && tid > 0) {
      if (ref.threadId != null && tid !== ref.threadId) return null;
      const docTitle = String(entry.title).trim();
      if (docTitle) {
        const threadTitle = String(entry.thread_title || '').trim();
        const fullTitle = formatRefLabel('doc', { id: ref.id, title: docTitle, threadTitle });
        const defaultLabel = formatRefLabel('doc', {
          id: ref.id,
          title: truncateRef(docTitle, threadTitle ? 44 : 60),
          threadTitle: threadTitle ? truncateRef(threadTitle, 36) : '',
        });
        return {
          kind: 'doc',
          id: ref.id,
          threadId: tid,
          path: resolvedPath(targetKind, ref.id, tid),
          label: customLabel || defaultLabel,
          title: fullTitle,
        };
      }
    }
    // If a deck exists in store.decks for another thread (thread mismatch), do not fall back to a titleless link.
    if (ref.threadId != null && store.decks && lookupEntry(store.decks, ref.id)) return null;
  } else if (store && (ref.kind === 'msg' || ref.kind === 'card')) {
    const entry = lookupEntry(store.messages, ref.id);
    const tid = entry ? Number(entry.thread_id) : 0;
    if (entry && tid > 0) {
      if (ref.threadId != null && tid !== ref.threadId) return null;
      const threadTitle = String(entry.thread_title || '').trim();
      const author = String(entry.author || '').trim();
      const time = formatRefTime(entry.created_at, now);
      const fullTitle = formatRefLabel(ref.kind, { id: ref.id, threadTitle, author, time });
      const defaultLabel = formatRefLabel(ref.kind, {
        id: ref.id,
        threadTitle: threadTitle ? truncateRef(threadTitle, 40) : '',
        author,
        time,
      });
      return {
        kind: ref.kind,
        id: ref.id,
        threadId: tid,
        path: resolvedPath('msg', ref.id, tid),
        label: customLabel || defaultLabel,
        title: fullTitle,
      };
    }
  }

  // Asked from the server and not returned -> unknown or inaccessible -> plain text.
  if (isCheckedMissing(store, ref.kind, ref.id)) return null;

  // Never asked from the server (unenriched screen): keep clickable link without title,
  // verified on click via `/threads/N` or `/go/<kind>/N`.
  const fallbackLabel = ref.fallbackLabel || customLabel || (ref.threadId != null ? `${ref.kind} ${ref.threadId}/${ref.id}` : `${ref.kind} ${ref.id}`);
  return {
    kind: ref.kind,
    id: ref.id,
    threadId: null,
    path: refPath(ref.kind, ref.id),
    label: fallbackLabel,
    title: '',
  };
}

/**
 * Splits one line of text into `{ text }` and `{ text, ref: { kind, id, threadId, path, title } }`
 * segments, in order. Resolved references display their titles; thread-mismatched or
 * server-checked missing references stay plain text; unchecked references fall back to
 * titleless links verified on click.
 */
export function splitRefs(input, store = null, now = new Date()) {
  const s = String(input || '');
  const hits = parseRefHits(s);
  const out = [];
  let last = 0;
  for (const x of hits) {
    const resolved = resolveRef(x, store, now);
    if (!resolved) continue;
    if (x.at > last) out.push({ text: s.slice(last, x.at) });
    out.push({
      text: resolved.label,
      ref: {
        kind: resolved.kind,
        id: resolved.id,
        threadId: resolved.threadId,
        path: resolved.path,
        title: resolved.title,
      },
    });
    last = x.end;
  }
  if (last < s.length) out.push({ text: s.slice(last) });
  return out.length ? out : [{ text: s }];
}

/**
 * Resolves the content of an inline `<code>` span when it holds ONLY one valid explicit
 * Odea object link (`[[thread:…]]`, `[[msg:…]]`, `[[doc:…]]`, `[[card:…]]`, with its
 * optional label) and nothing else.
 *
 * Returns `{ text, ref: { kind, id, threadId, path, title } }` (same shape as a `splitRefs`
 * link segment) when resolved, or `null` when the span contains anything else (extra text,
 * multiple links, plain forms, issue numbers like `#416`) or when the reference cannot be
 * resolved (thread-mismatched or server-checked missing).
 */
export function resolveInlineCodeRef(content, store = null, now = new Date()) {
  const s = String(content || '');
  const m = EXPLICIT_SOLE.exec(s);
  if (!m) return null;
  const hit = parseExplicitMatch(m);
  if (!hit) return null;
  const resolved = resolveRef(hit, store, now);
  if (!resolved) return null;
  return {
    text: resolved.label,
    ref: {
      kind: resolved.kind,
      id: resolved.id,
      threadId: resolved.threadId,
      path: resolved.path,
      title: resolved.title,
    },
  };
}

/** Replaces resolved references in `input` with their readable labels (plain text, no DOM). */
export function renderRefText(input, store = null, now = new Date()) {
  return splitRefs(input, store, now).map((seg) => seg.text).join('');
}
