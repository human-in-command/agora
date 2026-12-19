/*
 * Odea v2 — messages-actions.js:
 * Per-message menus (`menuPoints`), permanent erasure dialog (`eraseWindow`), message
 * hiding/unhiding, legacy delete confirmation, withdrawn-question reduced cards, and
 * quick-reply controls.
 *
 * Native ES module, no build tool; wired by messages.js.
 */

import { $$, api, clear, copyNotice, copyText, errorBox, h, when } from './core.js';
import { noCarrierText } from './attachments-pure.js';
import { CAUSE_MAX, eraseBody, erasePath, eraseRefusal, eraseText, erasureCause, hiddenLabel,
  hidePath, hiderName } from './documents-pure.js';
import { tp } from './i18n-pure.js';
import { textToCopy } from './markdown-pure.js';
import { canQuickReply } from './quote-pure.js';
import { openPalette } from './reactions.js';
import { canReact } from './reactions-pure.js';

const HIDDEN_Q = 'odea.questionsRetireesMasquees';

function hiddenQuestions() {
  try { return JSON.parse(localStorage.getItem(HIDDEN_Q) || '[]') || []; }
  catch (e) { return []; }
}

function setQuestionHidden(id, yes) {
  const l = hiddenQuestions().filter((x) => x !== id);
  try {
    if (yes) l.push(id);
    localStorage.setItem(HIDDEN_Q, JSON.stringify(l));
  } catch (e) { /* in memory */ }
}

/**
 * The text copied by "Copy the text": the Markdown source, without the agents line of an
 * attachment; '' for a secret.
 */
export function messageText(m) {
  return textToCopy(m, m.attachment ? noCarrierText(m.content) : m.content);
}

function closeMenus() {
  for (const p of document.querySelectorAll('.msg-menu-pop:not([hidden])')) {
    /** @type {HTMLElement} */ (p).hidden = true;
    const b = p.parentElement && p.parentElement.querySelector('.msg-menu-b');
    if (b) b.setAttribute('aria-expanded', 'false');
  }
}
document.addEventListener('click', (ev) => {
  const target = /** @type {Element} */ (ev.target);
  if (!target.closest || !target.closest('.msg-menu')) closeMenus();
});
document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') closeMenus(); });

/**
 * A discreet `...` menu: `items` { libelle, titre, agir, danger }; the `danger` actions go at
 * the bottom, after a line. Shared with the file grid (documents-screen.js).
 */
export function menuPoints(items, tagLabel) {
  const pop = h('div', { class: 'menu-pop msg-menu-pop', role: 'menu', hidden: true });
  const b = h('button', { class: 'msg-menu-b', type: 'button', text: '⋯', title: tagLabel,
    'aria-label': tagLabel, 'aria-haspopup': 'menu', 'aria-expanded': 'false' });
  const close = () => { pop.hidden = true; b.setAttribute('aria-expanded', 'false'); };
  const clean = items.filter((x) => !x.danger);
  const reds = items.filter((x) => x.danger);
  const item = (x) => h('button', { class: `menu-item${x.danger ? ' danger' : ''}`, type: 'button', role: 'menuitem',
    text: x.libelle, title: x.titre || null, onclick: (ev) => { ev.stopPropagation(); close(); x.agir(); } });
  pop.append(...[...clean.map(item), clean.length && reds.length ? h('div', { class: 'menu-sep', role: 'separator' }) : null,
    ...reds.map(item)].filter(Boolean));
  b.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const open = pop.hidden;
    closeMenus();
    pop.hidden = !open;
    b.setAttribute('aria-expanded', String(open));
  });
  return h('span', { class: 'msg-menu' }, b, pop);
}

/**
 * The "Erase permanently..." window (message, attachment, document): says it is irreversible
 * and reserved for secrets; the reason is mandatory, the button stays inactive without it.
 * `apres(response)` once erased.
 */
