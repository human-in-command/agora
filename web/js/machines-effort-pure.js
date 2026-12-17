// @ts-check
/*
 * Odea v2 — machines-effort-pure.js: the effort (reasoning) field of a spawn: its shape and length, the field of an offer (select or free field) and what the launch body carries. It reads nothing: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

// -- the effort at spawn
// ---------------------------------------------------------------------
//
// The effort (reasoning) level is chosen in the "Role and brief" column, like the model.
// What the offer carries (GET /v3/ui/launch): `efforts`, the closed list of levels
// (claude-code: `claude --effort`), or null when the tool takes any well-formed level
// (zcode: a free field), or [] when it takes none at spawn (cursor: no field), and
// `default_effort`, Odea's default for the tool (set in odea.yaml), which
// prefills. A server that says nothing keeps the former form (no field).
// Tests: tests/front/effort-lancement-95.test.mjs.

/** The shape of a level, the server's (`RE_RAISONNEMENT` of the domain). */
export const EFFORT_SHAPE = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,39}$/;

/** The length of the free field, that of the body the server accepts. */
export const EFFORT_MAX = 40;

/**
 * The effort field of an offer: `{genre: 'liste', options, defaut}` (a select), `{genre:
 * 'libre', defaut}` (a prefilled text field) or null (no field for this tool). `defaut`: the
 * preset value: Odea's default if allowed, else '' (the tool's default).
 */
export function effortField(offer) {
  const o = offer || {};
  const raw = typeof o.default_effort === 'string' ? o.default_effort.trim() : '';
  const allowed = (v) => typeof v === 'string' && EFFORT_SHAPE.test(v);
  const fallback = allowed(raw) ? raw : '';
  if (Array.isArray(o.efforts)) {
    const options = o.efforts.filter(allowed);
    if (!options.length) return null;
    return { genre: 'liste', options, defaut: options.includes(fallback) ? fallback : '' };
  }
  if (o.efforts === null) return { genre: 'libre', defaut: fallback };
  return null;
}

/**
 * What the body of POST …/launch carries: `{reasoning: v}` as soon as a value is set
 * (chosen or prefilled); nothing otherwise, and the server then applies Odea's default,
 * else the tool's. A malformed value goes as is: the server refuses it (422), the chip shows
 * it; the front end does not guess.
 */
export function bodyEffort(value) {
  const v = typeof value === 'string' ? value.trim().slice(0, EFFORT_MAX) : '';
  return v ? { reasoning: v } : {};
}
