# Styles: CSS Tokens and Themes

Where a style goes and which colors are allowed. Token reference: [themes](../docs/reference/themes.md).

- **All colors in CSS variables** in `web/odea.css` (growth-frozen at 2452 lines; do not append
  screen rules there).
- **New styles**: `web/css/<screen>.css`, ≤ **500 lines** each, linked from `index.html` after
  `odea.css` (link order is cascade order).
- **WCAG AA**: every token passes `tests/front/theme.test.mjs` (contrast ≥ 4.5:1, light and dark,
  color-blind safe, gold reserved for the human).
- **No hardcoded colors** outside token blocks; no `backdrop-filter` on text surfaces; every
  text surface ends on an opaque token layer.
