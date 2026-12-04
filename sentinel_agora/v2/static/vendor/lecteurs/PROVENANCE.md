# Lecteurs universels de pièces jointes — provenance (AGORA-314)

Vendangés localement le 23/11/2026 depuis le registre officiel npm (sans aucun
appel CDN au rendu, servis en liste fermée sous `/static/vendor/lecteurs/…` par
`sentinel_agora/v2/routes/ui/statique.py`, cache d'une semaine comme KaTeX et
Mermaid, chargés paresseusement uniquement à l'ouverture d'un fichier).

## Paquets embarqués

1. **PDF.js** (`pdfjs-dist` **5.6.205**) — licence **Apache-2.0** (Mozilla Foundation)
   - `pdf.min.mjs` (moteur principal ESM autonome)
   - `pdf.worker.min.mjs` (worker dédié même origine `'self'`, exécuté avec `isEvalSupported: false` pour respecter `script-src 'self'`)
2. **Mammoth** (`mammoth` **1.13.0**) — licence **BSD-2-Clause** (Michael Williamson)
   - `mammoth.browser.min.js` (conversion `.docx` → HTML sémantique, assaini côté Agora avant insertion DOM)
3. **SheetJS Community Edition** (`xlsx` **0.18.5**) — licence **Apache-2.0** (SheetJS LLC)
   - `xlsx.full.min.js` (lecture `.xlsx`, `.xlsm`, `.xlsb`, `.xls`, `.ods`, `.csv`, `.tsv`, `.numbers`)
4. **JSZip** (`jszip` **3.10.2**) — licence **MIT** (Stuart Knightley)
   - `jszip.min.js` (lecture en mémoire des présentations `.pptx`, documents OpenDocument `.odt`/`.odp`, livres `.epub` et archives `.zip`)
5. **Highlight.js** (`@highlightjs/cdn-assets` **11.12.0**) — licence **BSD-3-Clause** (Ivan Sagalaev / Highlight.js contributors)
   - `highlight.min.js` (coloration syntaxique multi-langages sans feuille externe, habillée par les jetons Halo dans `static/css/lecteurs.css`)

## Empreintes `sha256sum`

```
8ab71eb09c51f501e5e25157d9cff100e46cc29bcbfc744d0b746d451fca7f53  highlight.min.js
7f839b2d4688b845c105ebf5d2f9803075f91ea0fe72bdaac176c3a04dd3d2c1  jszip.min.js
92914a3708cfdf1e62cb553d1856a7fedab21da83d8ee82845de2f897b368cab  mammoth.browser.min.js
2221020ea508479dcc1221f36f2731656339230097c69ba1f78802832c0ad685  pdf.min.mjs
51a2fd1ea47f1a9b0814e65e0c336c739c54957795ee774e8f93cb81e8028dd1  pdf.worker.min.mjs
c9506197caf809a075b6dee1da0d36fb19da7158ffe8a88e7b0c96c5d8623c99  xlsx.full.min.js
```
