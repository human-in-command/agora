# Universal Attachment Readers — Provenance

Vendored locally on 2026-11-23 from the official npm registry (zero external CDN
requests at runtime; served as a closed allowlist under
`/static/vendor/lecteurs/...` by `server/internal/adapters/httpapi/static.go`,
cached for one week like KaTeX and Mermaid, and lazy-loaded only when a file is
opened).

## Bundled Packages

1. **PDF.js** (`pdfjs-dist` **5.6.205**) — **Apache-2.0** license (Mozilla Foundation)
   - `pdf.min.mjs` (standalone ESM core engine)
   - `pdf.worker.min.mjs` (same-origin `'self'` dedicated worker, executed with `isEvalSupported: false` to comply with `script-src 'self'`)
2. **Mammoth** (`mammoth` **1.13.0**) — **BSD-2-Clause** license (Michael Williamson)
   - `mammoth.browser.min.js` (`.docx` to semantic HTML conversion, sanitized by Agora before DOM insertion)
3. **SheetJS Community Edition** (`xlsx` **0.18.5**) — **Apache-2.0** license (SheetJS LLC)
   - `xlsx.full.min.js` (reads `.xlsx`, `.xlsm`, `.xlsb`, `.xls`, `.ods`, `.csv`, `.tsv`, `.numbers`)
4. **JSZip** (`jszip` **3.10.2**) — **MIT** license (Stuart Knightley)
   - `jszip.min.js` (in-memory reader for `.pptx` presentations, OpenDocument `.odt`/`.odp` files, `.epub` books, and `.zip` archives)
5. **Highlight.js** (`@highlightjs/cdn-assets` **11.12.0**) — **BSD-3-Clause** license (Ivan Sagalaev / Highlight.js contributors)
   - `highlight.min.js` (multi-language syntax highlighting without an external stylesheet, styled with Halo tokens in `web/css/readers.css`)

## SHA-256 Checksums (`sha256sum`)

```
8ab71eb09c51f501e5e25157d9cff100e46cc29bcbfc744d0b746d451fca7f53  highlight.min.js
7f839b2d4688b845c105ebf5d2f9803075f91ea0fe72bdaac176c3a04dd3d2c1  jszip.min.js
92914a3708cfdf1e62cb553d1856a7fedab21da83d8ee82845de2f897b368cab  mammoth.browser.min.js
2221020ea508479dcc1221f36f2731656339230097c69ba1f78802832c0ad685  pdf.min.mjs
51a2fd1ea47f1a9b0814e65e0c336c739c54957795ee774e8f93cb81e8028dd1  pdf.worker.min.mjs
c9506197caf809a075b6dee1da0d36fb19da7158ffe8a88e7b0c96c5d8623c99  xlsx.full.min.js
```
