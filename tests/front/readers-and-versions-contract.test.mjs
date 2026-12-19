// Contract tests for rich attachment reader detection/rendering and block version payloads.
// Runs with Node's built-in test runner without DOM or network.

import { deckScreenSource } from './decks-screen-source.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';

const staticDir = new URL('../../web/js/', import.meta.url);
const readersPure = await import(fileURLToPath(new URL('readers-pure.js', staticDir)));
const readersSrc = fs.readFileSync(new URL('readers.js', staticDir), 'utf8');
const decksScreenSrc = deckScreenSource()   // the screen and the factories cut out of it;
const decksMarginSrc = fs.readFileSync(new URL('decks-margin.js', staticDir), 'utf8');

test('detectAttachmentReader accepts canonical v3 name/size fields across all rich formats', () => {
  const cases = [
    [{ name: 'spec.pdf', type: 'application/pdf', size: 1200 }, 'pdf'],
    [{ name: 'report.docx', type: 'application/zip', size: 4200 }, 'docx'],
    [{ name: 'slides.pptx', type: 'application/zip', size: 8400 }, 'pptx'],
    [{ name: 'budget.xlsx', type: 'application/zip', size: 3100 }, 'tableur'],
    [{ name: 'export.csv', type: 'text/plain', size: 512 }, 'tableur'],
    [{ name: 'notes.odt', type: 'application/zip', size: 2200 }, 'odf'],
    [{ name: 'deck.odp', type: 'application/zip', size: 2800 }, 'odf'],
    [{ name: 'book.epub', type: 'application/zip', size: 9500 }, 'epub'],
    [{ name: 'diagram.svg', type: 'text/plain', size: 900 }, 'svg'],
    [{ name: 'config.json', type: 'text/plain', size: 400 }, 'json'],
    [{ name: 'change.diff', type: 'text/plain', size: 300 }, 'diff'],
    [{ name: 'README.md', type: 'text/plain', size: 600 }, 'markdown'],
    [{ name: 'main.go', type: 'text/plain', size: 700 }, 'code'],
    [{ name: 'archive.zip', content_type: 'application/zip', size_bytes: 1500 }, 'zip'],
  ];
  for (const [att, expectedMode] of cases) {
    const info = readersPure.detectAttachmentReader(att);
    assert.ok(info, `expected reader for ${att.name}`);
    assert.equal(info.mode, expectedMode, `wrong reader mode for ${att.name}`);
  }
  assert.equal(readersPure.detectAttachmentReader({ name: 'photo.png', type: 'image/png', size: 100 }), null);
});

test('readers.js uses canonical name/size fields with legacy fallback and no bare attachment.nom/taille', () => {
  assert.match(readersSrc, /attachment\.name \|\| attachment\.nom/);
  assert.match(readersSrc, /attachment\.size \?\? attachment\.size_bytes \?\? attachment\.taille/);
  assert.equal(/\battachment\.nom\b/.test(readersSrc.replace(/attachment\.name \|\| attachment\.nom/g, '')), false);
  assert.equal(/\battachment\.taille\b/.test(readersSrc.replace(/attachment\.size \?\? attachment\.size_bytes \?\? attachment\.taille/g, '')), false);
});

test('decks-screen.js and decks-margin.js read versions/items and attachment/piece_id', () => {
  assert.match(decksScreenSrc, /r\.versions \|\| r\.items/);
  assert.match(decksScreenSrc, /v\.attachment != null \|\| v\.piece_id != null/);
  assert.match(decksMarginSrc, /r\.versions \|\| r\.items/);
});