export function eraseWindow({ genre: kind, nom: name, chemin: filePath, apres: after, rangeable: fileable }) {
  const beforeValue = /** @type {HTMLElement | null} */ (document.activeElement);
  const tx = eraseText(kind, name, fileable);
  const cause = h('textarea', { rows: '3', maxlength: String(CAUSE_MAX), required: true,
    placeholder: tp('msg.erase_ph') });
  const err = h('p', { class: 'eff-err', role: 'alert', hidden: true });
  const no = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const yes = h('button', { class: 'btn danger', type: 'submit', text: tp('msg.erase'), disabled: true });
  const title = h('h2', { id: 'eff-titre', text: tx.titre });
  const win = h('form', { class: 'eff-fen', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'eff-titre' },
    title, h('p', { class: 'eff-notice', text: tx.avis }),
    h('label', { class: 'eff-l' }, h('span', { text: tp('msg.reason_required') }), cause),
    err, h('div', { class: 'eff-a' }, no, yes));
  const veil = h('div', { class: 'eff-veil' }, win);
  const say = (t) => { err.textContent = t || ''; err.hidden = !t; };
  const close = () => {
    veil.remove();
    document.removeEventListener('keydown', keyStroke, true);
    if (beforeValue && beforeValue.isConnected && beforeValue.focus) beforeValue.focus({ preventScroll: true });
  };
  function keyStroke(ev) {
    if (ev.key !== 'Escape') return;
    ev.preventDefault();
    ev.stopPropagation();
    close();
  }
  cause.addEventListener('input', () => { yes.disabled = !erasureCause(cause.value); say(''); });
  no.addEventListener('click', close);
  veil.addEventListener('click', (ev) => { if (ev.target === veil) close(); });
  win.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const r = erasureCause(cause.value);
    if (!r) { say(eraseRefusal({ status: 422, body: { error: 'reason_required' } })); cause.focus(); return; }
    yes.disabled = true;
    say('');
    try {
      const out = await api('POST', filePath, eraseBody(kind, r));
      close();
      after(out);
    } catch (e) {
      yes.disabled = false;
      if (e.status === 401) return;
      say(eraseRefusal(e) || (e.body && e.body.why) || e.message || 'Erreur.');
    }
  });
  document.addEventListener('keydown', keyStroke, true);
  document.body.appendChild(veil);
  cause.focus();
}

/**
 * Builds per-instance message visibility, quick-reply, withdrawal, delete, and menu helpers.
 */
