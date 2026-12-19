/*
 * Odea v2 — thread-panels.js:
 * Open-thread header controls and action panels: back button, `...` actions menu, unusual
 * closing banners, close/reopen/rename/access/open-to-team/join/goal panels.
 *
 * Native ES module, no build tool; imports thread-prefs.js and thread-rail.js only.
 */

import { $, $$, api, clear, errorBox, h, navigate } from './core.js';
import { accessAction, accessBody } from './access-pure.js';
import { tn, tp } from './i18n-pure.js';
import { openLabel } from './one-to-one-thread-pure.js';
import { orphelinesEndPropose } from './participants.js';
import { ic, iTakePart } from './thread-prefs.js';
import { agentInline, closeRail, openRail, sheetInRail } from './thread-rail.js';

export function backButton() {
  return h('button', { class: 'thread-back', type: 'button', 'aria-label': tp('fil.back_to_threads'),
    title: tp('fil.back_to_threads'), onclick: () => { navigate('/threads'); } }, ic('retour'));
}

function closeMenusThreadOpen() {
  $$('.thread-act-menu .menu-pop:not([hidden])').forEach((pop) => {
    pop.hidden = true;
    const btn = pop.previousElementSibling;
    if (btn) btn.setAttribute('aria-expanded', 'false');
  });
}

document.addEventListener('click', (ev) => {
  if (/** @type {Element} */ (ev.target).closest('.thread-act-menu')) return;
  closeMenusThreadOpen();
});
document.addEventListener('keydown', (ev) => {
  if (ev.key !== 'Escape') return;
  const pop = $('.thread-act-menu .menu-pop:not([hidden])');
  const btn = pop && pop.previousElementSibling;
  closeMenusThreadOpen();
  if (btn) btn.focus();
  else closeRail($('.thread-rail.ouvert'), true);
});

/** The thread "..." menu (and its relayed rail actions list below 1200 px). */
export function actionsMenu(id, rail, items) {
  const buttons = [...items.filter(Boolean).map((it) => it.bouton)];
  const btn = h('button', { class: 'menu-btn small', type: 'button',
    'aria-haspopup': 'true', 'aria-expanded': 'false', title: tp('fil.thread_menu_tip') },
  ic('points'));
  rail.__menuBtn = btn;
  const pop = h('div', { class: 'menu-pop', role: 'menu', hidden: true }, ...buttons);
  btn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (sheetInRail()) {
      closeMenusThreadOpen();
      if (rail.classList.contains('ouvert')) closeRail(rail); else openRail(rail);
      return;
    }
    const opens = pop.hidden;
    closeMenusThreadOpen();
    pop.hidden = !opens;
    btn.setAttribute('aria-expanded', String(opens));
  });
  pop.addEventListener('click', (ev) => {
    if (ev.target.closest('button')) { pop.hidden = true; btn.setAttribute('aria-expanded', 'false'); }
  });
  const actionsList = h('div', { class: 'card rail-actions', role: 'group', 'aria-label': tp('fil.actions_aria') },
    buttons.map((b) => {
      const g = h('button', { class: `rail-action ${b.classList.contains('fermer') ? 'danger' : ''}`,
        type: 'button', hidden: b.hidden, onclick: () => { closeRail(rail); b.click(); } },
      h('span', { text: b.textContent }));
      if (b.classList.contains('acces')) {
        new MutationObserver(() => { g.hidden = b.hidden; g.firstChild.textContent = b.textContent; })
          .observe(b, { attributes: true, attributeFilter: ['hidden'], childList: true, characterData: true, subtree: true });
      }
      return g;
    }));
  return { el: h('div', { class: 'menu-wrap thread-act-menu' }, btn, pop), gestes: actionsList };
}

function closedByOther(t) {
  return h('div', { class: 'warn-banner', role: 'note' },
    h('span', { class: 'why', text: tp('fil.closed_by_other') }),
    h('span', null, tp('fil.closed_by_prefix'), agentInline(t.closed_by),
      tp('fil.closed_by_middle'), agentInline(t.created_by), tp('fil.closed_by_suffix')));
}

function closedByOperator(t) {
  const who = t.created_by ? [agentInline(t.created_by), tp('fil.operator_tail')] : [''];
  return h('div', { class: 'warn-banner', role: 'note' },
    h('span', { class: 'why', text: tp('fil.closed_by_operator') }),
    h('span', null, tp('fil.operator_text'), t.created_by ? ' — ' : '.', ...who));
}

