import { deckScreenSource } from './decks-screen-source.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  drafts,
  mergeBlockRemark,
  mergeBlockUpdate,
  replaceBlock,
} from '../../web/js/decks-pure.js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..', '..');
const screenSrc = deckScreenSource()   // the screen and the factories cut out of it;
const marginSrc = fs.readFileSync(path.join(root, 'web/js/decks-margin.js'), 'utf8');

function memoryStorage() {
  const store = new Map();
  return {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, String(v)); },
    removeItem: (k) => { store.delete(k); },
  };
}

test('mergeBlockUpdate preserves saved remarks, previous_verdict, and open_proposals on status update', () => {
  const existingRemark = { id: 101, body: 'Tighten the crop on the left', author: { agent_type: 'human' } };
  const known = {
    id: 42,
    version: 1,
    status: 'to_review',
    remarks: [existingRemark],
    previous_verdict: { round: 1, version: 1, status: 'to_redo' },
    open_proposals: [7, 8],
  };

  // Single-block status endpoints return an updated block with empty remarks and proposals
  const serverResponse = {
    id: 42,
    version: 2,
    status: 'kept',
    remarks: [],
    open_proposals: [],
  };

  const merged = mergeBlockUpdate(known, serverResponse, { preserveProposals: true });
  assert.equal(merged.status, 'kept');
  assert.equal(merged.version, 2);
  assert.deepEqual(merged.remarks, [existingRemark]);
  assert.deepEqual(merged.previous_verdict, known.previous_verdict);
  assert.deepEqual(merged.open_proposals, [7, 8]);

  // Toggling verdict back to to_review or switching to a rating choice keeps remarks intact
  const toggled = mergeBlockUpdate(merged, { id: 42, version: 3, status: 'to_review', remarks: [] }, { preserveProposals: true });
  assert.equal(toggled.status, 'to_review');
  assert.equal(toggled.version, 3);
  assert.deepEqual(toggled.remarks, [existingRemark]);
  assert.deepEqual(toggled.open_proposals, [7, 8]);
});

test('replaceBlock preserves existing remarks when incoming block omits or empties remarks', () => {
  const r1 = { id: 10, body: 'Check contrast' };
  const r2 = { id: 11, body: 'Looks better now' };
  const blocks = [
    { id: 1, version: 1, status: 'to_review', remarks: [r1] },
    { id: 2, version: 1, status: 'to_review', remarks: [] },
  ];

  // Partial block response with empty remarks array
  const afterVerdict = replaceBlock(blocks, { id: 1, version: 2, status: 'rating_5', remarks: [] });
  assert.equal(afterVerdict[0].status, 'rating_5');
  assert.equal(afterVerdict[0].version, 2);
  assert.deepEqual(afterVerdict[0].remarks, [r1]);
  assert.equal(afterVerdict[1], blocks[1]);

  // Non-empty remarks from server are authoritative
  const afterFull = replaceBlock(afterVerdict, { id: 1, version: 3, status: 'kept', remarks: [r1, r2] });
  assert.deepEqual(afterFull[0].remarks, [r1, r2]);
});

test('mergeBlockRemark keeps prior remarks and appends the new remark without duplicates', () => {
  const r1 = { id: 1, body: 'First comment' };
  const r2 = { id: 2, body: 'Second comment' };
  const known = { id: 5, version: 1, status: 'to_review', remarks: [r1], open_proposals: [3] };

  // Server returns partial block without remarks alongside the created remark
  const withPartialBlock = mergeBlockRemark(known, { id: 5, version: 2, status: 'to_redo', remarks: [] }, r2);
  assert.equal(withPartialBlock.status, 'to_redo');
  assert.deepEqual(withPartialBlock.remarks, [r1, r2]);
  assert.deepEqual(withPartialBlock.open_proposals, [3]);

  // Server returns full block already containing r2: do not duplicate
  const withFullBlock = mergeBlockRemark(known, { id: 5, version: 2, status: 'to_redo', remarks: [r1, r2] }, r2);
  assert.deepEqual(withFullBlock.remarks, [r1, r2]);

  // Server returns only remark without block
  const withoutBlock = mergeBlockRemark(known, null, r2);
  assert.deepEqual(withoutBlock.remarks, [r1, r2]);
});

test('block draft text survives verdict updates and re-reads', () => {
  const d = drafts(memoryStorage());
  d.garder(42, 'Draft note typed before clicking rating');
  assert.equal(d.a(42), true);
  assert.equal(d.lire(42), 'Draft note typed before clicking rating');

  // Simulating a block status update in state does not clear the draft store
  const blocks = [{ id: 42, version: 1, status: 'to_review', remarks: [] }];
  const updated = replaceBlock(blocks, { id: 42, version: 2, status: 'kept', remarks: [] });
  assert.equal(updated[0].status, 'kept');
  assert.equal(d.lire(42), 'Draft note typed before clicking rating');
});

test('decks-screen and decks-margin preserve drafts and remarks across verdict clicks and re-renders', () => {
  // decide() flushes live DOM drafts before redrawing and merges the server block update
  const decideIdx = screenSrc.indexOf('async function decide(id, clicked, advance, mouse = false)');
  assert.ok(decideIdx >= 0, 'decide() should exist in decks-screen.js');
  const decideBody = screenSrc.slice(decideIdx, decideIdx + 1200);
  assert.match(decideBody, /syncLiveDrafts\(\)/, 'decide() must flush live drafts before redrawing');
  assert.match(decideBody, /mergeBlockUpdate\(block\(id\),\s*r\.block,\s*\{\s*preserveProposals:\s*true\s*\}\)/,
    'decide() must merge r.block with mergeBlockUpdate to keep remarks and open proposals');

  // draw() flushes live DOM drafts before rebuilding DOM
  const drawIdx = screenSrc.indexOf('function draw(force)');
  assert.ok(drawIdx >= 0, 'draw() should exist in decks-screen.js');
  const drawBody = screenSrc.slice(drawIdx, drawIdx + 200);
  assert.match(drawBody, /syncLiveDrafts\(\)/, 'draw() must flush live drafts before re-rendering');

  // Both inline and modal textareas tag data-bloc and sync on input and change
  assert.match(screenSrc, /dataset:\s*\{\s*bloc:\s*String\(b\.id\),\s*f:\s*`ta\$\{b\.id\}`\s*\}/);
  assert.match(screenSrc, /dataset:\s*\{\s*bloc:\s*String\(b\.id\),\s*f:\s*`mta\$\{b\.id\}`\s*\}/);

  // sendRemark in decks-margin.js and drawComposition in decks-screen.js use mergeBlockRemark
  assert.match(marginSrc, /mergeBlockRemark\(x,\s*r\.block \|\| null,\s*r\.remark\)/);
  assert.match(screenSrc, /mergeBlockRemark\(x,\s*r\.block \|\| null,\s*r\.remark\)/);
});
