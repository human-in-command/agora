// The Agora PWA icons: the PNG files in icons/ come from icons/constellation.svg, the single
// source. Rendered by headless Playwright (already installed for the acceptance runs, no
// added dependency); deterministic, can be rerun at will, and the PNG files are committed.
//
//     node generate-icons.js
//
// - 192, 512 and favicon-32 "any": the rounded tile as drawn;
// - 180 (apple-touch-icon) and 512 "maskable": FULL background, with no corners or border.
//   iOS and the Android launcher cut their own shape (a transparent corner would turn black
//   on iOS). The drawing already fits in the safe zone (a circle of 80% of the side, checked
//   by test_icone_525.py).
const { chromium } = require(process.env.PLAYWRIGHT_PATH || 'playwright');
const fs = require('fs');
const path = require('path');

const ICONS = path.join(__dirname, 'icons');
const source = fs.readFileSync(path.join(ICONS, 'constellation.svg'), 'utf8');
// Full background: no more rounded corners, no more border (it follows the corners).
const full = source
  .replace(/rx="116"/g, 'rx="0"')
  .replace(/\s*<rect x="3" y="3"[^>]*\/>/, '');

const OUTPUTS = [
  ['icon-180.png', 180, full],
  ['icon-192.png', 192, source],
  ['icon-512.png', 512, source],
  ['icon-512-maskable.png', 512, full],
  ['favicon-32.png', 32, source],
];

(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  for (const [name, side, svg] of OUTPUTS) {
    await p.setViewportSize({ width: side, height: side });
    await p.setContent(`<body style="margin:0;background:transparent">${
      svg.replace('<svg ', `<svg width="${side}" height="${side}" style="display:block" `)}</body>`);
    await p.locator('svg').screenshot({ path: path.join(ICONS, name), omitBackground: true });
  }
  await b.close();
  console.log(`icônes posées dans ${ICONS}`);
})();
