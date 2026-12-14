import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const css = readFileSync(join(here, '../../web/css/palette-editorial.css'), 'utf8');

test('Editorial theme highlights selected thread (.thread-item.sel) without dark card border override', () => {
  assert.match(
    css,
    /:root\[data-palette="editorial"\]\s+#app\s+\.thread-item\.sel\b[\s\S]*?border-left-color:\s*rgb\(var\(--or-rgb\)\)/,
    'Editorial must highlight .thread-item.sel with a visible --or-rgb left accent bar inside #app',
  );
  assert.match(
    css,
    /:root\[data-theme="sombre"\]\[data-palette="editorial"\]\s+#app\s+:is\([^)]*\.thread-item:not\(\.sel\)/,
    'Editorial dark resting card rule must exclude .thread-item.sel so it does not wipe the selection highlight',
  );
});
