import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  crc32, extractPngChunk, injectPngChunk, smoothPoints,
  sketchName, normalizeScene, touchObject,
} from '../../sentinel_agora/v2/static/js/sketch-pure.js';
import { singleAttachment, carrierSummary, noCarrierText } from '../../sentinel_agora/v2/static/js/attachments-pure.js';

function pngMinimal() {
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
  const ihdrData = Buffer.alloc(13);
  ihdrData.writeUInt32BE(16, 0);
  ihdrData.writeUInt32BE(16, 4);
  ihdrData[8] = 8;
  ihdrData[9] = 6;
  return new Uint8Array(Buffer.concat([
    Buffer.from(sig),
    chunk('IHDR', ihdrData),
    chunk('IDAT', [0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01]),
    chunk('IEND', []),
  ]));
}

describe('sketch-pure (chunk PNG bi-couche, lissage et gomme par objet)', () => {
  it('injecte et relit sans perte la scène UTF-8 dans un chunk PNG iTXt', () => {
    const base = pngMinimal();
    assert.equal(extractPngChunk(base), null);

    const scene = normalizeScene([960, 540], [
      { t: 'boite', ton: 'violet', x: 120.4, y: 80.2, w: 220.7, h: 95.1, texte: 'Pioche à droite (×24)' },
      { t: 'fleche', ton: 'vert', x1: 341, y1: 128, x2: 510, y2: 128 },
      { t: 'trait', ton: 'blanc', pts: [[10, 10], [10.4, 10.2], [45, 62]] },
    ]);

    const enrichi = injectPngChunk(base, scene);
    assert.ok(enrichi.length > base.length);
    const relu = extractPngChunk(enrichi);
    assert.deepEqual(relu, scene);

    // A re-edit replaces the former chunk without stacking two
    const scene2 = normalizeScene([960, 540], [{ t: 'texte', ton: 'corail', x: 50, y: 60, texte: 'Corrigé' }]);
    const reEnrichi = injectPngChunk(enrichi, scene2);
    assert.deepEqual(extractPngChunk(reEnrichi), scene2);
  });

  it('lisse les micro-tremblements de souris et détecte le clic de gomme par objet', () => {
    const pts = smoothPoints([[10, 10], [10.5, 10.3], [11, 10.4], [30, 25], [30.2, 25.1], [60, 40]]);
    assert.deepEqual(pts, [[10, 10], [30, 25], [60, 40]]);

    const boite = { t: 'boite', x: 100, y: 100, w: 200, h: 100, texte: 'Menu' };
    assert.equal(touchObject(boite, 100, 150, 8), true);   // left edge
    assert.equal(touchObject(boite, 200, 150, 8), true);   // central label
    assert.equal(touchObject(boite, 130, 130, 5), false);  // inner void far from the text
    assert.equal(touchObject(boite, 40, 40, 8), false);    // outside

    const fleche = { t: 'fleche', x1: 50, y1: 80, x2: 250, y2: 80 };
    assert.equal(touchObject(fleche, 150, 84, 8), true);
    assert.equal(touchObject(fleche, 150, 120, 8), false);

    assert.match(sketchName(new Date('2026-11-22T08:45:12Z')), /^croquis-2026-11-22-\d{6}\.png$/);
  });

  it('masque les lignes [croquis] pour Clara dans l’UI tout en gardant pieceSeule', () => {
    const contenu = [
      '1 pièce jointe : croquis-2026-11-22-094512.png (34 Ko, image/png) — `agora piece 2517 2215`',
      '  [croquis] Toile 960×540 — 1 cadre, 1 flèche :',
      '  [croquis] • Cadre violet « Pioche » [bas-droite, 70%..90% × 65%..88%]',
    ].join('\n');

    assert.equal(noCarrierText(contenu), '');
    assert.equal(carrierSummary(contenu), 'Image : croquis-2026-11-22-094512.png (34 Ko)');
    assert.equal(singleAttachment({
      kind: 'message',
      content: contenu,
      affichage: 'ligne',
      attachment: { id: 2215, nom: 'croquis-2026-11-22-094512.png', type: 'image/png', taille: 34816 },
    }), true);
  });
});
