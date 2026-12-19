# Web Engineering: Zero-Bundler, *-pure.js, CSS Tokens & Architecture Tests

How the `web/` front end is built, where logic lives, and the CI guardrails that keep it lean.
System design is in [docs/architecture.md](../reference/architecture.md) (§1.2); theme tokens in
[docs/themes.md](../reference/themes.md). The principles are in [axioms.md](axioms.md).
This guide does not repeat them.

## Zero-Bundler Architecture

- **Native ES modules**: `web/js/*.js` served directly; no bundler, no `node_modules`, no build step.
- **Entry point**: `<script type="module" src="/static/js/app.js">` in `web/index.html`.
  `web/js/theme-boot.js` is the one classic script: it runs synchronously in `<head>` before
  first render to set theme attributes. It is the only `web/js/*.js` loaded by `index.html`
  besides the module entry point; every other file must be imported by another module.
- **Service Worker** (`web/pwa/sw.js`): caches the static shell (page, `odea.css`, `css/*.css`,
  `js/*.js`) via a closed `MODULES` array. **Parity rule**: `MODULES` === exact set of
  `web/js/*.js` (0 missing, 0 ghost, 0 dups). Adding a module means adding it in both places.
- **CSS links**: `web/index.html` lists every `<link href="/static/css/...">` after `odea.css`;
  the set must match `web/css/*.css` exactly (0 orphan sheet, 0 broken link, 0 dups).
- **Imports**: only relative specifiers (`./`, `../`, `/static/`); no bare npm specifier; every
  literal specifier must resolve to an existing file. Template-literal dynamic imports are for
  vendored libraries only (`readers-shared.js` loads the frozen PDF reader) and carry no specifier.
- **No dead module**: every `web/js/*.js` is referenced by `index.html` (entry point,
  `theme-boot.js`) or imported by another `web/js/*.js`.

All of the above is guarded by `tests/front/architecture.test.mjs` (zero dependency, `node:test`).

## Pure-Logic vs DOM Boundary (`*-pure.js`)

- **Non-trivial UI calculations** (sorting, filtering, layout, formatting, 3D math, WCAG tokens)
  go in `web/js/*-pure.js` — **zero DOM, zero browser globals**, unit-testable in milliseconds.
- **DOM modules** (any other `web/js/*.js`) only render and wire events; they import their pure
  counterpart and contain no calculation worth testing.
- **Guardrail**: after stripping comments (`//`, block comments) and string literals (single,
  double, backtick including interpolations), **zero access** to browser globals (`document.`,
  `window.`, `localStorage.`, `sessionStorage.`, `navigator.`, `HTMLElement`,
  `MutationObserver`, `ResizeObserver`, `IntersectionObserver`) in any `*-pure.js`. A data
  property spelled alike (e.g. `overview.window.threads`) is not the browser global.
- **Imports from `*-pure.js`**: only `*-pure.js` modules, plus the frozen allow-list
  `['./outils.js', './plan-metering.js', './api-prices.js']` — the single source of truth (SSOT)
  for shared helpers.

## JSDoc Typecheck

- `*-pure.js`: `tests/front/tsconfig.check.json`, ES2022 lib only (no DOM), zero errors, `// @ts-check` on line 1.
- Display modules (every other `web/js/*.js`): `tests/front/tsconfig.screens.json`, DOM lib. Errors are being
  driven to zero: `python3 tools/screens_typecheck.py check` compares each file with its ceiling in
  its own line 1 (`// typecheck-ceiling: N`, absent = 0). A file over its ceiling fails; a file under it
  fails too until its ceiling is lowered in the same change. Never raise a ceiling, never use `@ts-nocheck`.
  Fix with JSDoc annotations or casts only; a real defect goes in a separate PR.

## Generated API Types

- `tests/front/types/api.generated.d.ts` is written from the Go response types by
  `cd server && go run ./cmd/odea-webcontract`: one interface per Go type a route writes, and `Routes`,
  the response of each JSON route keyed by its Go pattern. Never edit it by hand: CI runs
  `go run ./cmd/odea-webcontract -check` and fails when the file differs from the Go types.
- A screen names the route it reads on its `api()` call: `/** @type {Reply<'GET /api/v3/ui/usage'>} */`,
  with a `Reply` typedef importing the generated file. `tests/front/web-contract.test.mjs` checks that
  the named route is the one the call reads. A response kept in a module variable carries the type of its
  route too: `/** @type {Reply<'GET /api/v3/ui/usage'> | null} */ let usage = null;`.
