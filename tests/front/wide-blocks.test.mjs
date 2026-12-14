// Full-width Mermaid diagrams and wide Markdown blocks in thread messages.

import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const css = fs.readFileSync(path.join(root, 'web/css/thread-shell.css'), 'utf8');
const messagesJs = fs.readFileSync(path.join(root, 'web/js/messages.js'), 'utf8');

test('thread messages containing wide Markdown blocks lift max-width', () => {
  assert.match(
    css,
    /#thread-main\s+\.thread-stream\s+\.msg:not\(\.mine\):has\(\.mermaid-block,\s*\.table-wrap,\s*\.code-block,\s*pre,\s*\.math-block\)\s*\{[^}]*max-width:\s*none\s*;/s,
  );
  assert.match(
    css,
    /#thread-main\s+\.thread-stream\s+\.msg\.mine:has\(\.mermaid-block,\s*\.table-wrap,\s*\.code-block,\s*pre,\s*\.math-block\)\s*\{[^}]*max-width:\s*100%\s*;/s,
  );
});

test('prose siblings inside wide messages retain a comfortable line length', () => {
  assert.match(
    css,
    /\.msg:not\(\.mine\):has\(\.mermaid-block,\s*\.table-wrap,\s*\.code-block,\s*pre,\s*\.math-block\)\s*>\s*\.msg-body\s*>\s*:not\(\.mermaid-block,\s*\.table-wrap,\s*\.code-block,\s*pre,\s*\.math-block,\s*\.scroll-frame\)\s*\{[^}]*max-width:\s*76ch\s*;/s,
  );
});

test('messages.js observes rendered Mermaid blocks for scale adjustment', () => {
  assert.match(messagesJs, /wideBlocksObs\.observe\(block\)/);
  assert.match(messagesJs, /el\.classList\.contains\('mermaid-block'\)\s*\?\s*el\.querySelector\('svg'\)/);
});
