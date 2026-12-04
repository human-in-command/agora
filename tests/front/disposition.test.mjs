// Pure unit tests: the logic of the availability screen (layout-pure.js — no
// import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/disposition.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/layout-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const people = (equipes) => ({ me: { login: 'clara' }, organizations: [
  { id: 1, name: 'Perso', my_role: 'owner', teams: equipes.perso || [] },
  { id: 2, name: 'Acme', my_role: 'member', teams: equipes.acme || [] },
  { id: 3, name: 'Autre', my_role: null, teams: [{ id: 99, name: 'Data', is_default: false, members: ['clara'] }] }] });
const general = { id: 10, name: 'Général', is_default: true, members: ['clara'] };

cas('equipesDisponibles : « Général » seul → aucune', () => {
  assert.deepEqual(P.availableTeams(people({ perso: [general] })), []);
});
cas('equipesDisponibles : équipe dont je suis membre, hors Général et hors organisation étrangère', () => {
  const r = P.availableTeams(people({
    perso: [general],
    acme: [{ id: 11, name: 'Data', is_default: false, members: ['clara', 'x'] },
      { id: 12, name: 'Infra', is_default: false, members: ['x'] }] }));
  assert.deepEqual(r, [{ id: 11, nom: 'Acme › Data' }]);
});
cas('peutMettreADisposition suit equipesDisponibles', () => {
  assert.equal(P.canMakeAvailable([]), false);
  assert.equal(P.canMakeAvailable([{ id: 1, nom: 'a' }]), true);
});

cas('agentsDuPoste : une entrée par agent, sessions comptées', () => {
  const s = [{ name: 'src', machine: 'sentinel', agent_type: 'claude', repo: 'r', state: 'listening' },
    { name: 'src', machine: 'sentinel', agent_type: 'claude', repo: 'r', state: 'ended' },
    { name: 'autre', machine: 'sentinel', agent_type: 'claude', repo: null, state: 'busy' }];
  const r = P.machineAgents(s);
  assert.equal(r.length, 2);
  assert.deepEqual(r.map((a) => [a.handle, a.sessions]), [['autre@sentinel', 1], ['src@sentinel', 2]]);
});

cas('libelleSens', () => {
  assert.equal(P.directionLabel('listen'), 'écoute');
  assert.equal(P.directionLabel('open'), 'ouverture');
  assert.equal(P.directionLabel('both'), 'écoute et ouverture');
});

cas('phraseCarte : sens, équipe, expiration en heure de Paris', () => {
  const d = { team: { name: 'Recette', organization: 'Essai' }, direction: 'listen',
    expires_at: '2026-10-31T22:30:00Z' };
  assert.equal(P.cardSentence(d), 'À disposition de Essai › Recette · écoute · jusqu’au 31/10/2026 23:30');
  assert.equal(P.cardSentence({ ...d, expires_at: null, direction: 'both' }),
    'À disposition de Essai › Recette · écoute et ouverture');
});

cas('parisVersIso : été (UTC+2) et hiver (UTC+1)', () => {
  assert.equal(P.parisToIso('2026-10-10T12:00'), '2026-10-10T10:00:00Z');
  assert.equal(P.parisToIso('2026-11-10T12:00'), '2026-11-10T11:00:00Z');
  assert.equal(P.parisToIso(''), null);
  assert.equal(P.parisToIso('pas une date'), null);
});

