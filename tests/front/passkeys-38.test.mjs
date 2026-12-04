// Pure unit tests: passkeys — base64url, server options to navigator.credentials,
// browser response to JSON, browser refusal, line of "Mes moyens de connexion"
// (passkeys-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/passkeys-38.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/passkeys-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const octets = (buf) => [...new Uint8Array(buf)];

cas('base64url : aller-retour, sans `=`, alphabet url', () => {
  const brut = new Uint8Array([0, 1, 2, 250, 251, 252, 253, 254, 255]);
  const t = P.enB64url(brut.buffer);
  assert.equal(/[+/=]/.test(t), false, t);
  assert.deepEqual(octets(P.deB64url(t)), [...brut]);
  assert.equal(P.enB64url(new Uint8Array([0xfb, 0xff]).buffer), '-_8');
  assert.deepEqual(octets(P.deB64url('YWdvcmE')), [...Buffer.from('agora')]);
});

cas('base64url : une vue (Uint8Array décalée) se code sur ses seuls octets', () => {
  const tout = new Uint8Array([9, 9, 1, 2, 3, 9]);
  assert.equal(P.enB64url(tout.subarray(2, 5)), P.enB64url(new Uint8Array([1, 2, 3]).buffer));
});

cas('options de création : défi, user.id et exclusions en ArrayBuffer', () => {
  const o = P.creationOptions({ challenge: 'AAEC', rp: { id: 'agora.example.com', name: 'Agora' },
    user: { id: 'YWdvcmEtdXNlci03', name: 'x', displayName: 'X' },
    excludeCredentials: [{ id: 'AQI', type: 'public-key' }], pubKeyCredParams: [] });
  assert.deepEqual(octets(o.challenge), [0, 1, 2]);
  assert.equal(Buffer.from(o.user.id).toString(), 'agora-user-7');
  assert.equal(o.user.name, 'x');
  assert.deepEqual(octets(o.excludeCredentials[0].id), [1, 2]);
  assert.equal(o.rp.id, 'agora.example.com');
});

cas('options de requête : sans allowCredentials, le navigateur propose (aucun identifiant)', () => {
  const o = P.requestOptions({ challenge: 'AAEC', rpId: 'agora.example.com', userVerification: 'required' });
  assert.deepEqual(octets(o.challenge), [0, 1, 2]);
  assert.equal('allowCredentials' in o, false);
  const o2 = P.requestOptions({ challenge: 'AA', allowCredentials: [{ id: 'AQI', type: 'public-key' }] });
  assert.deepEqual(octets(o2.allowCredentials[0].id), [1, 2]);
});

cas('réponse d’inscription → JSON (forme de toJSON)', () => {
  const buf = (...o) => new Uint8Array(o).buffer;
  const j = P.credentialJson({ id: 'AQI', rawId: buf(1, 2), type: 'public-key',
    authenticatorAttachment: 'platform', getClientExtensionResults: () => ({ credProps: { rk: true } }),
    response: { clientDataJSON: buf(3), attestationObject: buf(4), getTransports: () => ['internal'] } });
  assert.deepEqual(j, { id: 'AQI', rawId: 'AQI', type: 'public-key',
    response: { clientDataJSON: 'Aw', attestationObject: 'BA', transports: ['internal'] },
    clientExtensionResults: { credProps: { rk: true } }, authenticatorAttachment: 'platform' });
});

cas('réponse de connexion → JSON : données, signature, poignée', () => {
  const buf = (...o) => new Uint8Array(o).buffer;
  const j = P.credentialJson({ id: 'AQI', rawId: buf(1, 2), type: 'public-key',
    response: { clientDataJSON: buf(3), authenticatorData: buf(5), signature: buf(6), userHandle: buf(7) } });
  assert.deepEqual(j.response, { clientDataJSON: 'Aw', authenticatorData: 'BQ', signature: 'Bg', userHandle: 'Bw' });
  assert.deepEqual(j.clientExtensionResults, {});
  assert.equal(j.authenticatorAttachment, null);
});

cas('refus du navigateur : une annulation ne dit rien, le reste a son message', () => {
  assert.equal(P.browserMessage({ name: 'NotAllowedError' }), null);
  assert.equal(P.browserMessage({ name: 'AbortError' }), null);
  assert.match(P.browserMessage({ name: 'InvalidStateError' }), /déjà une passkey/);
  assert.match(P.browserMessage({ name: 'SecurityError' }), /en HTTPS/);
  assert.equal(P.browserMessage({ name: 'X', message: 'autre' }), 'autre');
});

cas('ligne de « Mes moyens de connexion » : code, passkey jamais utilisée, synchronisée', () => {
  const when = (t) => `le ${t}`;
  assert.deepEqual(P.factorLine({ kind: 'code', created_at: 'J1' }, when),
    { titre: 'Code personnel', detail: 'posé le J1' });
  assert.deepEqual(P.factorLine({ kind: 'passkey', label: 'Chrome Windows', created_at: 'J2',
    last_used_at: null, synced: true }, when),
  { titre: 'Chrome Windows', detail: 'ajoutée le J2 · jamais utilisée · synchronisée' });
  assert.equal(P.factorLine({ kind: 'passkey', created_at: 'J2', last_used_at: 'J3' }, when).detail,
    'ajoutée le J2 · dernier usage le J3');
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
