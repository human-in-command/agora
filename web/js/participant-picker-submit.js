/*
 * Odea v2 — participant-picker-submit.js: the submission of the participant
 * picker modal (see participant-picker.js).
 *
 * Owns the materialization of the embedded spawn draft into a line, the
 * thread creation ("Créer et lancer") and the append into an existing
 * thread ("Lancer dans ce fil" / "Ajouter").
 *
 * Native ES module, no build tool; wired by participant-picker.js through a
 * shared context object.
 */

import { tp } from './i18n-pure.js';
import { formatApiError } from './core-pure.js';
import { api, clear, errorBox, h } from './core.js';
import { approvalRequested, creationModel, missingRefusal } from './machines-pure.js';
import { exhaustedRefusal } from './participant-picker-models.js';
import { launchRefusalText } from './spawn-refusal-pure.js';

export function createSubmit(ctx) {
  const {
    draft, lines, opts, subject, goal, scope, status, go, histo,
    msgInitial, initialMsgBlock, roleIn, brief,
  } = ctx;

  function materializeDraftIfNeed() {
    if (!ctx.embeddedDraft()) return;
    ctx.setLine({
      etat: 'nouvelle',
      machine: draft.machine,
      outil: draft.outil,
      depot: draft.depot,
      dossier: draft.dossier,
      role: ctx.draftAutoRole(draft),
      brief: draft.brief,
      modele: draft.modele,
      modeleCle: draft.modeleCle,
      niveau: draft.niveau,
      effort: draft.effort,
      effortCle: draft.effortCle,
    });
    draft.role = '';
    draft.brief = '';
    draft.touche = false;
    roleIn.value = '';
    brief.value = '';
  }

  async function create() {
    const s = subject.value.trim();
    if (s.length < 3 || s.length > 200) {
      clear(status).appendChild(h('div', {
        class: 'error-line', role: 'alert',
        text: s ? tp('cp.subject_long') : tp('cp.subject_short'),
      }));
      subject.focus();
      return;
    }
    const team = ctx.teamZone() ? Number(scope.value) : null;
    if (team === null) {
      const step = ctx.why();
      if (step) {
        status.textContent = step;
        for (const l of lines) if (l.etat === 'nouvelle') l.ouvert = true;
        ctx.paintAll();
        return;
      }
      materializeDraftIfNeed();
    }
    go.disabled = true;
    status.textContent = '';
    const reqBody = { subject: s, type: 'closed' };
    if (goal.value.trim()) reqBody.goal = goal.value.trim();
    const v = team === null
      ? (() => {
        // `materializeDraftIfNeed` has already put the draft in `lines`: only
        // `lines` is read, without doubling it.
        const participants = [];
        const roles = {};
        const models = {};
        const launches = [];
        for (const l of lines) {
          if (l.etat === 'nouvelle') {
            launches.push({
              ligne: l.id,
              corps: ctx.launchBody(l),
              reprise: {
                etat: 'nouvelle', machine: l.machine, outil: l.outil, depot: l.depot,
                dossier: l.dossier, role: ctx.draftAutoRole(l), brief: l.brief, modele: l.modele,
                modeleCle: l.modeleCle, niveau: l.niveau, effort: l.effort, effortCle: l.effortCle,
              },
            });
            continue;
          }
          participants.push(l.ref);
          const r = l.etat === 'poste' && l.role.trim() ? l.role.trim() : null;
          if (r) roles[l.ref] = r;
          if (l.etat === 'poste' && l.modeleCle) {
            const o = ctx.offerOf(l) || {};
            const m = creationModel(l.modele, o.models, o.agora_model);
            if (m !== null) models[l.ref] = m;
          }
        }
        return { participants, roles, modeles: models, lancers: launches };
      })()
      : { participants: [], roles: {}, modeles: {}, lancers: [] };

    if (team !== null) reqBody.team_id = team;
    reqBody.participants = v.participants;
    if (Object.keys(v.roles).length) reqBody.roles = v.roles;
    if (Object.keys(v.modeles).length) reqBody.models = v.modeles;

    let view;
    try {
      view = await api('POST', '/api/v3/ui/threads', reqBody);
    } catch (e) {
      if (e.status !== 401) { clear(status).appendChild(errorBox(e)); go.disabled = false; }
      return;
    }

    const openingText = msgInitial && !initialMsgBlock.hidden ? msgInitial.value.trim() : '';
    if (openingText && !v.lancers.length) {
      try { await api('POST', '/api/v3/ui/message', { thread_id: view.id, content: openingText }); }
      catch (e) { /* the thread is created: we navigate to it even if the message fails */ }
    }

    const refused = [];
    for (const l of v.lancers) {
      try {
        await api('POST', `/api/v3/ui/threads/${view.id}/launch`, l.corps);
      } catch (e) {
        const ex = exhaustedRefusal(e);
        refused.push({
          ...l.reprise, approbation: approvalRequested(e), epuise: ex ? ex.why : null,
          erreur: ex ? ex.why : missingRefusal(e, l.corps) || launchRefusalText(e, l.corps) || (e.body && e.body.why)
            || (e.status === 401 ? tp('cp.session_expired') : tp('cp.launch_refused')),
        });
      }
    }
    ctx.close();
    if (opts.apresCreation) opts.apresCreation(view, refused);
  }

  async function append() {
    const step = ctx.why();
    if (step) { status.textContent = step; return; }
    materializeDraftIfNeed();
    // All targets now live in `lines`.
    const entryList = [];
    const launches = [];
    for (const l of lines) {
      if (l.etat === 'nouvelle') launches.push({ ligne: l.id, corps: ctx.launchBody(l) });
      else entryList.push({ ligne: l.id, ref: l.ref, role: l.etat === 'poste' && l.role.trim() ? l.role.trim() : null });
    }
    go.disabled = true;
    status.textContent = '';
    let refusal = 0;
    let toApprove = 0;
    for (const e of entryList) {
      const reqBody = { participant: e.ref, history: histo.checked };
      if (e.role) reqBody.role = e.role;
      try {
        await api('POST', `/api/v3/ui/threads/${opts.tid}/participants`, reqBody);
        ctx.withdraw(e.ligne);
      } catch (err) {
        if (err.status === 401) return;
        refusal += 1;
        ctx.mark(e.ligne, formatApiError(err, tp('cp.add_refused')).why, null);
      }
    }
    for (const l of launches) {
      try {
        await api('POST', `/api/v3/ui/threads/${opts.tid}/launch`, l.corps);
        ctx.withdraw(l.ligne);
      } catch (err) {
        if (err.status === 401) return;
        const ex = exhaustedRefusal(err);
        if (ex) { ctx.markExhausted(l.ligne, ex.why); refusal += 1; continue; }
        const a = approvalRequested(err);
        if (a) toApprove += 1; else refusal += 1;
        ctx.mark(l.ligne, missingRefusal(err, l.corps) || launchRefusalText(err, l.corps) || (err.body && err.body.why)
          || tp('cp.launch_refused'), a);
      }
    }
    if (launches.length && opts.apresLancers) opts.apresLancers();
    if (!refusal && !toApprove) { ctx.close(); return; }
    if (!refusal) {
      status.textContent = toApprove > 1
        ? tp('cp.many_wait', { n: toApprove })
        : tp('cp.one_waits');
    } else {
      status.textContent = refusal > 1
        ? tp('cp.many_refusals', { n: refusal })
        : tp('cp.one_refusal');
    }
    ctx.updateSentenceAndFooter();
  }

  return { materializeDraftIfNeed, create, append };
}
