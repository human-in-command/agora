/*
 * Odea v2 — the user's interface, secret.js:
 * entrusting a secret to the agents of a thread: the "Secret" button (padlock) of the
 * composer, its panel (masked field, optional visible note) and the rendering of the message
 * announcing it ("Secret entrusted by …", the note, the state). Pure rules: secret-pure.js.
 *
 * The secret only lives in the masked field, while sending: never in the thread draft
 * (localStorage), never redisplayed; the field is emptied as soon as the send succeeded, or
 * on cancel. The server returns it nowhere.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { api, clear, copyText, errorBox, h, svgIcon } from './core.js';
import {
  activeHumanSecrets,
  fieldAttributes,
  humanSecretsSignature,
  maskedSecretDisplay,
  NOTE_MAX,
  refusalBeforeSend,
  remainingTtlLabel,
  secretAuthorLabel,
  secretState,
  withoutLockEmoji,
} from './secret-pure.js';

const TRACES = {
  cadenas: ['M3.5 7h9a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1z',
    'M5 7V5a3 3 0 0 1 6 0v2'],
  cle: ['M5.5 8a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5z', 'M7.3 9.2 13 3.5', 'M11 5.5l1.5 1.5',
    'M9.3 7.2l1.2 1.2'],
  eye: ['M1.5 8s2.5-4.5 6.5-4.5S14.5 8 14.5 8s-2.5 4.5-6.5 4.5S1.5 8 1.5 8z',
    'M8 10a2 2 0 1 0 0-4 2 2 0 0 0 0 4z'],
  eyeOff: ['M2 2l12 12', 'M6.6 6.6a2 2 0 0 0 2.8 2.8',
    'M4 4.8C2.4 6 1.5 8 1.5 8s2.5 4.5 6.5 4.5c1.2 0 2.3-.4 3.2-1',
    'M10.8 4.1C10 3.7 9 3.5 8 3.5c-.7 0-1.4.1-2 .3', 'M14.5 8s-.7 1.3-2 2.5'],
  copy: ['M5.5 5.5h7a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1z',
    'M3.5 10.5h-1a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1h7a1 1 0 0 1 1 1v1'],
  trash: ['M3 4.5h10', 'M6 4.5V3a1 1 0 0 1 1-1h2a1 1 0 0 1 1 1v1.5',
    'M4.5 4.5l.7 8.5a1 1 0 0 0 1 .9h3.6a1 1 0 0 0 1-.9l.7-8.5'],
};
/** A line icon, text color (no more yellow emoji). */
function icon(kind) {
  return svgIcon(TRACES[kind], { viewBox: '0 0 16 16', size: 14, className: 'ic-secret ic-' + kind, strokeWidth: 1.3 });
}
const CSS_HIDING = typeof CSS !== 'undefined' && CSS.supports
  && CSS.supports('-webkit-text-security', 'disc');

/**
 * The "Secret" button and its panel, for the composer of thread `tid`. Returns `{ bouton,
 * panneau }`.
 */
