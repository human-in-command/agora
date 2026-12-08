/*
 * Agora v2 — refs-pure.js: clickable references to Agora objects in agent text.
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
 * viewer's visibility rules on each target's owning thread. Anything unknown,
 * inaccessible, or whose declared thread does not match the target's actual thread
 * stays plain text: no link, no title leak, no existence leak.
 */

/** The kinds a reference can name. A card is the message that carries it. */
export const KINDS = ['thread', 'msg', 'doc', 'card'];

const EXPLICIT = /\[\[(thread|msg|doc|card):(\d{1,12})(?:\/(\d{1,12}))?(?:\|([^\][\n]{1,80}))?\]\]/gi;

// Plain forms. Not preceded by a word character or one of `#/@.-` (so `agora#79`,
// `PR #77`, `x.msg 3` and URLs are left alone), not followed by a word character
// (`msg 12abc`), by `/` or `%` (`thread 1/2`) nor by a unit or "of" (`msg 5 min`,
// `message 2 of 3`). The `#` is captured: `message` and `doc` need it (`error message 404`
// is not a reference), `thread` needs it under three digits (`thread 4005` is one).
const PLAIN = /(?<![\w#/@.\-])(?:(msg|message|fil|thread)(?:\s+(#?)|(#))|(doc)\s?(#))(\d{1,12})(?![\w/%])(?!\s*(?:min|mins|minutes?|h|hr|hours?|s|sec|secs|seconds?|ms|of|on|out)\b)/gi;

const PLAIN_KIND = { msg: 'msg', message: 'msg', fil: 'thread', thread: 'thread', doc: 'doc' };

/** Creates an empty in-memory store of server-resolved references. */
export function createRefsStore() {
  return { threads: new Map(), messages: new Map(), documents: new Map() };
}

/** Merges a server response's `refs` object into `store`. */
export function mergeRefs(store, incoming) {
  if (!store || !incoming || typeof incoming !== 'object') return store;
  for (const bucket of ['threads', 'messages', 'documents']) {
    const src = incoming[bucket];
    const dst = store[bucket];
    if (!src || !dst) continue;
    const entries = src instanceof Map ? src.entries() : Object.entries(src);
    for (const [k, v] of entries) {
      if (v && typeof v === 'object') dst.set(String(k), v);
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
  if (kind === 'doc') return `/threads/${threadId}/doc/d${id}`;
  return `/threads/${threadId}#m${id}`;
}

/** The API read that resolves `kind`/`id` to its thread (access-checked server-side). */
export function resolvePath(kind, id) {
  return kind === 'doc' ? `/api/v3/ui/documents/${id}` : `/api/v3/ui/messages/${id}/thread`;
}

/**
 * Resolves a parsed reference against `store`. Returns `{ kind, id, threadId, path, label, title }`
 * when the target is present and (if thread-scoped) its thread matches; otherwise `null`.
 */
export function resolveRef(ref, store, now = new Date()) {
  if (!ref || !store) return null;
  const customLabel = ref.customLabel ? String(ref.customLabel).trim() : '';

  if (ref.kind === 'thread') {
    const entry = lookupEntry(store.threads, ref.id);
    if (!entry || !entry.title) return null;
    const title = String(entry.title).trim();
    if (!title) return null;
    return {
      kind: 'thread',
      id: ref.id,
      threadId: ref.id,
      path: `/threads/${ref.id}`,
      label: customLabel || truncateRef(title, 60),
      title,
    };
  }

  if (ref.kind === 'doc') {
    const entry = lookupEntry(store.documents, ref.id);
    const tid = entry ? Number(entry.thread_id) : 0;
    if (!entry || !entry.title || !(tid > 0)) return null;
    if (ref.threadId != null && tid !== ref.threadId) return null;
    const docTitle = String(entry.title).trim();
    if (!docTitle) return null;
    const threadTitle = String(entry.thread_title || '').trim();
    const fullTitle = threadTitle ? `${threadTitle} · ${docTitle}` : docTitle;
    const defaultLabel = threadTitle
      ? `${truncateRef(threadTitle, 36)} · ${truncateRef(docTitle, 44)}`
      : truncateRef(docTitle, 60);
    return {
      kind: 'doc',
      id: ref.id,
      threadId: tid,
      path: resolvedPath('doc', ref.id, tid),
      label: customLabel || defaultLabel,
      title: fullTitle,
    };
  }

  if (ref.kind === 'msg' || ref.kind === 'card') {
    const entry = lookupEntry(store.messages, ref.id);
    const tid = entry ? Number(entry.thread_id) : 0;
    if (!entry || !(tid > 0)) return null;
    if (ref.threadId != null && tid !== ref.threadId) return null;
    const threadTitle = String(entry.thread_title || '').trim();
    const author = String(entry.author || '').trim();
    const time = formatRefTime(entry.created_at, now);
    const marker = [author, time].filter(Boolean).join(', ') || `#${ref.id}`;
    const fullTitle = [threadTitle, marker].filter(Boolean).join(' · ');
    const threadPart = threadTitle ? truncateRef(threadTitle, 40) : '';
    const defaultLabel = [threadPart, marker].filter(Boolean).join(' · ');
    return {
      kind: ref.kind,
      id: ref.id,
      threadId: tid,
      path: resolvedPath('msg', ref.id, tid),
      label: customLabel || defaultLabel,
      title: fullTitle,
    };
  }

  return null;
}

/**
 * Splits one line of text into `{ text }` and `{ text, ref: { kind, id, threadId, path, title } }`
 * segments, in order. Only references resolved in `store` (and matching their declared thread
 * when thread-scoped) become links; everything else stays plain text unchanged.
 */
export function splitRefs(input, store = null, now = new Date()) {
  const s = String(input || '');
  if (!store) return [{ text: s }];
  const hits = [];

  for (const m of s.matchAll(EXPLICIT)) {
    const kind = m[1].toLowerCase();
    const first = Number(m[2]);
    const hasSecond = m[3] != null;
    const second = hasSecond ? Number(m[3]) : null;
    if (kind === 'thread' && hasSecond) continue;
    const threadId = hasSecond ? first : null;
    const id = hasSecond ? second : first;
    if (id < 1 || (threadId != null && threadId < 1)) continue;
    const customLabel = m[4] ? m[4].trim() : '';
    hits.push({ at: m.index, end: m.index + m[0].length, kind, id, threadId, customLabel });
  }

  for (const m of s.matchAll(PLAIN)) {
    const at = m.index, end = at + m[0].length;
    if (hits.some((x) => at < x.end && end > x.at)) continue;
    const word = (m[1] || m[4]).toLowerCase();
    const hash = Boolean(m[2] || m[3] || m[5]);
    if (!hash && (word === 'message' || (word === 'thread' && m[6].length < 3))) continue;
    const id = Number(m[6]);
    if (id < 1) continue;
    hits.push({ at, end, kind: PLAIN_KIND[word], id, threadId: null, customLabel: '' });
  }

  hits.sort((a, b) => a.at - b.at);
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
