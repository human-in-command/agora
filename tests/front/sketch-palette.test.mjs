// Theme-independent sketch colors and enriched palette/shapes/stroke options.

import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  TONES, STROKE_WIDTHS, toneColor, strokeWidthPx,
  normalizeScene, touchObject, containedInBox,
  crc32, injectPngChunk, extractPngChunk,
} from '../../web/js/sketch-pure.js';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const sketchCss = fs.readFileSync(path.join(root, 'web/css/sketch.css'), 'utf8');
const sketchJs = fs.readFileSync(path.join(root, 'web/js/sketch.js'), 'utf8');

function minimalPng() {
  const sig = [137, 80, 78, 71, 13, 10, 26, 10];
  const chunk = (type, data) => {
    const t = Buffer.from(type, 'ascii');
    const d = Buffer.from(data);
    const len = Buffer.alloc(4);
    len.writeUInt32BE(d.length, 0);
    const crcBuf = Buffer.alloc(4);
    crcBuf.writeUInt32BE(crc32(Buffer.concat([t, d])), 0);
    return Buffer.concat([len, t, d, crcBuf]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(8, 0);
  ihdr.writeUInt32BE(8, 4);
  ihdr[8] = 8;
  ihdr[9] = 6;
  return new Uint8Array(Buffer.concat([
    Buffer.from(sig),
    chunk('IHDR', ihdr),
    chunk('IDAT', [0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01]),
    chunk('IEND', []),
  ]));
}

describe('sketch theme-independent colors and enriched options', () => {
  it('uses fixed hex colors for swatches and strokes, never theme CSS tokens', () => {
    assert.ok(TONES.length >= 10, 'palette should offer at least 10 preset colors');
    for (const t of TONES) {
      assert.match(t.css, /^#[0-9a-f]{6}$/i, `tone ${t.id} must be a fixed hex color`);
      assert.equal(toneColor(t.id), t.css);
    }
    assert.equal(toneColor('#22CC88'), '#22cc88');
    assert.equal(toneColor('unknown'), TONES[0].css);

    assert.doesNotMatch(sketchCss, /\.crq-ton-\w+\s*\{[^}]*var\(--/);
    assert.match(sketchJs, /b\.style\.backgroundColor\s*=\s*t\.css/);
  });

  it('supports stroke widths, dashed style, and new shapes (ellipse, line, highlighter)', () => {
    assert.equal(STROKE_WIDTHS.length, 3);
    assert.ok(strokeWidthPx('f') < strokeWidthPx('m'));
    assert.ok(strokeWidthPx('m') < strokeWidthPx('e'));

    const scene = normalizeScene([1080, 380], [
      { t: 'ellipse', ton: 'bleu', x: 100.2, y: 50.6, w: 120.4, h: 80.1, ep: 'e', pointille: true, texte: 'Node' },
      { t: 'ligne', ton: '#33aaff', x1: 10.3, y1: 20.8, x2: 200.1, y2: 20.2, ep: 'f', pointille: true },
      { t: 'surligneur', ton: 'jaune', ep: 'e', pts: [[10, 10], [50, 10], [90, 12]] },
    ]);

    assert.equal(scene.objets[0].t, 'ellipse');
    assert.equal(scene.objets[0].ep, 'e');
    assert.equal(scene.objets[0].pointille, true);
    assert.equal(scene.objets[1].t, 'ligne');
    assert.equal(scene.objets[1].ton, '#33aaff');
    assert.equal(scene.objets[2].t, 'surligneur');

    const roundTrip = extractPngChunk(injectPngChunk(minimalPng(), scene));
    assert.deepEqual(roundTrip, scene);
  });

  it('detects hits and containment for ellipse, line, and highlighter', () => {
    const ellipse = { t: 'ellipse', x: 100, y: 100, w: 200, h: 100, texte: 'Core' };
    assert.equal(touchObject(ellipse, 200, 100, 8), true);   // top perimeter
    assert.equal(touchObject(ellipse, 200, 150, 8), true);   // center label
    assert.equal(touchObject(ellipse, 105, 105, 4), false);  // outside corner of bounding box
    assert.equal(containedInBox(ellipse, 200, 150), true);
    assert.equal(containedInBox(ellipse, 102, 102), false);

    const line = { t: 'ligne', x1: 20, y1: 40, x2: 220, y2: 40 };
    assert.equal(touchObject(line, 120, 44, 8), true);
    assert.equal(touchObject(line, 120, 70, 8), false);

    const hl = { t: 'surligneur', pts: [[10, 100], [100, 100]] };
    assert.equal(touchObject(hl, 50, 112, 8), true);
    assert.equal(touchObject(hl, 50, 140, 8), false);
  });
});