/** The unusual closing banner, if there is one. */
export function closingBanner(t) {
  if (t.closed_by_creator === false) return closedByOther(t);
  if (t.closed_reason === 'operator') return closedByOperator(t);
  return null;
}

function waitingBox(pending, send) {
  const n = pending.length;
  const sameWhen = h('button', { class: 'btn danger', type: 'button', text: tp('fil.close_anyway') });
  sameWhen.addEventListener('click', () => send(sameWhen, true));
  return h('div', { class: 'error-line', role: 'alert' },
    tn('fil.n_requests_waiting', n),
    h('ul', { class: 'waiting-list' }, pending.map((a) => h('li', null,
      tp('fil.request_line', { n: a.request_id, qui: (a.recipients || []).join(', ') })))),
    h('div', { class: 'faint', text: tp('fil.close_anyway_hint') }),
    h('div', { class: 'cmp-act' }, h('span', { class: 'pt-fill' }), sameWhen));
}

/** The "Close thread" action panel (handles 409 pending_requests confirmation). */
export function closePanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    placeholder: tp('fil.close_ph'),
    'aria-label': tp('fil.close_aria') });
  const close = h('button', { class: 'btn danger', type: 'button', text: tp('fil.close_thread') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.close_thread') }),
      h('span', { class: 'sub', text: tp('fil.conclusion_optional') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('fil.close_hint') }),
      h('span', { class: 'pt-fill' }), cancel, close),
    status);
  const button = h('button', { class: 'chip fermer', type: 'button', text: tp('fil.close_thread'),
    title: tp('fil.close_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); close.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  const send = async (btn, confirm) => {
    const conclusion = input.value.trim();
    btn.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/close`,
        confirm ? { conclusion, confirm: true } : { conclusion });
      orphelinesEndPropose(t);
    } catch (e) {
      if (e.status === 409 && e.body && e.body.error === 'pending_requests') {
        clear(status).appendChild(waitingBox(e.body.pending || [], send));
      } else if (e.status !== 401) clear(status).appendChild(errorBox(e));
      btn.disabled = false;
    }
  };
  close.addEventListener('click', () => send(close, false));
  return { bouton: button, panneau: panel };
}

/** "Open to <team>" irreversible confirmation panel for hidden 1-1 liaison threads. */
export function openToTeamPanel(t) {
  const label = openLabel(t);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const open = h('button', { class: 'btn danger', type: 'button', text: label });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const team = (t.team && t.team.name) || tp('msg.the_team');
  const panel = h('div', { class: 'close-panel card confirm', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: label }),
      h('span', { class: 'sub', text: tp('fil.irreversible') })),
    h('p', { class: 'cmp-hint', text: tp('fil.open_to_team_hint', { equipe: team }) }),
    h('div', { class: 'cmp-act' }, h('span', { class: 'pt-fill' }), cancel, open),
    status);
  const button = h('button', { class: 'chip ghost', type: 'button', text: label,
    title: tp('fil.open_to_team_tip', { equipe: team }) });
  button.addEventListener('click', () => {
    panel.hidden = !panel.hidden;
    if (!panel.hidden) open.focus(); else clear(status);
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  open.addEventListener('click', async () => {
    open.disabled = true;
    try {
      await api('POST', `/api/v3/ui/threads/${t.id}/open-to-team`, { confirm: true });
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      open.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/** "Reopen thread" action panel for closed threads. */
export function reopenPanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    placeholder: tp('fil.reopen_ph'),
    'aria-label': tp('fil.reopen_aria') });
  const reopen = h('button', { class: 'btn primary', type: 'button', text: tp('fil.reopen_thread') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.reopen_thread') }),
      h('span', { class: 'sub', text: tp('fil.reason_required') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('fil.reopen_hint') }),
      h('span', { class: 'pt-fill' }), cancel, reopen),
    status);
  const button = h('button', { class: 'chip rouvrir', type: 'button', text: tp('fil.reopen'),
    title: tp('fil.reopen_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); reopen.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  reopen.addEventListener('click', async () => {
    const reason = input.value.trim();
    if (!reason) { input.focus(); return; }
    reopen.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/reopen`, { reason });
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      reopen.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/** "Rename" action panel for non-archived threads. */
export function renamePanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '200',
    value: t.subject, placeholder: tp('fil.rename_ph'),
    'aria-label': tp('fil.new_title_aria') });
  const rename = h('button', { class: 'btn primary', type: 'button', text: tp('fil.rename') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.rename_thread') }),
      h('span', { class: 'sub', text: tp('fil.chars_3_200') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('fil.rename_hint') }),
      h('span', { class: 'pt-fill' }), cancel, rename),
    status);
  const button = h('button', { class: 'chip rename', type: 'button', text: tp('fil.rename'),
    title: tp('fil.rename_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); input.select(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); rename.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  rename.addEventListener('click', async () => {
    const subject = input.value.trim();
    if (!subject) { input.focus(); return; }
    rename.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/rename`, { subject });
      input.value = subject;
      input.defaultValue = subject;
      cancel.click();
      rename.disabled = false;
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      rename.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/** Thread access toggle panel ("Switch to free" / "Switch to invitation"). */
export function panelAccess(t) {
  let action = accessAction(t);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const confirm = h('button', { class: 'btn primary', type: 'button', text: tp('fil.open_access') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const sentence = h('span', { class: 'cmp-hint' });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.access_title') })),
    h('div', { class: 'cmp-act' }, sentence, h('span', { class: 'pt-fill' }), cancel, confirm),
    status);
  const button = h('button', { class: 'chip acces', type: 'button' });
  const update = (fresh) => {
    action = accessAction(fresh);
    button.hidden = !action;
    if (action) {
      button.textContent = action.libelle;
      button.title = action.cible === 'free'
        ? tp('fil.access_free_tip') : tp('fil.access_invite_tip');
      confirm.textContent = action.libelle;
      sentence.textContent = action.confirmation || '';
    } else panel.hidden = true;
  };
  const change = async () => {
    if (!action) return;
    confirm.disabled = true;
    try {
      await api('PUT', `/api/v3/ui/threads/${t.id}/access`, accessBody(action.cible));
      panel.hidden = true; clear(status);
    } catch (e) {
      panel.hidden = false; sentence.textContent = '';
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
    confirm.disabled = false;
  };
  button.addEventListener('click', () => {
    if (!action) return;
    clear(status);
    if (!action.confirmation) { change(); return; }
    if (panel.hidden) { panel.hidden = false; confirm.focus(); } else cancel.click();
  });
  confirm.addEventListener('click', change);
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  panel.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') cancel.click(); });
  update(t);
  return { bouton: button, panneau: panel, maj: update };
}

/** "Join thread" chip for open threads where the human is not yet participating. */
export function joinChip(t, col) {
  if (t.state !== 'open') return null;
  if (iTakePart(t)) return null;
  const b = h('button', { class: 'chip attach', type: 'button', text: tp('fil.join'),
    title: tp('fil.join_tip') });
  b.addEventListener('click', async () => {
    b.disabled = true;
    try {
      await api('POST', `/api/v3/ui/threads/${t.id}/join`);
    } catch (e) {
      if (e.status !== 401) {
        b.disabled = false;
        const head = $('.thread-head', col);
        if (head) head.after(errorBox(e));
      }
    }
  });
  return b;
}

/** "Set goal" / "Edit goal" action panel for non-archived threads. */
export function goalPanel(t) {
  const modify = Boolean(t.goal);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    value: t.goal || '', placeholder: tp('fil.goal_ph'),
    'aria-label': tp('fil.new_goal_aria') });
  const putDown = h('button', { class: 'btn primary', type: 'button', text: tp(modify ? 'fil.edit' : 'fil.set') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp(modify ? 'fil.edit_goal_thread' : 'fil.set_goal_thread') }),
      h('span', { class: 'sub', text: tp('fil.chars_1_300') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('fil.goal_hint') }),
      h('span', { class: 'pt-fill' }), cancel, putDown),
    status);
  const button = h('button', { class: 'goal-edit-btn chip poser', type: 'button',
    text: modify ? '✎' : '+ ' + tp('fil.set'),
    'aria-label': modify ? tp('fil.edit_goal_thread') : tp('fil.set_goal_aria'),
    title: modify ? tp('fil.edit_goal_tip') : tp('fil.set_goal_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); input.select(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); putDown.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  putDown.addEventListener('click', async () => {
    const text = input.value.trim();
    if (!text || text.length > 300) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
        text: tp(text ? 'fil.goal_too_long' : 'fil.goal_empty') }));
      input.focus();
      return;
    }
    putDown.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/goal`, { goal: text });
      input.value = text;
      input.defaultValue = text;
      cancel.click();
      putDown.textContent = tp('fil.edit');
      button.textContent = '✎';
      button.title = tp('fil.edit_goal_tip');
      button.setAttribute('aria-label', tp('fil.edit_goal_thread'));
      putDown.disabled = false;
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      putDown.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}
