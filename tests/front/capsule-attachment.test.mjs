import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { tokenPath, attachmentPath } from '../../web/js/attachments-pure.js';

const root = new URL('../../web/', import.meta.url);

test('non-image attachment capsule opens via signed attachment token URL', () => {
  const src = ['js/messages.js', 'js/messages-card.js']
    .map((rel) => readFileSync(fileURLToPath(new URL(rel, root)), 'utf8')).join('\n');
  assert.equal(
    src.includes("window.open(`/api/v3/threads/${tid}/attachments/${f.id}`"),
    false,
    'messages.js must not call window.open on an unsigned attachment URL',
  );
  assert.ok(
    src.includes("api('GET', tokenPath(tid, f.id))"),
    'messages.js must request a signed attachment token via tokenPath(tid, f.id)',
  );
  assert.ok(
    src.includes('`${attachmentPath(tid, f.id)}?token=${encodeURIComponent(r.token)}`'),
    'messages.js must open the attachment URL with the signed ?token= query parameter',
  );
  assert.equal(tokenPath(42, 7), '/api/v3/threads/42/attachments/7/token');
  assert.equal(attachmentPath(42, 7), '/api/v3/threads/42/attachments/7');
});

test('service worker RESERVED prefixes cover guest, gateway, and operational probes', () => {
  const swSrc = readFileSync(fileURLToPath(new URL('pwa/sw.js', root)), 'utf8');
  const match = swSrc.match(/const\s+RESERVED\s*=\s*\[([^\]]+)\]/);
  assert.ok(match, 'RESERVED array must be defined in sw.js');
  const entries = [...match[1].matchAll(/'([^']+)'/g)].map((m) => m[1]);
  for (const prefix of ['/guest', '/passerelle', '/gateway', '/healthz', '/readyz', '/metrics']) {
    assert.ok(entries.includes(prefix), `sw.js RESERVED must include ${prefix}`);
  }
});
