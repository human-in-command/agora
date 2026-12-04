// Pure unit tests: during a restart of Agora, the interface displays a banner, probes
// the service and resumes on its own. The rule (reconnect-pure.js — no import,
// neither DOM nor network): which response means "Agora unavailable", the pace of the
// probes, the text of the banner, and what is said of an action that did not succeed.
//
// COMMAND (from the repository root):
//   node tests/front/reconnexion.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/reconnect-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('pas de réponse (connexion refusée, réseau) : indisponible', () => {
  assert.equal(P.unavailable(0, null), true);
});

cas('le mandataire sans Agora derrière (502, 503, 504 sans corps) : indisponible', () => {
  for (const s of [502, 503, 504]) assert.equal(P.unavailable(s, null), true, String(s));
  assert.equal(P.unavailable(502, {}), true);
});

cas('une erreur d’Agora lui-même n’est pas une indisponibilité', () => {
  // 503 from Agora: invalid manifest, database down — it did answer.
  assert.equal(P.unavailable(503, { error: 'manifeste_invalide', why: '…' }), false);
  assert.equal(P.unavailable(504, { error: 'poste_lent' }), false);
});

cas('réponses ordinaires : disponible', () => {
  for (const s of [200, 204, 400, 401, 403, 404, 409, 410, 422, 500]) {
    assert.equal(P.unavailable(s, null), false, String(s));
  }
});

cas('sondes : de plus en plus espacées, plafonnées à 5 s', () => {
  const d = [0, 1, 2, 3, 4, 5, 20, 1000].map(P.probeDelay);
  assert.equal(d[0], 1000);
  for (let i = 1; i < d.length; i++) assert.ok(d[i] >= d[i - 1], `croissant en ${i}`);
  assert.equal(d[d.length - 1], 5000);
  assert.ok(d.every((x) => x <= 5000));
});

cas('bandeau : redémarrage derrière le mandataire, injoignable sinon', () => {
  assert.equal(P.bannerText(502), 'Agora redémarre, reconnexion…');
  assert.equal(P.bannerText(503), 'Agora redémarre, reconnexion…');
  assert.match(P.bannerText(0), /reconnexion…$/);
  assert.notEqual(P.bannerText(0), P.bannerText(502));
});

cas('geste sur 502/503 : n’est pas parti, réessayer après le bandeau', () => {
  for (const s of [502, 503]) {
    const b = P.actionFailure(s);
    assert.equal(b.error, 'agora_indisponible');
    assert.match(b.why, /n’est pas parti/);
    assert.match(b.what_to_do, /bandeau/);
  }
});

cas('geste sans réponse ou 504 : peut-être pris, vérifier avant de renvoyer', () => {
  for (const s of [0, 504]) {
    const b = P.actionFailure(s);
    assert.equal(b.error, 'agora_indisponible');
    assert.match(b.why, /peut-être/);
    assert.match(b.what_to_do, /vérifier/i);
  }
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
