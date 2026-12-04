// a tool added by its sheet alone (outils.js, derived from domain/tools.py) shows
// up everywhere the interface names a tool — icon and account of the scene, tool in
// plain words in the activity, reason of the effort, provider of the plans,
// automatic collection. The modules derive their tables at import: the test copies
// static/js into a temporary folder and adds the fake sheet at the end of
// outils.js, before any other module.
import assert from 'node:assert/strict';
import { cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';

const source = fileURLToPath(new URL('../../sentinel_agora/v2/static/js/', import.meta.url));
const dossier = mkdtempSync(join(tmpdir(), 'agora-214-'));
after(() => rmSync(dossier, { recursive: true, force: true }));
cpSync(source, dossier, { recursive: true });
const fiche = join(dossier, 'outils.js');
writeFileSync(fiche, readFileSync(fiche, 'utf8') + `
OUTILS.factice = { famille: 'fac', nom: 'Fac', icone: 'codex', compte: 'glm',
  fournisseur: 'acme', releve_auto: true };
FAMILLES.fac = { outil_effort: 'factice' };
`);
const imp = (n) => import(pathToFileURL(join(dossier, n)).href);
const R = await imp('network-pure.js');
const A = await imp('activity-pure.js');
const G = await imp('session-actions-pure.js');
const F = await imp('plan-metering.js');
const RA = await imp('auto-handoff-pure.js');
const I = await imp('network-icons.js');
const O = await imp('outils.js');

test('outil factice : scène, activité, effort, forfaits, relève', () => {
  assert.equal(R.toolOf('factice'), 'codex');
  assert.equal(R.accountOf('factice', null), 'glm');
  assert.equal(A.shortTool('factice'), 'Fac');
  assert.equal(G.noHotEffortCause('factice'),
    'l’effort d’une session factice se pose à son lancement ; la relève le reprend tel quel');
  const hist = { start: '2026-11-13T00:00:00Z', step_min: 60,
    sessions: [{ tool: 'factice', slices: [{ t: '2026-11-13T00:00:00Z', input: 10, output: 5 }] }] };
  assert.deepEqual([...F.tokensByProvider(hist, 3).keys()], ['acme']);
  assert.ok(RA.TOOLS.includes('factice'));
});

test('chaque icône de la fiche a son dessin', () => {
  for (const icone of Object.keys(O.ICONES)) assert.ok(I.DRAWN_ICONS.includes(icone), icone);
});
