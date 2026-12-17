// Pure unit tests: the logic of the loans of the Teams screen and the availability
// bodies (layout-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/disposition.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/layout-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('libelleSens', () => {
  assert.equal(P.directionLabel('listen'), 'écoute');
  assert.equal(P.directionLabel('open'), 'ouverture');
  assert.equal(P.directionLabel('both'), 'écoute et ouverture');
});

cas('parisVersIso : été (UTC+2) et hiver (UTC+1)', () => {
  assert.equal(P.parisToIso('2026-10-10T12:00'), '2026-10-10T10:00:00Z');
  assert.equal(P.parisToIso('2026-11-10T12:00'), '2026-11-10T11:00:00Z');
  assert.equal(P.parisToIso(''), null);
  assert.equal(P.parisToIso('pas une date'), null);
});

cas('corpsModification : expires_at présent (null le retire) seulement si modifié', () => {
  const d = { direction: 'listen', expires_at: '2026-10-31T22:30:00Z' };
  assert.deepEqual(P.changeBody(d, { direction: 'listen', expiration: P.toLocalField(d.expires_at) }), {});
  assert.deepEqual(P.changeBody(d, { direction: 'open', expiration: P.toLocalField(d.expires_at) }), { direction: 'open' });
  assert.deepEqual(P.changeBody(d, { direction: 'listen', expiration: '' }), { expires_at: null });
});
cas('versChampLocal : aller-retour avec parisVersIso', () => {
  assert.equal(P.toLocalField('2026-10-31T22:30:00Z'), '2026-10-31T23:30');
  assert.equal(P.parisToIso(P.toLocalField('2026-07-01T08:15:00Z')), '2026-07-01T08:15:00Z');
  assert.equal(P.toLocalField(null), '');
});

cas('texteRetrait : dit l’équipe ; la case à cocher seule parle de la session', () => {
  const d = { team: { name: 'Recette', organization: 'Essai' }, liaison: { open: true } };
  assert.equal(P.withdrawalText(d), 'L’agent quittera les fils de Recette.');
  assert.equal(P.stopByDefault(d), true);
  assert.equal(P.stopByDefault({ ...d, liaison: { open: false } }), false);
  assert.equal(P.stopByDefault({ ...d, liaison: null }), false);
});

cas('arretLiaison : ne vise la session que si l’utilisateur le veut ET que le serveur la propose', () => {
  const stop = { session_id: 7, code: 'abc', how: 'POST /v2/ui/sessions/7/terminer' };
  assert.equal(P.liaisonStop(stop, true), '/api/v3/ui/sessions/7/terminate');
  assert.equal(P.liaisonStop(stop, false), null);
  assert.equal(P.liaisonStop(null, true), null);
  assert.equal(P.liaisonStop({ session_id: 'x' }, true), null);
});

cas('optionsAgentsEquipe : à l’écoute sélectionnable, le reste grisé ; ni machine ni forfait', () => {
  const items = [{ ref: 'dispo:1', name: 'src', owner: { login: 'emma', display_name: 'Emma' }, listening: true },
    { ref: 'dispo:2', name: 'zzz', owner: { login: 'essai', display_name: null }, listening: false }];
  const o = P.teamAgentOptions(items);
  assert.deepEqual(o.map((x) => [x.ref, x.libelle, x.actif]),
    [['dispo:1', 'src · Emma', true], ['dispo:2', 'zzz · essai — pas à l’écoute', false]]);
});

cas('titreParticipantEquipe : ni handle nom@machine, ni machine, ni dépôt', () => {
  const p = { handle: 'src@host', name: 'src', machine: 'host', repo: 'depot', agent_type: 'claude',
    session_role: 'Liaison Recette', session_code: 'abc' };
  const t = P.teamParticipantTitle(p);
  assert.doesNotMatch(t, /@|host|depot/);
  assert.match(t, /Liaison Recette/);
});

cas('optionsHumainsEquipe — les membres de l’équipe, ni moi ni qui est déjà dans le fil', () => {
  const people = { organizations: [{ members: [
    { login: 'emma', display_name: 'Emma', is_me: true },
    { login: 'membre-essai', display_name: 'Membre Essai', is_me: false },
    { login: 'invite-essai', display_name: null, is_me: false },
    { login: 'autre', display_name: 'Autre', is_me: false }],
  teams: [{ id: 7, members: ['invite-essai', 'emma', 'membre-essai'] }, { id: 8, members: ['autre'] }] }] };
  assert.deepEqual(P.teamHumanOptions(people, 7, ['Membre-Essai']),
    [{ ref: 'invite-essai@agora', actif: true, humain: true, libelle: 'invite-essai' }]);
  assert.deepEqual(P.teamHumanOptions(people, 7, []).map((o) => o.libelle),
    ['invite-essai', 'Membre Essai (membre-essai)']);
  assert.deepEqual(P.teamHumanOptions(null, 7, []), []);
});


// The loans of the Manage drawer: one line per agent, the raw availability kept for the edit.
cas('lignesPrêtées : une entrée par prêt de l’équipe, triées par nom d’agent', () => {
  const avs = [
    { id: 4, agent: { name: 'zeta', machine: 'alpha' }, team: { id: 10, name: 'Studio' }, direction: 'both',
      expires_at: '2026-10-31T22:30:00Z', liaison: { open: true } },
    { id: 2, agent: { name: 'alpha-bot', machine: 'beta' }, team: { id: 10, name: 'Studio' }, direction: 'listen',
      expires_at: null, liaison: null },
    { id: 3, agent: { name: 'autre', machine: 'beta' }, team: { id: 11, name: 'Ops' }, direction: 'listen',
      expires_at: null, liaison: null },
    { id: 9, agent: { name: 'sans-équipe' }, direction: 'listen' },
  ];
  const lignes = P.lentAgentLines(avs, 10);
  assert.deepEqual(lignes.map((l) => [l.id, l.name, l.machine, l.expires_at !== null, l.raw === avs[1]]),
    [[2, 'alpha-bot', 'beta', false, true], [4, 'zeta', 'alpha', true, false]]);
  assert.deepEqual(P.lentAgentLines(avs, 11).map((l) => l.name), ['autre']);
  assert.deepEqual(P.lentAgentLines(avs, 12), []);
  assert.deepEqual(P.lentAgentLines(null, 10), []);
});

cas('peutOuvrirGérer : les managers, et quiconque a prêté un agent à l’équipe', () => {
  assert.equal(P.canOpenTeamManage(true, []), true);
  assert.equal(P.canOpenTeamManage(true, [{ id: 1 }]), true);
  assert.equal(P.canOpenTeamManage(false, [{ id: 1 }]), true);
  assert.equal(P.canOpenTeamManage(false, []), false);
  assert.equal(P.canOpenTeamManage(false, null), false);
});

cas('prêtsDansÉquipes : un membre garde un tiroir ouvert tant qu’un de ses prêts y vit', () => {
  const avs = [{ id: 1, team: { id: 11 } }, { id: 2, team: { id: 12 } }];
  const equipes = [{ id: 11 }, { id: 13 }];
  assert.equal(P.hasLoansInTeams(avs, equipes), true);
  assert.equal(P.hasLoansInTeams([{ id: 1, team: { id: 99 } }], equipes), false);
  assert.equal(P.hasLoansInTeams([], equipes), false);
  assert.equal(P.hasLoansInTeams(avs, []), false);
  assert.equal(P.hasLoansInTeams(null, null), false);
});

console.log(echecs ? `ROUGE — ${echecs} échec(s) sur ${n}` : `VERT — ${n} cas`);
process.exit(echecs ? 1 : 0);