export function createMessageActions({
  getMsgsById,
  authorName,
  msgHead,
  replyLine,
  refNodes,
  renderMessageEl,
  renderElementsOf,
  renderLazyBlocks,
}) {
  const seenHidden = new Set();
  const hereHidden = new Set();
  const participationList = new Map();
  const openThreads = new Map();

  function viewHidden(tid) { return seenHidden.has(tid); }
  function hiddenParam(tid) { return seenHidden.has(tid) ? '&hidden=true' : ''; }

  function toggleHidden(tid) {
    if (seenHidden.has(tid)) seenHidden.delete(tid); else seenHidden.add(tid);
    window.dispatchEvent(new CustomEvent('odea:masques', { detail: { tid } }));
  }

  function recordParticipation(tid, yes, open = false) {
    participationList.set(tid, !!yes);
    openThreads.set(tid, !!open);
  }

  function replyable(m) {
    return canQuickReply(m, {
      participating: participationList.get(m && m.thread_id) === true,
      open: openThreads.get(m && m.thread_id) === true,
    });
  }

  function triggerQuickReply(m) {
    window.dispatchEvent(new CustomEvent('odea:repondre-message', { detail: { tid: m.thread_id, message: m } }));
  }

  function quickReplyButton(m) {
    const who = authorName(m.author);
    const tip = tp('msg.reply_tip', { nom: who });
    const b = h('button', {
      class: 'msg-reply-b',
      type: 'button',
      text: '↩',
      title: tip,
      'aria-label': tip,
    });
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      triggerQuickReply(m);
    });
    return b;
  }

  function locallyHiddenQuestion(m) { return hiddenQuestions().includes(m.id); }

  function hiddenQuestionLine(m) {
    const el = h('div', { class: 'q-hidden', role: 'note', dataset: { mid: m.id } },
      h('span', { class: 'q-hidden-x', text: tp('msg.withdrawn_hidden') }),
      h('button', { class: 'msg-sys-link', type: 'button', text: tp('msg.show'),
        title: tp('msg.show_tip') }));
    const [show] = $$('.msg-sys-link', el);
    show.addEventListener('click', () => {
      setQuestionHidden(m.id, false);
      el.replaceWith(renderMessageEl(m, getMsgsById()));
    });
    return el;
  }

  function withdrawalZoneEl(m, withdrawal) {
    const who = withdrawal && withdrawal.qui ? withdrawal.qui : null;
    const cause = (withdrawal && withdrawal.raison) || m.removal_reason || null;
    const el = h('div', { class: 'msg-withdrawal', role: 'note' },
      h('span', { class: 'msg-withdrawal-x' },
        who ? [tp('msg.withdrawn_by'), h('strong', { text: who })] : tp('msg.question_withdrawn'),
        tp('msg.at_x', { quand: when(m.removed_at) }),
        cause ? h('span', { class: 'msg-withdrawal-cause', text: ` — ${cause}` }) : null),
      h('span', { class: 'msg-withdrawal-l' },
        h('button', { class: 'msg-sys-link', type: 'button', text: tp('msg.unfold_question'),
          title: tp('msg.unfold_question_tip') }),
        ' · ',
        h('button', { class: 'msg-sys-link msg-retrait-masquer', type: 'button', text: tp('msg.hide'),
          title: tp('msg.hide_tip') })));
    const [expand, hideBtn] = $$('.msg-sys-link', el);
    expand.addEventListener('click', () => {
      const card = el.closest('.msg');
      if (!card) return;
      const whole = renderMessageEl(m, getMsgsById(), null, { depliee: true });
      card.replaceWith(whole);
      renderLazyBlocks(whole);
    });
    hideBtn.addEventListener('click', () => {
      setQuestionHidden(m.id, true);
      const card = el.closest('.msg');
      if (card) card.replaceWith(hiddenQuestionLine(m));
    });
    return el;
  }

  function retreatCardEl(m, byId, withdrawal, { cls, style, av }) {
    return h('div', { class: `${cls} retiree`, style, dataset: { mid: m.id } }, av, msgHead(m),
      m.reply_to ? replyLine(m, byId) : null,
      m.summary ? h('div', { class: 'msg-summary' }, h('strong', { text: tp('msg.summary_colon') }), refNodes(m.summary)) : null,
      withdrawalZoneEl(m, withdrawal));
  }

  function deleteControl(m) {
    const start = String(m.content || '').replace(/\s+/g, ' ').trim();
    const excerpt = start.length > 80 ? start.slice(0, 79) + '…' : start;
    const status = h('div', { class: 'faint msg-del-stat' });
    const cause = h('input', { class: 'msg-del-cause', type: 'text', maxlength: '500',
      placeholder: tp('msg.reason_ph') });
    const btnOk = h('button', { class: 'btn danger small', type: 'button', text: tp('msg.delete') });
    const cancelBtn = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'),
      onclick: () => { panel.hidden = true; clear(status); cause.value = ''; } });
    const panel = h('div', { class: 'confirm msg-del-confirm', hidden: true },
      h('div', { class: 'faint', text: tp(excerpt ? 'msg.delete_with_excerpt' : 'msg.delete_question', { extrait: tp('ev.quoted', { texte: excerpt }) }) }),
      cause,
      h('div', { class: 'actions' }, btnOk, cancelBtn),
      status);
    btnOk.addEventListener('click', async () => {
      btnOk.disabled = true;
      try {
        const q = cause.value.trim() ? `?reason=${encodeURIComponent(cause.value.trim())}` : '';
        const out = await api('DELETE', `/api/v3/threads/${m.thread_id}/messages/${m.id}${q}`);
        const msgsById = getMsgsById();
        msgsById.set(out.id, out);
        const old = document.querySelector(`.msg[data-mid="${out.id}"]`);
        if (old) old.replaceWith(renderMessageEl(out, msgsById));
      } catch (e) {
        btnOk.disabled = false;
        if (e.status !== 401) clear(status).appendChild(errorBox(e));
      }
    });
    const button = h('button', { class: 'msg-del-btn', type: 'button', text: tp('msg.delete_lower'),
      title: tp('msg.delete_this_tip'), onclick: () => { panel.hidden = false; } });
    return { bouton: button, panneau: panel };
  }

  function replaceMessage(m) {
    const msgsById = getMsgsById();
    msgsById.set(m.id, m);
    for (const old of document.querySelectorAll(`[data-mid="${m.id}"]`)) {
      if (!old.isConnected || !old.closest('.messages')) continue;
      const line = /** @type {HTMLElement | null} */ (old.closest('[data-groupe]'));
      if (line) {
        const next = line.dataset.groupe.split(',').map((id) => msgsById.get(Number(id))).filter(Boolean);
        line.replaceWith(...renderElementsOf(next, msgsById));
      } else old.replaceWith(renderMessageEl(m, msgsById));
    }
  }

  function sayRefusal(m, e) {
    const el = document.querySelector(`.messages [data-mid="${m.id}"]`);
    if (!el || e.status === 401) return;
    const old = el.querySelector(':scope > .msg-action-err');
    if (old) old.remove();
    el.appendChild(h('div', { class: 'msg-action-err' }, errorBox(e)));
  }

  async function hide(m, yes) {
    try {
      const out = await api('POST', hidePath(m.thread_id, m.id, yes));
      if (yes) hereHidden.add(m.id); else hereHidden.delete(m.id);
      replaceMessage({ ...m, ...out, thread_id: m.thread_id });
    } catch (e) {
      sayRefusal(m, e);
    }
  }

  function hider(m) {
    const authorHandle = m.author && typeof m.author === 'object'
      ? m.author.handle
      : (typeof m.author === 'string' ? m.author : '');
    return hiderName(m.hidden_by, authorHandle, m.author ? authorName(m.author) : '');
  }

  function hiddenLine(m) {
    const cancel = hereHidden.has(m.id)
      ? h('button', { class: 'msg-masque-b', type: 'button', text: tp('common.cancel'), title: tp('msg.restore_tip'),
        onclick: () => hide(m, false) }) : null;
    return h('div', { class: 'msg-masque', role: 'note', dataset: { mid: m.id } },
      h('span', { class: 'msg-masque-x', text: hiddenLabel(hider(m), m.hidden_at ? when(m.hidden_at) : '') }),
      cancel,
      h('button', { class: 'msg-masque-b msg-masque-view', type: 'button', text: tp('msg.show_hidden'),
        title: tp('msg.show_hidden_tip'), onclick: () => toggleHidden(m.thread_id) }));
  }

  function hiddenHead(m) {
    return h('div', { class: 'msg-masque-head' },
      h('span', { text: hiddenLabel(hider(m), m.hidden_at ? when(m.hidden_at) : '') }),
      h('button', { class: 'msg-masque-b msg-masque-view', type: 'button', text: tp('msg.hide_hidden'),
        onclick: () => toggleHidden(m.thread_id) }));
  }

  function menuMessage(m, human) {
    const items = [];
    if (replyable(m)) {
      const who = authorName(m.author);
      items.push({ libelle: tp('msg.reply_menu', { nom: who }), titre: tp('msg.reply_tip', { nom: who }),
        agir: () => triggerQuickReply(m) });
    }
    if (canReact(m)) {
      items.push({ libelle: tp('msg.react_dots'), titre: tp('msg.react_tip'),
        agir: () => openPalette(m) });
    }
    const textValue = messageText(m);
    if (textValue) {
      items.push({ libelle: tp('msg.copy_text'), titre: tp('msg.copy_text_tip'),
        agir: async () => copyNotice(await copyText(textValue)) });
    }
    if (human && !m.hidden) {
      items.push({ libelle: tp('msg.hide_thread'), titre: tp('msg.hide_thread_tip', { geste: tp('msg.show_hidden') }), agir: () => hide(m, true) });
    }
    if (human && m.hidden) items.push({ libelle: tp('msg.unhide'), titre: tp('msg.unhide_tip'), agir: () => hide(m, false) });
    if (m.author && participationList.get(m.thread_id) !== false) {
      items.push({ libelle: tp('msg.erase_dots'), danger: true, titre: tp('msg.erase_tip'),
        agir: () => eraseWindow({ genre: 'message', nom: '', chemin: erasePath(m.thread_id, 'message', m.id), rangeable: human && !m.hidden,
          apres: (out) => replaceMessage({ ...m, ...out, thread_id: m.thread_id }) }) });
    }
    return items.length ? menuPoints(items, tp('msg.actions_on_message')) : null;
  }

  return {
    viewHidden,
    hiddenParam,
    recordParticipation,
    replyable,
    triggerQuickReply,
    quickReplyButton,
    locallyHiddenQuestion,
    retreatCardEl,
    hiddenQuestionLine,
    deleteControl,
    hiddenLine,
    hiddenHead,
    menuMessage,
    messageText,
  };
}
