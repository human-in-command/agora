/*
 * Agora v2 — thread-permission.js: the permission a thread session is waiting for, shown above
 * the composer while the blockage lasts (docs/conception-permissions.md § 8).
 *
 * The case: a session stayed 1 h 50 on a permission; the human wrote "I allow you" in the
 * thread (a session stopped on a permission does not read its thread), then clicked "Seen"
 * on the "For You" card. So the thread says it itself, and says it while the session waits.
 *
 * Data: `GET /api/v3/ui/threads/{id}/permissions` (the reader's sessions, those of the thread
 * only), reread at the thread heartbeat. Answer: the permission door, `POST
 * /api/v3/ui/permissions/{id}/answer`, same guards (once, fingerprint of the displayed input,
 * never "always"). Pure rules: permission-pure.js.
 */

import { sessionAddress, ago, api, clear, errorBox, h, doSessionName } from './core.js';
import { inputFields, threadKey, threadCommand, threadInstruction, answerBody, isRequest, buttonsState,
  threadLine, minutesLeft, errorText, doneText } from './permission-pure.js';
import { tp } from './i18n-pure.js';

const expanded = new Set();   // ids of the requests whose input is unfolded
const doneValue = new Map();    // id -> accepted decision ("transmitted" until it leaves)

/**
 * Reads what the thread must display; null if the read fails (the next tick will reread).
 */
export function readPermissionsThread(tid, opts) {
  return api('GET', `/api/v3/ui/threads/${tid}/permissions`, undefined, opts)
    .then((r) => (r && r.items) || [])
    .catch(() => null);
}

/**
 * The full input, unfoldable: one block per field, the text as is (the real line breaks of a
 * command).
 */
function expandableEntry(p) {
  const fields = inputFields(p.input, p.tool);
  return h('details', { class: 'pt-permission-entry' },
    h('summary', { text: tp('perm.full_input') }),
    ...fields.map((c) => h('div', { class: 'pt-permission-champ' },
      c.nom ? h('div', { class: 'pt-permission-field-name', text: c.nom }) : null,
      h('pre', { class: 'pt-permission-cmd', text: c.texte }))));
}

/**
 * The actions of a request, shared by "For You" (for-you.js) and the thread banner: the
 * unfoldable input, Allow (or "Read the whole command" while a cut command is not unfolded)
 * / Deny and its reason, the readable notice in place of Allow when the input is cut, the
 * state line. `deplies` and `faites`: the state kept from one refresh to the next, specific
 * to each view.
 */
export function requestActions(p, expanded, doneValue) {
  const stat = h('div', { class: 'pt-qstat' });
  const notice = h('p', { class: 'pt-permission-notice' });
  const reason = h('input', { class: 'pt-permission-reason', type: 'text', maxlength: '500',
    placeholder: tp('perm.deny_reason_ph'), 'aria-label': tp('perm.deny_reason_aria') });
  const bAut = h('button', { class: 'btn primary', type: 'button', text: tp('perm.allow') });
  const bRef = h('button', { class: 'btn danger', type: 'button', text: tp('perm.deny') });
  const details = expandableEntry(p);
  let inFlight = false;
  let action = 'allow';
  const paint = () => {
    const done = doneValue.get(p.id);
    const e = buttonsState(p, { deplie: expanded.has(p.id), enVol: inFlight || !!done });
    action = e.autoriser.geste;
    bAut.hidden = !e.autoriser.visible;
    bAut.disabled = !e.autoriser.actif;
    bAut.textContent = e.autoriser.libelle;
    bRef.hidden = !e.refuser.visible;
    bRef.disabled = !e.refuser.actif;
    reason.hidden = !e.refuser.visible;
    reason.disabled = !e.refuser.actif;
    notice.textContent = done ? doneText(done) : e.avis;
    notice.hidden = !notice.textContent;
  };
  const send = async (decision) => {
    inFlight = true;
    paint();
    clear(stat);
    try {
      await api('POST', `/api/v3/ui/permissions/${p.id}/answer`, answerBody(p, decision, reason.value));
      doneValue.set(p.id, decision);
    } catch (e) {
      if (e.status !== 401) {
        const t = errorText(e.body && e.body.error);
        stat.appendChild(t ? h('div', { class: 'error-line', role: 'alert', text: t }) : errorBox(e));
      }
    }
    inFlight = false;
    paint();
  };
  bAut.addEventListener('click', () => {
    if (action === 'deplier') {
      details.open = true; // the "toggle" repaints: Allow takes the place
      details.scrollIntoView({ block: 'nearest' });
      return;
    }
    send('allow');
  });
  bRef.addEventListener('click', () => send('deny'));
  details.open = expanded.has(p.id);
  details.addEventListener('toggle', () => {
    if (details.open) expanded.add(p.id); else expanded.delete(p.id);
    paint();
  });
  paint();
  return { details, gestes: h('div', { class: 'pt-compact-actions' }, bAut, bRef, reason), avis: notice, stat };
}

function actionsList(p) {
  const g = requestActions(p, expanded, doneValue);
  return [g.details, g.gestes, g.avis, g.stat];
}

function card(p) {
  const request = isRequest(p);
  const cmd = threadCommand(p);
  const desc = request && p.description && p.description !== cmd ? p.description : '';
  const instruction = threadInstruction(p);
  const remainder = request ? minutesLeft(p, Date.now()) : null;
  return h('div', { class: 'card pt-compact pt-permission thread-permission',
    dataset: { aid: String(p.id), cle: threadKey(p) }, role: 'status' },
    h('p', { class: 'pt-compact-line' },
      h('span', { class: 'pt-compact-name', text: doSessionName(p), title: sessionAddress(p) }),
      ` ${threadLine(p)}`),
    cmd ? h('pre', { class: 'pt-permission-cmd', text: cmd }) : null,
    desc ? h('p', { class: 'pt-compact-line faint', text: desc }) : null,
    ...(request && (p.options || []).length ? actionsList(p) : []),
    instruction ? h('p', { class: 'pt-compact-line faint', text: instruction }) : null,
    h('div', { class: 'pt-qmeta', text: tp('perm.waiting_since', { ago: ago(p.since) })
      + (remainder === null ? '' : tp('perm.timeout_terminal', { min: remainder })) }));
}

/** The zone, empty and hidden while no thread session is waiting. */
export function threadPermissionsZone() {
  return h('div', { class: 'thread-permissions', hidden: true, 'aria-live': 'polite' });
}

/**
 * Places the list read: an input whose key has not changed stays in place (typed reason,
 * unfolded input, "transmitted" survive the heartbeat); others redraw, parties leave. `null`
 * (failed read): nothing moves.
 */
export function setPermissionsThread(zone, items) {
  if (!zone || !items) return;
  const before = new Map([...zone.children].map((el) => [el.dataset.cle, el]));
  const keep = new Set(items.map(threadKey));
  for (const [key, el] of before) if (!keep.has(key)) el.remove();
  let previousEntry = null;
  for (const p of items) {
    const key = threadKey(p);
    const el = before.get(key) || card(p);
    if (previousEntry ? previousEntry.nextSibling !== el : zone.firstChild !== el) {
      zone.insertBefore(el, previousEntry ? previousEntry.nextSibling : zone.firstChild);
    }
    previousEntry = el;
  }
  const ids = new Set(items.map((p) => p.id));
  for (const id of [...doneValue.keys()]) if (!ids.has(id)) doneValue.delete(id);
  zone.hidden = items.length === 0;
}
