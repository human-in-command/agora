/*
 * Agora v2 — refs-pure.js: clickable references to Agora objects in agent text.
 * Pure logic, tested by tests/front/refs.test.mjs: neither DOM nor network.
 *
 * Two forms are recognized in running text:
 *  - the explicit syntax `[[thread:635]]`, `[[msg:150705]]`, `[[doc:12]]`, `[[card:150910]]`,
 *    with an optional label: `[[msg:150705|the launch message]]`;
 *  - the plain forms agents already write: `msg 5913`, `message #5913`, `fil 635`,
 *    `thread #635`, `doc #12` (a document needs its `#`).
 *
 * A well-formed reference is ALWAYS a link: rendering never asks the server whether the
 * object exists or whether the viewer may see it (no call per displayed reference, and no
 * existence leak). Access is checked on click, on the target page, which answers the same
 * "not found or inaccessible" in both cases (see `followRef` in app.js).
 */

/** The kinds a reference can name. A card is the message that carries it. */
export const KINDS = ['thread', 'msg', 'doc', 'card'];

const EXPLICIT = /\[\[(thread|msg|doc|card):(\d{1,12})(?:\|([^\][\n]{1,80}))?\]\]/gi;

// Plain forms. Not preceded by a word character or one of `#/@.-` (so `agora#79`,
// `PR #77`, `x.msg 3` and URLs are left alone), not followed by a word character
// (`msg 12abc`), by `/` or `%` (`thread 1/2`) nor by a unit or "of" (`msg 5 min`,
// `message 2 of 3`). The `#` is captured: `message` and `doc` need it (`error message 404`
// is not a reference), `thread` needs it under three digits (`thread 4005` is one).
const PLAIN = /(?<![\w#/@.\-])(?:(msg|message|fil|thread)(?:\s+(#?)|(#))|(doc)\s?(#))(\d{1,12})(?![\w/%])(?!\s*(?:min|mins|minutes?|h|hr|hours?|s|sec|secs|seconds?|ms|of|on|out)\b)/gi;

const PLAIN_KIND = { msg: 'msg', message: 'msg', fil: 'thread', thread: 'thread', doc: 'doc' };

/**
 * The in-app path a reference leads to. Threads have a real screen path; the others go
 * through `/go/<kind>/<id>`, a resolver screen that looks the object up on click and
 * redirects (a card is its message: `card` resolves like `msg`).
 */
export function refPath(kind, id) {
  const k = String(kind).toLowerCase();
  if (k === 'thread') return `/threads/${id}`;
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
 * Splits one line of text into `{ text }` and `{ text, ref: { kind, id, path } }` segments,
 * in order, losslessly: joining every `text` gives back the input, except an explicit
 * `[[kind:id|label]]`, which shows its label (or `kind id`). Id 0 is not a reference.
 */
export function splitRefs(input) {
  const s = String(input || '');
  const hits = [];
  for (const m of s.matchAll(EXPLICIT)) {
    const kind = m[1].toLowerCase();
    const label = m[3] ? m[3].trim() : '';
    hits.push({ at: m.index, end: m.index + m[0].length, kind, id: Number(m[2]),
      text: label || `${kind} ${m[2]}` });
  }
  for (const m of s.matchAll(PLAIN)) {
    const at = m.index, end = at + m[0].length;
    if (hits.some((x) => at < x.end && end > x.at)) continue;
    const word = (m[1] || m[4]).toLowerCase();
    const hash = Boolean(m[2] || m[3] || m[5]);
    if (!hash && (word === 'message' || (word === 'thread' && m[6].length < 3))) continue;
    hits.push({ at, end, kind: PLAIN_KIND[word], id: Number(m[6]), text: m[0] });
  }
  hits.sort((a, b) => a.at - b.at);
  const out = [];
  let last = 0;
  for (const x of hits) {
    if (x.id < 1) continue;
    if (x.at > last) out.push({ text: s.slice(last, x.at) });
    out.push({ text: x.text, ref: { kind: x.kind, id: x.id, path: refPath(x.kind, x.id) } });
    last = x.end;
  }
  if (last < s.length) out.push({ text: s.slice(last) });
  return out.length ? out : [{ text: s }];
}