export function zoneSecret(tid) {
  const status = h('div', { class: 'cmp-secret-stat', role: 'status' });
  // by default the browser does not offer to save the secret (text field masked in CSS,
  // outside any `form`); the key allows it for this send only. The secret stays masked in
  // both cases.
  const field = h('input', { class: 'cmp-secret-field',
    'aria-label': tp('secret.aria'), placeholder: tp('secret.ph') });
  const key = h('button', { class: 'btn cmp-secret-key', type: 'button', 'aria-pressed': 'false',
    title: tp('secret.save_tip'),
    'aria-label': tp('secret.save_aria') }, icon('cle'));
  const adjust = (allow) => {
    for (const a of ['data-lpignore', 'data-1p-ignore', 'data-bwignore', 'data-form-type']) field.removeAttribute(a);
    const at = fieldAttributes(allow, CSS_HIDING);
    for (const [k, v] of Object.entries(at)) field.setAttribute(k, v);
    field.classList.toggle('masque', at.type === 'text');
    key.setAttribute('aria-pressed', allow ? 'true' : 'false');
    key.classList.toggle('on', allow);
  };
  adjust(false);
  key.addEventListener('click', () => { adjust(key.getAttribute('aria-pressed') !== 'true'); field.focus(); });
  const note = h('input', { class: 'cmp-secret-note', type: 'text', maxlength: String(NOTE_MAX),
    'aria-label': tp('secret.note_aria'),
    placeholder: tp('secret.note_ph') });
  const entrust = h('button', { class: 'btn primary', type: 'button', text: tp('secret.entrust') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'cmp-secret', hidden: true },
    h('div', { class: 'cmp-secret-title' }, icon('cadenas'), tp('secret.entrust_title')),
    h('div', { class: 'cmp-secret-line' }, field, key), note,
    h('div', { class: 'faint cmp-secret-help',
      text: tp('secret.help') }),
    h('div', { class: 'cmp-secret-act' }, entrust, cancel), status);
  const button = h('button', { class: 'btn cmp-secret-btn', type: 'button',
    'aria-expanded': 'false', title: tp('secret.button_tip') },
    icon('cadenas'), ' Secret');

  const close = () => {
    field.value = '';
    note.value = '';
    adjust(false);   // the key only holds for one send
    clear(status);
    panel.hidden = true;
    button.setAttribute('aria-expanded', 'false');
  };
  button.addEventListener('click', () => {
    if (!panel.hidden) { close(); return; }
    panel.hidden = false;
    button.setAttribute('aria-expanded', 'true');
    field.focus();
  });
  cancel.addEventListener('click', close);
  field.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); entrust.click(); }
    if (ev.key === 'Escape') close();
  });
  entrust.addEventListener('click', async () => {
    const refusal = refusalBeforeSend(field.value, note.value);
    if (refusal) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert', text: refusal }));
      return;
    }
    entrust.disabled = true;
    try {
      const body = { secret: field.value };
      if (note.value.trim()) body.note = note.value;
      await api('POST', `/api/v3/ui/threads/${tid}/secrets`, body);
      close(); // the masked message arrives first through the action signal
    } catch (e) {
      // The server's error body never copies the secret.
      clear(status).appendChild(errorBox(e));
    } finally {
      entrust.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/**
 * The state under the message (class `secret-etat`), to replace when the thread digest
 * changes it.
 */
export function stateSecretEl(s) {
  const t = secretState(s);
  const erased = !!(s && (s.state === 'erased' || s.etat === 'efface'));
  return t ? h('div', { class: 'secret-state' + (erased ? ' efface' : ''), text: t }) : null;
}

/**
 * The body of a message announcing a secret: the thread text (masked) and the state of
 * delivery.
 */
export function secretEl(m) {
  return h('div', { class: 'msg-body msg-secret-conf' },
    h('div', { class: 'secret-title' }, icon('cadenas'), ' ' + withoutLockEmoji(m.content)),
    stateSecretEl(m.secret));
}

// -- Agent -> Human encrypted ephemeral secrets ------------------------------------------

/**
 * Fetches available agent-to-human secrets for thread `tid`. Returns null on error
 * (including 404 on older servers) so the caller leaves the UI untouched.
 */
export function readHumanSecretsThread(tid, opts) {
  return api('GET', `/api/v3/ui/threads/${tid}/secrets`, undefined, opts)
    .then((r) => (r && Array.isArray(r.items) ? r.items : []))
    .catch(() => null);
}

/**
 * Empty, hidden container placed above the composer to display available encrypted secrets.
 */
export function threadSecretsZone() {
  return h('div', {
    class: 'thread-secrets',
    hidden: true,
    'aria-live': 'polite',
    'aria-label': tp('secret.for_human_zone_aria'),
  });
}

/**
 * Opens the secure one-time reveal modal. The secret value is masked by default, can be
 * toggled or copied in one click, and is wiped from DOM and JS references as soon as the
 * dialog closes.
 */
export function openSecretRevealModal({ label, value, onClose }) {
  let plaintext = String(value == null ? '' : value);
  let visible = false;
  let copyTimer = null;
  let closed = false;
  const beforeFocus = /** @type {HTMLElement|null} */ (document.activeElement);

  const titleEl = h('h2', { id: 'secret-modal-title', class: 'secret-modal-title' },
    icon('cadenas'),
    h('span', { text: (label && String(label).trim()) || tp('secret.for_human_default_label') }));

  const closeX = h('button', {
    class: 'secret-modal-x',
    type: 'button',
    'aria-label': tp('secret.modal_close'),
    title: tp('secret.modal_close'),
    text: '×',
  });

  const valEl = h('div', {
    class: 'secret-modal-val masked',
    role: 'region',
    'aria-label': tp('secret.modal_value_aria'),
    tabindex: '0',
    text: maskedSecretDisplay(),
  });

  const toggleBtn = h('button', {
    class: 'btn secret-modal-toggle',
    type: 'button',
    'aria-pressed': 'false',
  }, icon('eye'), h('span', { text: tp('secret.modal_show') }));

  const copyBtn = h('button', {
    class: 'btn primary secret-modal-copy',
    type: 'button',
  }, icon('copy'), h('span', { text: tp('secret.modal_copy') }));

  const closeBtn = h('button', {
    class: 'btn secret-modal-close',
    type: 'button',
    text: tp('secret.modal_close'),
  });

  const win = h('div', {
    class: 'secret-modal',
    role: 'dialog',
    'aria-modal': 'true',
    'aria-labelledby': 'secret-modal-title',
  },
  h('div', { class: 'secret-modal-head' }, titleEl, closeX),
  h('p', { class: 'secret-modal-notice', text: tp('secret.modal_notice') }),
  valEl,
  h('div', { class: 'secret-modal-actions' }, toggleBtn, copyBtn, closeBtn));

  const veil = h('div', { class: 'secret-modal-veil' }, win);

  const paintToggle = () => {
    toggleBtn.setAttribute('aria-pressed', visible ? 'true' : 'false');
    clear(toggleBtn).append(
      icon(visible ? 'eyeOff' : 'eye'),
      h('span', { text: visible ? tp('secret.modal_hide') : tp('secret.modal_show') }),
    );
    valEl.classList.toggle('masked', !visible);
    valEl.textContent = visible ? plaintext : maskedSecretDisplay();
  };

  const close = () => {
    if (closed) return;
    closed = true;
    plaintext = '';
    valEl.textContent = '';
    clearTimeout(copyTimer);
    veil.remove();
    document.removeEventListener('keydown', onKeyDown, true);
    if (beforeFocus && beforeFocus.isConnected && beforeFocus.focus) {
      beforeFocus.focus({ preventScroll: true });
    }
    if (typeof onClose === 'function') onClose();
  };

  function onKeyDown(ev) {
    if (ev.key !== 'Escape') return;
    ev.preventDefault();
    ev.stopPropagation();
    close();
  }

  toggleBtn.addEventListener('click', () => {
    visible = !visible;
    paintToggle();
  });

  copyBtn.addEventListener('click', async () => {
    const ok = await copyText(plaintext);
    clearTimeout(copyTimer);
    clear(copyBtn).append(
      icon('copy'),
      h('span', { text: ok ? tp('secret.modal_copied') : tp('secret.modal_copy_failed') }),
    );
    copyBtn.classList.toggle('ok', ok);
    copyBtn.classList.toggle('refus', !ok);
    copyTimer = setTimeout(() => {
      if (closed) return;
      clear(copyBtn).append(icon('copy'), h('span', { text: tp('secret.modal_copy') }));
      copyBtn.classList.remove('ok', 'refus');
    }, 2000);
  });

  closeX.addEventListener('click', close);
  closeBtn.addEventListener('click', close);
  veil.addEventListener('click', (ev) => { if (ev.target === veil) close(); });
  document.addEventListener('keydown', onKeyDown, true);
  document.body.appendChild(veil);
  copyBtn.focus({ preventScroll: true });
}

function humanSecretCard(tid, item, zone) {
  const label = (item.label && String(item.label).trim()) || tp('secret.for_human_default_label');
  const author = secretAuthorLabel(item);
  const ttl = remainingTtlLabel(item.expires_at);
  const metaParts = [];
  if (author) metaParts.push(tp('secret.for_human_by', { author }));
  if (ttl) metaParts.push(ttl);

  const status = h('div', { class: 'secret-card-stat', role: 'status' });
  const revealBtn = h('button', {
    class: 'btn primary secret-reveal-btn',
    type: 'button',
    text: tp('secret.for_human_reveal'),
  });
  const destroyBtn = h('button', {
    class: 'btn secret-destroy-btn',
    type: 'button',
    title: tp('secret.for_human_destroy'),
  }, icon('trash'), h('span', { text: tp('secret.for_human_destroy') }));

  const card = h('div', {
    class: 'card secret-card',
    dataset: { sid: String(item.id) },
    role: 'region',
    'aria-label': label,
  },
  h('div', { class: 'secret-card-row' },
    h('div', { class: 'secret-card-info' },
      h('div', { class: 'secret-card-title' }, icon('cadenas'), h('span', { text: label })),
      metaParts.length ? h('div', { class: 'secret-card-meta', text: metaParts.join(' · ') }) : null),
    h('div', { class: 'secret-card-actions' }, revealBtn, destroyBtn)),
  status);

  const removeCard = () => {
    card.remove();
    zone.dataset.sig = '';
    zone.hidden = zone.children.length === 0;
  };

  const refreshFromServer = () => {
    readHumanSecretsThread(tid).then((fresh) => {
      if (fresh && zone.isConnected) setHumanSecretsThread(zone, tid, fresh);
    });
  };

  revealBtn.addEventListener('click', async () => {
    revealBtn.disabled = true;
    destroyBtn.disabled = true;
    revealBtn.textContent = tp('secret.for_human_revealing');
    clear(status);
    try {
      const res = await api('POST', `/api/v3/ui/threads/${tid}/secrets/${item.id}/reveal`);
      removeCard();
      openSecretRevealModal({
        label: (res && res.label) || label,
        value: res ? res.value : '',
        onClose: refreshFromServer,
      });
    } catch (e) {
      if (e && e.status === 410) {
        revealBtn.hidden = true;
        destroyBtn.hidden = true;
        clear(status).appendChild(h('div', {
          class: 'error-line',
          role: 'alert',
          text: tp('secret.for_human_gone'),
        }));
        zone.dataset.sig = '';
      } else {
        revealBtn.disabled = false;
        destroyBtn.disabled = false;
        revealBtn.textContent = tp('secret.for_human_reveal');
        if (!e || e.status !== 401) clear(status).appendChild(errorBox(e));
      }
    }
  });

  destroyBtn.addEventListener('click', async () => {
    revealBtn.disabled = true;
    destroyBtn.disabled = true;
    clear(status);
    try {
      await api('DELETE', `/api/v3/ui/threads/${tid}/secrets/${item.id}`);
      removeCard();
    } catch (e) {
      if (e && e.status === 410) {
        removeCard();
      } else {
        revealBtn.disabled = false;
        destroyBtn.disabled = false;
        if (!e || e.status !== 401) clear(status).appendChild(errorBox(e));
      }
    }
  });

  return card;
}

/**
 * Renders the available agent-to-human encrypted secrets into `zone`.
 * Leaves the DOM untouched when `items` is null or when the active fingerprint did not change.
 */
export function setHumanSecretsThread(zone, tid, items) {
  if (!zone || !items) return;
  const active = activeHumanSecrets(items);
  const sig = humanSecretsSignature(active);
  if (zone.dataset.sig === sig && zone.hidden === (active.length === 0)) return;
  zone.dataset.sig = sig;
  clear(zone);
  for (const item of active) {
    zone.appendChild(humanSecretCard(tid, item, zone));
  }
  zone.hidden = active.length === 0;
}