- Mapping: a pointer, slice or map may encode as `null` (`T | null`, `T[] | null`); `omitempty` and
  `omitzero` make the key optional; `time.Time` is a `string`; a named string type with constants is the
  union of its values; an interface with an unexported method is the union of the package types that
  implement it; `any`, `map[string]any` and `json.RawMessage` are `Untyped`. A type with its own
  `MarshalJSON` declares its shape with a `WebContractType() string` method returning a constant,
  otherwise the generator fails.
- The `Untyped` count has a descending ceiling in `tests/front/types/api-untyped-ceiling.json`: type the
  Go response, regenerate, and lower the ceiling in the same change.
- `server/api/openapi.v3.yaml` stays written by hand (descriptions, parameters). CI runs
  `go run ./cmd/odea-webcontract -openapi api/openapi.v3.yaml`: it compares the routes in both directions, then the
  fields, requiredness and nullability of the single type each route writes. Today's differences are frozen in
  `server/api/openapi-differences.txt`, and the routes the program cannot type (they answer a file, a stream or a
  redirect) in `server/api/untypable-routes.txt`. A new difference or a new untypable route fails; so does a listed
  line that no longer exists (delete it). The lists only shrink.
- The hand-written types of `tests/front/types/api.d.ts` give way to the generated ones, screen by screen.

## SSOT Shared Helpers

- `web/js/outils.js` (shared utilities), `web/js/plan-metering.js` (plan metering),
  `web/js/api-prices.js` (model prices): the only non-`*-pure.js` modules a `*-pure.js` may import.
- `web/js/account-quota-pure.js`: single source of truth for account/quota rules (see #561).
- All i18n tokens in `web/js/i18n-pure.js`; UI/date formatting in `web/js/formats-pure.js`.
  Never copy a helper into a screen module — import the SSOT module.

## CSS Tokens & Theme Discipline

- **All colors in CSS variables** in `web/odea.css` (growth-frozen at 2452 lines; do not append
  screen rules there).
- **New styles**: `web/css/<screen>.css`, ≤ **500 lines** each, linked from `index.html` after
  `odea.css` (link order is cascade order).
- **WCAG AA**: every token passes `tests/front/theme.test.mjs` (contrast ≥ 4.5:1, light and dark,
  color-blind safe, gold reserved for the human).
- **No hardcoded colors** outside token blocks; no `backdrop-filter` on text surfaces; every
  text surface ends on an opaque token layer.

## Refresh Without Losing Focus/Filters + `odea:lang` + Pagination

- Polling/SSE refresh (`app.js`) reuses DOM nodes: scroll, focus, open menus and active filters
  survive a refresh. Never rebuild a subtree the user is interacting with.
- Language changes emit the `odea:lang` event; pure formatters in `formats-pure.js` re-render
  affected nodes without a full reload.
- Pagination cursors and screen filters are preserved across refresh (screen-scoped storage keys).

## HTML / XSS Hygiene

- No inline event handlers (`on*=`), no inline `style=` in `index.html`; the CSP allows no inline
  script either. Wire everything from modules.
- `.innerHTML` / `.outerHTML` / `.insertAdjacentHTML` may never exceed (after stripping comments
  and strings) `web/js/messages.js`: 2 — 0 allowed everywhere else.
  Shrinking passes; prefer `textContent` and explicit DOM nodes.

## Size Ratchet Guardrails (`tests/front/architecture.test.mjs`)

- **New JS module** at most **600 lines** (`web/js/i18n-pure.js`, the bilingual catalogue, is exempt).
- **New CSS sheet** at most **500 lines**; `web/odea.css` at most 2452 lines (growth-frozen).
- **Pre-existing over-cap files** may count **at most** their frozen count in the sorted tables
  (currently 12 JS files > 600 excluding `i18n-pure.js`; 0 CSS sheets > 500).
  Shrinking below the frozen count passes CI as-is; growing past it fails.
- Line counts use `split(/\r?\n/)` semantics matching Python `splitlines()` — no off-by-one on
  the final newline.
- **Lowering a cap**: refactor the file to at or below the new threshold (extract a
  `*-pure.js`, split the sheet), then lower its entry in the frozen table in the same PR.
  Raising a frozen entry is never the fix: split the file instead.

## Checklist Before PR

- [ ] `MODULES` in `sw.js` matches `web/js/*.js` exactly; every module referenced
- [ ] `<link>` list in `index.html` matches `web/css/*.css` exactly
- [ ] All imports relative and resolvable; no bare specifier; no dead module
- [ ] `*-pure.js` imports only `*-pure.js` or the 3 allow-listed modules; zero browser globals after strip
- [ ] No `on*=` or `style=` in `index.html`; innerHTML-family counts unchanged
- [ ] Every file counts at most its cap (600/500) or its frozen count; shrinking passes, growing fails
- [ ] `node --check tests/front/architecture.test.mjs` passes
- [ ] `git diff --check` clean; `python3 tools/leak_gate.py check` passes
