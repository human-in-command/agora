/*
 * Odea v2 — the user's interface, network-one-to-one.js:
 * the 1:1 thread opened by double click on a session in the Network view: the dialog and the
 * proposal to start one. Owner of the open dialog (`oneDialogForOne`) and of the pending
 * proposal (`oneForProgressInOne`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, HUMAN_TYPE, all, api, clear, doSessionName, errorBox, h, navigate, sessionAddress } from './core.js';
import { current } from './state.js';
import { graph } from './network-graph.js';
import { hideTip } from './network-tips.js';
import { humLabel } from './network-names.js';
import { localizeServerText, tp } from './i18n-pure.js';

// -- thread with a session by double click ----------------------
//
// "When I double click an agent in the 3D view, I can open a new 1:1 thread with it."
// Everything plays per session: the targeted ball is ONE session, and it is that one invited
// (`participants`: `handle#code`), not the whole agent: before, the gesture on a new session
// led to the 1:1 of another session of the same agent. The thread leaves in the human's name
// through the interface door POST /api/v3/ui/threads (creator the user, composer active on
// arrival); an existing open 1:1 with that session leads there without creating anything: a
// duplicate is not justified.

let oneDialogForOne = null;   // the open card, if any

export function closeDialogOneForOne() {
  if (!oneDialogForOne) return;
  oneDialogForOne.remove();
  oneDialogForOne = null;
}

/**
 * The open 1:1 thread with this session, if it exists: exactly two participants: a human and
 * it (its code). Without code (a session from before codes), the agent-level participant.
 * The inventory comes from GET /api/v3/threads (the Network view only knows the period): one
 * read at gesture time, never in background.
 */
async function oneToOneThread(s) {
  const r = await all('/api/v3/threads?state=open');
  return (r.items || []).find((t) => {
    const ps = t.participants || [];
    return ps.length === 2
      && ps.some((p) => p.agent_type === HUMAN_TYPE)
      && ps.some((p) => p.agent_type !== HUMAN_TYPE && p.handle === s.agent_handle
        && (s.code ? p.session_code === s.code : !p.session_code));
  }) || null;
}

/**
 * The double click resolved into a session: the existing open 1:1 leads there, else the
 * subject dialog. An unreadable inventory does not block the gesture: the dialog opens
 * anyway (and the server keeps its refusals). A second gesture during the read relaunches
 * nothing.
 */
let oneForProgressInOne = false;
export async function oneProposeForOne(s) {
  if (!s || !s.agent_handle || oneForProgressInOne) return;
  oneForProgressInOne = true;
  let existing = null;
  try { existing = await oneToOneThread(s); }
  catch (e) { if (e.status === 401) { oneForProgressInOne = false; return; } }
  oneForProgressInOne = false;
  if (current !== 'reseau') return;   // gone in the meantime
  if (existing) { navigate(`/threads/${existing.id}`); return; }
  openDialogOneForOne(s);
}

/**
 * The thread dialog: a sober card placed on the scene, same family as the thread panels
 * (section title, one-line input, actions): no modal window, the front end has none.
 * Proposed subject "<human> ↔ <session name> · <repository>", editable; confirmation posts
 * /api/v3/ui/threads (v3) and navigates to the created thread. An ended session will read nothing:
 * the card says so, the button stays off. What would prevent waking it (no handoff)
 * shows before sending. Escape or Cancel close; a double click on another ball replaces the
 * target.
 */
function openDialogOneForOne(s) {
  closeDialogOneForOne();
  dispatchEvent(new Event('odea:network-one2one'));
  const name = doSessionName(s);
  const address = sessionAddress(s);
  const terminated = s.state === 'ended';
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '200',
    value: `${humLabel((graph.humains || [])[0]) || tp('net.me')} ↔ ${name}`,
    placeholder: tp('net.one2one_ph'), 'aria-label': tp('net.one2one_aria') });
  const open = h('button', { class: 'btn primary', type: 'button', text: tp('net.open_thread_btn') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('presets.cancel') });
  if (terminated) { open.disabled = true; input.disabled = true; }
  const card = h('div', { class: 'one2one card', role: 'dialog',
    'aria-label': tp('net.one2one_dlg_aria', { nom: name }) },
    h('div', { class: 'section-title' }, h('span', { text: tp('net.one2one_title', { nom: name }) }),
      h('span', { class: 'sub', text: tp('net.one2one_len') })),
    input,
    terminated ? h('div', { class: 'warn-line',
      text: tp('net.one2one_ended') })
      : s.warning ? h('div', { class: 'warn-line', text: localizeServerText(s.warning) }) : null,
    h('div', { class: 'cmp-act' },
      terminated ? null : h('span', { class: 'cmp-hint', text: tp('net.one2one_hint', { adresse: address }) }),
      h('span', { class: 'pt-fill' }), cancel, open),
    status);
  oneDialogForOne = card;
  hideTip();   // the tap tooltip (finger) would pass under the card
  $('#graph-wrap').appendChild(card);
  if (!terminated) { input.focus(); input.select(); } else cancel.focus();
  cancel.addEventListener('click', closeDialogOneForOne);
  card.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') closeDialogOneForOne();
  });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); open.click(); }
  });
  open.addEventListener('click', async () => {
    if (open.disabled) return;
    const subject = input.value.trim();
    // Empty or too short: local message, nothing leaves: maxlength bounds typing length,
    // this guard covers the rest (scripted paste).
    if (subject.length < 3 || subject.length > 200) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
        text: subject ? tp('net.one2one_too_long')
          : tp('net.one2one_too_short') }));
      input.focus();
      return;
    }
    open.disabled = true;
    try {
      // the targeted session, by its address (`participants` accepts `handle#code`); without
      // code, the agent.
      const body = s.code ? { subject: subject, participants: [address] }
        : { subject: subject, agent: s.agent_handle };
      const view = await api('POST', '/api/v3/ui/threads', body);
      closeDialogOneForOne();
      navigate(`/threads/${view.id}`);
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      open.disabled = false;
    }
  });
}