cas('corpsCreation : aucun champ de budget, de plage ni de seuil', () => {
  const c = P.creationBody({ handle: 'src@sentinel', teamId: 11, direction: 'both', expiration: '2026-10-10T12:00' });
  assert.deepEqual(Object.keys(c).sort(), ['agent', 'direction', 'expires_at', 'liaison', 'team_id']);
  assert.equal(c.liaison, 'launch');
  assert.equal(c.expires_at, '2026-10-10T10:00:00Z');
  assert.equal(P.creationBody({ handle: 'a@b', teamId: 1, direction: 'listen', expiration: '' }).expires_at, null);
});
cas('corpsCreation : un sens inconnu retombe sur l’écoute', () => {
  assert.equal(P.creationBody({ handle: 'a@b', teamId: 1, direction: 'x', expiration: '' }).direction, 'listen');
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

cas('texteRetrait : dit l’équipe, « oui » par défaut pour arrêter la liaison', () => {
  const d = { team: { name: 'Recette', organization: 'Essai' }, liaison: { open: true } };
  assert.equal(P.withdrawalText(d), 'L’agent quittera les fils de Recette. Arrêter aussi la liaison ?');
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

cas('implications : externe, compte du propriétaire, pas de garantie de périmètre', () => {
  const t = P.IMPLICATIONS.join(' ');
  assert.match(t, /externe/);
  assert.match(t, /compte d’outil/);
  assert.match(t, /ne garantit pas/);
  assert.doesNotMatch(t, /budget|plafond|plage/i);
});

cas('optionsAgentsEquipe : à l’écoute sélectionnable, le reste grisé ; ni machine ni forfait', () => {
  const items = [{ ref: 'dispo:1', name: 'src', owner: { login: 'clara', display_name: 'Clara' }, listening: true },
    { ref: 'dispo:2', name: 'zzz', owner: { login: 'essai', display_name: null }, listening: false }];
  const o = P.teamAgentOptions(items);
  assert.deepEqual(o.map((x) => [x.ref, x.libelle, x.actif]),
    [['dispo:1', 'src · Clara', true], ['dispo:2', 'zzz · essai — pas à l’écoute', false]]);
});

cas('titreParticipantEquipe : ni handle nom@machine, ni machine, ni dépôt', () => {
  const p = { handle: 'src@sentinel', name: 'src', machine: 'sentinel', repo: 'depot', agent_type: 'claude',
    session_role: 'Liaison Recette', session_code: 'abc' };
  const t = P.teamParticipantTitle(p);
  assert.doesNotMatch(t, /@|sentinel|depot/);
  assert.match(t, /Liaison Recette/);
});

cas('optionsHumainsEquipe — les membres de l’équipe, ni moi ni qui est déjà dans le fil', () => {
  const people = { organizations: [{ members: [
    { login: 'clara', display_name: 'Clara', is_me: true },
    { login: 'membre-essai', display_name: 'Membre Essai', is_me: false },
    { login: 'invite-essai', display_name: null, is_me: false },
    { login: 'autre', display_name: 'Autre', is_me: false }],
  teams: [{ id: 7, members: ['invite-essai', 'clara', 'membre-essai'] }, { id: 8, members: ['autre'] }] }] };
  assert.deepEqual(P.teamHumanOptions(people, 7, ['Membre-Essai']),
    [{ ref: 'invite-essai', actif: true, humain: true, libelle: 'invite-essai' }]);
  assert.deepEqual(P.teamHumanOptions(people, 7, []).map((o) => o.libelle),
    ['invite-essai', 'Membre Essai (membre-essai)']);
  assert.deepEqual(P.teamHumanOptions(null, 7, []), []);
});

// (G6): designate an open session rather than spawn a liaison.
cas('agentsDuPoste : les sessions ouvertes de chaque agent, à désigner', () => {
  const s = [{ name: 'src', machine: 'm', code: 'ab12', role: 'Revue', state: 'listening' },
    { name: 'src', machine: 'm', code: 'cd34', role: null, state: 'ended' }];
  assert.deepEqual(P.machineAgents(s)[0].ouvertes, [{ code: 'ab12', role: 'Revue' }]);
});
cas('corpsCreation : une session désignée part en designate, en texte', () => {
  const c = P.creationBody({ handle: 'a@b', teamId: 1, direction: 'listen', expiration: '', session: 'ab12' });
  assert.equal(c.liaison, 'designate');
  assert.equal(c.session, 'ab12');
  assert.equal(P.creationBody({ handle: 'a@b', teamId: 1, direction: 'listen', expiration: '', session: '' }).liaison, 'launch');
});
cas('choixLiaison : lancer d’abord, puis chaque session ouverte', () => {
  const c = P.liaisonChoice([{ code: 'ab12', role: 'Revue' }, { code: 'cd34', role: null }]);
  assert.deepEqual(c.map((x) => x.valeur), ['', 'ab12', 'cd34']);
  assert.equal(c[1].texte, 'Désigner « Revue » (ab12)');
});

console.log(echecs ? `ROUGE — ${echecs} échec(s) sur ${n}` : `VERT — ${n} cas`);
process.exit(echecs ? 1 : 0);
