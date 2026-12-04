// Pure unit tests: a secret entrusted from the input of a thread — what sending
// refuses before leaving, and the state displayed under the message ("livré à N
// sessions, effacé", "en attente de livraison"), secret-pure.js (no import, neither
// DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/secret.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let P; let C; let E; let I;
try {
  P = await import(fileURLToPath(new URL(dossier + 'secret-pure.js', import.meta.url)));
  C = await import(fileURLToPath(new URL(dossier + 'change-pure.js', import.meta.url)));
  E = await import(fileURLToPath(new URL(dossier + 'events-pure.js', import.meta.url)));
  I = await import(fileURLToPath(new URL(dossier + 'i18n-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC ${nom} : ${e.message}`); }
}

cas('vide refusé', () => {
  assert.equal(P.refusalBeforeSend('', ''), 'Le secret est vide.');
  assert.equal(P.refusalBeforeSend('  \n', ''), 'Le secret est vide.');
});
cas('trop long refusé, sans recopier le secret', () => {
  const r = P.refusalBeforeSend('S'.repeat(P.SECRET_MAX + 1), '');
  assert.match(r, /caractères au plus/);
  assert.ok(!r.includes('SSSS'));
});
cas('note : une ligne, bornée', () => {
  assert.equal(P.refusalBeforeSend('x', 'a\nb'), 'La note tient sur une ligne.');
  assert.match(P.refusalBeforeSend('x', 'n'.repeat(P.NOTE_MAX + 1)), /note : \d+ caractères au plus/);
  assert.equal(P.refusalBeforeSend('x', 'clé de l’API'), null);
});

cas('en attente', () => {
  assert.equal(P.secretState({ etat: 'en_attente', destinataires: 2, recus: 0 }),
    'en attente de livraison (2 sessions)');
  assert.equal(P.secretState({ etat: 'en_attente', destinataires: 2, recus: 1 }),
    'en attente de livraison (reçu par 1 session sur 2)');
});
cas('livré à tous, effacé', () => {
  assert.equal(P.secretState({ etat: 'efface', raison: 'livre', destinataires: 1, recus: 1 }),
    'livré à 1 session, effacé');
  assert.equal(P.secretState({ etat: 'efface', raison: 'livre', destinataires: 3, recus: 3 }),
    'livré à 3 sessions, effacé');
});
cas('effacé sans tout livrer', () => {
  assert.equal(P.secretState({ etat: 'efface', raison: 'delai', destinataires: 2, recus: 1 }),
    'livré à 1 session sur 2, effacé après 24 h');
  assert.equal(P.secretState({ etat: 'efface', raison: 'sessions_closes', destinataires: 2, recus: 0 }),
    'livré à aucune session sur 2, effacé (sessions terminées)');
  assert.equal(P.secretState({ etat: 'efface', raison: 'message_supprime', destinataires: 2, recus: 2 }),
    'livré à 2 sessions sur 2, effacé (message supprimé)');
});
cas('rien sans bloc', () => {
  assert.equal(P.secretState(null), null);
  assert.equal(P.secretState(undefined), null);
});

cas('confier un secret relit le fil et « Pour toi »', () => {
  const p = C.actionScope('POST', '/api/v3/ui/threads/12/secrets', { secret: 'x' });
  assert.equal(p.fil, 12);
  assert.ok(p.fils && p.pourtoi);
});

// -- the browser does not offer to save the secret ----

cas('par défaut : champ texte masqué en CSS, ni mot de passe ni saisie assistée', () => {
  const a = P.fieldAttributes(false);
  assert.equal(a.type, 'text');
  assert.equal(a.autocomplete, 'off');
  assert.equal(a.name, 'confie');
  assert.notEqual(a['data-lpignore'], undefined);
  assert.notEqual(a['data-1p-ignore'], undefined);
  assert.notEqual(a['data-bwignore'], undefined);
  assert.equal(a['data-form-type'], 'other');
  assert.equal(a.spellcheck, 'false');
  assert.equal(a.autocapitalize, 'off');
  assert.equal(a.autocorrect, 'off');
  for (const v of Object.values(a)) assert.ok(!/password|passwd|pass/i.test(String(v)) || v === 'new-password', v);
});
cas('clé allumée : champ mot de passe, enregistrement permis', () => {
  const a = P.fieldAttributes(true);
  assert.equal(a.type, 'password');
  assert.equal(a.autocomplete, 'new-password');
  assert.equal(a['data-lpignore'], undefined);
  assert.equal(a['data-1p-ignore'], undefined);
});
cas('sans masquage CSS, le champ reste masqué (type password) même éteint', () => {
  assert.equal(P.fieldAttributes(false, false).type, 'password');
  assert.equal(P.fieldAttributes(false, true).type, 'text');
});

// -- the icon replaces the emoji on display ------------

cas('annonce : l\'emoji de tête disparaît, le reste est intact', () => {
  assert.equal(P.withoutLockEmoji('🔒 Secret confié par Clara — jeton'), 'Secret confié par Clara — jeton');
  assert.equal(P.withoutLockEmoji('🔒\uFE0F Secret confié par Clara'), 'Secret confié par Clara');
  assert.equal(P.withoutLockEmoji('Secret confié par Clara'), 'Secret confié par Clara');
  assert.equal(P.withoutLockEmoji('note avec 🔒 au milieu'), 'note avec 🔒 au milieu');
  assert.equal(P.withoutLockEmoji(null), '');
});

// -- Agent -> Human encrypted ephemeral secrets --------

cas('secret_for_human event rendering in FR and EN, never undefined', () => {
  const prevLang = I.currentAppLanguage();
  try {
    I.setAppLanguage('fr');
    const fr = E.eventRendering({
      kind: 'system',
      event: 'secret_for_human',
      event_data: { secret_id: 42, label: 'Temporary Keycloak password', qui: 'nexus-gemini@sentinel', ttl_minutes: 15 },
    });
    assert.equal(fr.famille, 'secret');
    assert.equal(fr.ton, 'accent');
    assert.equal(fr.qui, 'nexus-gemini');
    assert.equal(fr.texte, 'nexus-gemini t’a confié un secret chiffré : « Temporary Keycloak password »');
    assert.ok(!fr.texte.includes('undefined'));

    const frBare = E.eventRendering({
      kind: 'system',
      event: 'secret_for_human',
      event_data: { secret_id: 43, qui: 'ops-claude@sentinel' },
    });
    assert.equal(frBare.texte, 'ops-claude t’a confié un secret chiffré');
    assert.ok(!frBare.texte.includes('undefined'));

    I.setAppLanguage('en');
    const en = E.eventRendering({
      kind: 'system',
      event: 'secret_for_human',
      event_data: { secret_id: 42, label: 'Temporary Keycloak password', qui: 'nexus-gemini@sentinel', ttl_minutes: 15 },
    });
    assert.equal(en.texte, 'nexus-gemini entrusted an encrypted secret to you: “Temporary Keycloak password”');
    assert.ok(!en.texte.includes('undefined'));

    const enBare = E.eventRendering({
      kind: 'system',
      event: 'secret_for_human',
      event_data: { secret_id: 43, qui: 'ops-claude@sentinel' },
    });
    assert.equal(enBare.texte, 'ops-claude entrusted an encrypted secret to you');
    assert.ok(!enBare.texte.includes('undefined'));
  } finally {
    I.setAppLanguage(prevLang);
  }
});

cas('activeHumanSecrets filters available, non-expired items and sorts by id', () => {
  const now = Date.parse('2026-12-03T10:00:00Z');
  const items = [
    { id: 10, status: 'available', expires_at: '2026-12-03T10:15:00Z', consumed_at: null, destroyed_at: null },
    { id: 5, status: 'available', expires_at: '2026-12-03T10:05:00Z', consumed_at: null, destroyed_at: null },
    { id: 6, status: 'consumed', expires_at: '2026-12-03T10:15:00Z', consumed_at: '2026-12-03T09:59:00Z' },
    { id: 7, status: 'expired', expires_at: '2026-12-03T09:50:00Z' },
    { id: 8, status: 'destroyed', expires_at: '2026-12-03T10:15:00Z', destroyed_at: '2026-12-03T09:58:00Z' },
    { id: 9, status: 'available', expires_at: '2026-12-03T09:59:59Z', consumed_at: null, destroyed_at: null },
  ];
  const active = P.activeHumanSecrets(items, now);
  assert.deepEqual(active.map((x) => x.id), [5, 10]);
  assert.deepEqual(P.activeHumanSecrets(null, now), []);
});

cas('remainingTtlLabel formats minutes, hours, and < 1 min in FR and EN', () => {
  const prevLang = I.currentAppLanguage();
  const now = Date.parse('2026-12-03T10:00:00Z');
  try {
    I.setAppLanguage('fr');
    assert.equal(P.remainingTtlLabel('2026-12-03T10:00:30Z', now), 'expire dans moins d’1 min');
    assert.equal(P.remainingTtlLabel('2026-12-03T10:14:00Z', now), 'expire dans 14 min');
    assert.equal(P.remainingTtlLabel('2026-12-03T12:00:00Z', now), 'expire dans 2 h');
    assert.equal(P.remainingTtlLabel('2026-12-03T09:59:00Z', now), '');
    assert.equal(P.remainingTtlLabel(null, now), '');

    I.setAppLanguage('en');
    assert.equal(P.remainingTtlLabel('2026-12-03T10:00:30Z', now), 'expires in less than 1 min');
    assert.equal(P.remainingTtlLabel('2026-12-03T10:14:00Z', now), 'expires in 14 min');
    assert.equal(P.remainingTtlLabel('2026-12-03T12:00:00Z', now), 'expires in 2 h');
    assert.equal(P.remainingTtlLabel('2026-12-03T09:59:00Z', now), '');
  } finally {
    I.setAppLanguage(prevLang);
  }
});

cas('secretAuthorLabel and humanSecretsSignature and maskedSecretDisplay', () => {
  assert.equal(P.secretAuthorLabel({ author_role: 'Product Owner', author_handle: 'nexus-gemini@sentinel' }), 'Product Owner');
  assert.equal(P.secretAuthorLabel({ author_handle: 'nexus-gemini@sentinel' }), 'nexus-gemini');
  assert.equal(P.secretAuthorLabel(null), '');
  assert.equal(P.maskedSecretDisplay(), '••••••••••••');

  const now = Date.parse('2026-12-03T10:00:00Z');
  const s1 = P.humanSecretsSignature([{ id: 1, label: 'Token', status: 'available', expires_at: '2026-12-03T10:10:00Z' }], now);
  const s2 = P.humanSecretsSignature([{ id: 1, label: 'Token', status: 'available', expires_at: '2026-12-03T10:10:00Z' }], now);
  const s3 = P.humanSecretsSignature([{ id: 1, label: 'Token', status: 'available', expires_at: '2026-12-03T10:05:00Z' }], now);
  assert.equal(s1, s2);
  assert.notEqual(s1, s3);
});

cas('actionScope refreshes thread on secret reveal and destroy', () => {
  assert.equal(C.actionScope('POST', '/api/v3/ui/threads/42/secrets/7/reveal').fil, 42);
  assert.equal(C.actionScope('DELETE', '/api/v3/ui/threads/42/secrets/7').fil, 42);
});

cas('i18n EN entries for new secret reveal keys have zero French accents', () => {
  const keys = [
    'ev.secret_for_human', 'ev.secret_for_human_bare',
    'secret.for_human_zone_aria', 'secret.for_human_default_label', 'secret.for_human_by',
    'secret.for_human_expires_min_one', 'secret.for_human_expires_min_many',
    'secret.for_human_expires_hour_one', 'secret.for_human_expires_hour_many',
    'secret.for_human_expires_soon', 'secret.for_human_reveal', 'secret.for_human_revealing',
    'secret.for_human_destroy', 'secret.for_human_destroying', 'secret.for_human_gone',
    'secret.modal_notice', 'secret.modal_show', 'secret.modal_hide',
    'secret.modal_copy', 'secret.modal_copied', 'secret.modal_copy_failed',
    'secret.modal_close', 'secret.modal_value_aria',
  ];
  for (const k of keys) {
    assert.ok(I.DICT.fr[k], `missing FR key: ${k}`);
    assert.ok(I.DICT.en[k], `missing EN key: ${k}`);
    assert.equal(/[éèêëàâäçîïôöùûüÉÈÊËÀÂÄÇÎÏÔÖÙÛÜ]/.test(I.DICT.en[k]), false, `French accent in EN key ${k}: ${I.DICT.en[k]}`);
  }
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
