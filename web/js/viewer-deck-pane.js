/*
 * Agora v2 — viewer-deck-pane.js:
 * Review-deck side panel inside the full-screen image viewer: caption, section context,
 * block history, remarks list, choice buttons, multi-line remark composer with draft
 * persistence, and panel collapse/expand toggle.
 *
 * Native ES module, no build tool; leaf module imported by `viewer.js`.
 */

import { tp } from './i18n-pure.js';
import { appendAll, clear, h, doSessionName, when } from './core.js';
import { blockContext, viewerChoiceShortcut } from './viewer-pure.js';

// A remark begun on the image of a block survives closing the view (Escape closes it with
// one press): it comes back at the next opening, for the life of the page.
const remDrafts = new Map();

// The panel of a deck image, folded or not, from one opening to the next.
const KEY_PANE = 'agora.visio.volet';

export function foldedPane() {
  try { return localStorage.getItem(KEY_PANE) === 'replie'; } catch (e) { return false; }
}

function recordPane(folded) {
  try {
    if (folded) localStorage.setItem(KEY_PANE, 'replie');
    else localStorage.removeItem(KEY_PANE);
  } catch (e) { /* in memory */ }
}

/**
 * Builds the deck workshop panel mounted beside the image stage in `viewer.js`.
 */
export function createDeckPane({ tid, A, getItem, paneButton, getRoot, measure, updateStrip, icons }) {
  const brKey = (bid) => `${tid}|${bid}`;
  const err = h('p', { class: 'video-err', role: 'alert', hidden: true });
  const remAccount = h('span', { class: 'video-rem-c' });
  const remN = h('span', { class: 'video-rem-n', 'aria-hidden': 'true', text: '0' });
  const input = h('textarea', { class: 'video-rem-i', rows: '3', autocomplete: 'off',
    placeholder: tp('visio.remark_enter_ph'), 'aria-label': tp('visio.remark_aria'),
    title: tp('visio.remark_tip') });

  const inputHeight = () => {
    if (!input.isConnected || !input.getClientRects().length) return;
    input.style.height = 'auto';
    const edge = input.offsetHeight - input.clientHeight;
    input.style.height = `${input.scrollHeight + edge}px`;
  };

  const currentBlock = () => (getItem() || {}).bloc ?? null;
  const choiceRow = h('div', { class: 'video-choice', role: 'group', 'aria-label': tp('visio.decide_block_aria'), hidden: true });
  let buttons = [];
  const drawChoices = (bid) => {
    buttons = A.choix(bid).map((c, idx, all) => {
      const sc = viewerChoiceShortcut(c, idx, all);
      const b = h('button', { class: `video-ch st-${c.classe || 'neutre'}`, type: 'button', dataset: { cle: c.cle },
        'aria-pressed': 'false', title: `${c.libelle} (${sc})` },
      h('span', { text: c.libelle }),
      h('kbd', { class: 'video-ch-k', 'aria-hidden': 'true', text: sc }));
      b.addEventListener('click', (ev) => { ev.stopPropagation(); decide(c.cle); });
      return b;
    });
    clear(choiceRow).append(...buttons);
    choiceRow.hidden = !buttons.length;
    choiceRow.classList.toggle('many', buttons.length > 3);
  };

  let choicesOfBlock = null;
  let sendValue = false;
  const say = (m) => { err.textContent = m || ''; err.hidden = !m; };

  const sendButton = h('button', { class: 'btn primary video-rem-e', type: 'button',
    disabled: true, title: tp('visio.send_remark_tip') },
  icons.envoi(), h('span', { text: tp('pt.send') }));
  sendButton.addEventListener('click', (ev) => { ev.stopPropagation(); send(); });

  const updateButtons = () => {
    for (const b of buttons) b.disabled = sendValue || !A.peutEcrire;
    input.disabled = sendValue || !A.peutEcrire;
    sendButton.disabled = sendValue || !A.peutEcrire || !input.value.trim();
  };

  // Content of the panel: caption, section, block history, remarks of the shown block
  const voLeg = h('p', { class: 'video-vo-leg' });
  const voSection = h('div', { class: 'video-vo-sec' });
  const voHist = h('div', { class: 'video-vo-hist', hidden: true });
  const voRemT = h('div', { class: 'video-vo-k' }, h('span', { text: tp('visio.remarks') }), remAccount);
  const voRem = h('ol', { class: 'video-vo-rem' });
  const body = h('div', { class: 'video-vo-body' }, voLeg, voSection, voHist, voRemT, voRem);

  const content = () => {
    const p = getItem() || {};
    const bid = currentBlock();
    const leg = (p.titre || '').trim();
    voLeg.textContent = leg || p.name || '';
    voLeg.classList.toggle('sans', !leg);
    const rawCtx = typeof A.contexte === 'function' ? (A.contexte() || {}) : {};
    const c = bid !== null && Array.isArray(rawCtx.blocs)
      ? blockContext(rawCtx.blocs, rawCtx.remarques, bid)
      : { section: null, remarques: null };
    clear(voSection);
    voSection.hidden = !c.section;
    if (c.section) {
      appendAll(voSection, [h('div', { class: 'video-vo-k', text: tp('visio.section') }),
        c.section.titre ? h('p', { class: 'video-vo-st', text: c.section.titre }) : null,
        c.section.texte ? h('p', { class: 'video-vo-sx', text: c.section.texte }) : null]);
    }
    clear(voHist);
    const blk = bid !== null && Array.isArray(rawCtx.blocs)
      ? rawCtx.blocs.find((x) => x && x.id === bid) : null;
    if (blk) {
      const ver = blk.version || 1;
      const who = blk.author ? doSessionName(blk.author) : (p.auteur ? doSessionName(p.auteur) : '');
      const dt = blk.modified_at || blk.created_at || p.created_at || '';
      const metaLine = [`v${ver}`, who, dt ? when(dt) : ''].filter(Boolean).join(' · ');
      voHist.hidden = false;
      voHist.append(
        h('div', { class: 'video-vo-k', text: tp('te.block_history') }),
        h('p', { class: 'video-vo-hl', text: `${metaLine} — ${tp('visio.added')}` }),
      );
    } else {
      voHist.hidden = true;
    }
    clear(voRem);
    if (Array.isArray(c.remarques)) {
      voRemT.hidden = false;
      voRem.hidden = !c.remarques.length;
      for (const r of c.remarques) {
        voRem.appendChild(h('li', { class: 'video-vo-r' },
          h('div', { class: 'video-vo-rh' }, h('b', { text: r.author ? doSessionName(r.author) : '' }),
            h('span', { text: r.created_at ? when(r.created_at) : '' })),
          h('p', { class: 'video-vo-rt', text: r.body })));
      }
    } else {
      voRem.hidden = true;
    }
  };

  /** The state of the shown block (set status, remarks), reread after each action. */
  const reread = () => {
    const bid = currentBlock();
    if (bid === null) return;
    const e = A.lire(bid);
    if (bid !== choicesOfBlock) { choicesOfBlock = bid; drawChoices(bid); }
    for (const b of buttons) {
      const on = e.statut === b.dataset.cle;
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', String(on));
    }
    remAccount.textContent = A.libelleRemarques(e.remarques);
    content();
    updateButtons();
    updateStrip();
  };

  const decide = async (key) => {
    const bid = currentBlock();
    if (bid === null || sendValue || !A.peutEcrire) return;
    sendValue = true;
    say('');
    updateButtons();
    try { await A.decider(bid, key); } finally { sendValue = false; }
    say(A.note(bid));
    reread();
  };

  const send = async () => {
    const bid = currentBlock();
    const t = input.value.trim();
    if (bid === null || !t || sendValue || !A.peutEcrire) return;
    sendValue = true;
    say('');
    updateButtons();
    try {
      await A.remarquer(bid, t);
      remDrafts.delete(brKey(bid));
      input.value = '';
      remN.textContent = '0';
      inputHeight();
    } catch (e) { say((e.body && e.body.why) || e.message || tp('visio.remark_failed')); }
    sendValue = false;
    updateButtons();
    reread();
    voRem.scrollIntoView({ block: 'end' });
    if (err.hidden && input.isConnected) input.blur();
  };

  input.addEventListener('input', () => {
    const bid = currentBlock();
    if (bid !== null) {
      if (input.value) remDrafts.set(brKey(bid), input.value);
      else remDrafts.delete(brKey(bid));
    }
    remN.textContent = String(input.value.length);
    inputHeight();
    updateButtons();
  });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && (!ev.shiftKey || ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send(); }
  });

  // Fold / unfold: the image takes back the panel width
  const foldValue = h('button', { class: 'video-b visio-vo-replier', type: 'button',
    title: tp('visio.collapse_panel_tip') });
  foldValue.appendChild(icons.suiv());
  foldValue.appendChild(h('span', { class: 'video-b-t', text: tp('visio.collapse') }));
  paneButton.appendChild(icons.prec());
  paneButton.appendChild(h('span', { class: 'video-b-t', text: tp('visio.panel') }));

  const fold = (folded, keep = true) => {
    const root = getRoot();
    if (root) root.classList.toggle('pane-folded', folded);
    paneButton.hidden = !folded;
    foldValue.setAttribute('aria-expanded', String(!folded));
    paneButton.setAttribute('aria-expanded', String(!folded));
    if (keep) recordPane(folded);
    measure();
    if (!folded) inputHeight();
  };
  foldValue.addEventListener('click', (ev) => { ev.stopPropagation(); fold(true); });
  paneButton.addEventListener('click', (ev) => { ev.stopPropagation(); fold(false); });

  const controls = h('div', { class: 'video-vo-controls' },
    choiceRow,
    err,
    input,
    h('div', { class: 'video-rem' },
      h('span', { class: 'video-rem-help' }, h('kbd', { text: tp('visio.key_enter') })),
      remN, sendButton));

  return {
    el: h('aside', { class: 'video-pane', 'aria-label': tp('visio.panel_aria') },
      h('div', { class: 'video-vo-head' }, h('span', { class: 'video-vo-title', text: tp('visio.this_block') }), foldValue),
      controls, body),
    saisie: input,
    plier: fold,
    hauteurSaisie: inputHeight,
    replie: () => {
      const root = getRoot();
      return !!root && root.classList.contains('pane-folded');
    },
    maj() {
      const bid = currentBlock();
      input.value = bid !== null ? (remDrafts.get(brKey(bid)) || '') : '';
      remN.textContent = String(input.value.length);
      inputHeight();
      say('');
      body.scrollTop = 0;
      reread();
    },
    decider: decide,
  };
}
