/*
 * Agora v2 — messages-card.js:
 * Message bubble rendering (`messageEl`), headers, announcements, read-only question options,
 * reply excerpts, linked-document pills, delivery receipts, flippable summary cards, inline
 * file grids, standalone carrier capsules, and command evidence blocks.
 *
 * Native ES module, no build tool; wired by messages.js.
 */

import { api, clear, doSessionName, errorBox, h, HUMAN_TYPE, identText, sessionAddress,
  sessionStyle, tag, when } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { working } from './activity.js';
import { isExternalAgent, shouldAppendOwner } from './agent-name-pure.js';
import { attachmentEl, enlargeImage, icon as attachmentIcon, lineEl, thumbnail } from './attachments.js';
import { attachmentPath, displayOf, isStandaloneCarrier, lineKind, messageFiles, noCarrierText,
  readableSize, rendered as attachmentRendered, tokenPath } from './attachments-pure.js';
import { carriesHide } from './documents-pure.js';
import { eventRendering } from './events-pure.js';
import { readableExcerpt } from './for-you-pure.js';
import { tn, tp } from './i18n-pure.js';
import { participantOwnerLabel } from './layout-pure.js';
import { initials } from './one-to-one-thread-pure.js';
import { longPress, reactButton, reactionsRow } from './reactions.js';
import { canReact } from './reactions-pure.js';
import { secretEl } from './secret.js';
import { getCurrentUser } from './state.js';
import { isSummaryFlipEligible, shouldCollapseRestoreScroll, shouldFlipOnKey } from './summary-flip-pure.js';
import { chevronDownIcon, chevronUpIcon, focusExpandIcon, openFocusSheet } from './summary-focus-sheet.js';
import { recordImages } from './viewer.js';

function authorName(a) { return doSessionName(a); }
function forName(p) { return doSessionName(p); }
function forTitle(p) { return sessionAddress(p); }

function titleExternal(e) {
  const who = [e.name || '?', e.team].filter(Boolean).join(', ');
  return tp('msg.external_tip', { qui: who });
}

/** The `announcement` block of a request targeting the whole team, else null. */
export function announcementOf(m) {
  return (m && m.request && m.request.announcement) || null;
}

/** Is the request withdrawn by its author? The server's `removed_at` field. */
export function withdrawnOf(m) {
  return !!(m && m.removed_at);
}

/** The text of the state of an announcement: "to take", or "taken by <name>". */
export function stateAnnouncement(a) {
  if (!a || a.state !== 'taken') return tp('msg.to_take');
  const who = a.taken_by || {};
  const name = who.display_name || (who.session_id != null ? doSessionName(who) : who.name);
  return tp('msg.taken_by', { nom: name || '?' });
}

/** The discreet acknowledgement of a user message (pending, delivered, busy, read). */
export function deliveryEl(d) {
  if (!d) return null;
  const key = d.lu ? 'read' : !d.remis ? 'wait' : d.busy ? 'busy' : 'done';
  const state = tp(`msg.dlv_${key}`);
  const title = tp(`msg.dlv_${key}_tip`);
  return h('div', { class: 'msg-dlv' + (d.lu ? ' lu' : d.remis ? ' delivered' : ''),
    title, text: state });
}

function questionOptionTexts(m) {
  if (!m || m.kind !== 'request') return null;
  const opts = (m.request && Array.isArray(m.request.options) && m.request.options.length)
    ? m.request.options
    : (Array.isArray(m.options) && m.options.length ? m.options : null);
  if (!opts) return null;
  return opts.map((o) => (typeof o === 'string' ? o : (o && (o.label || o.text || o.title)) || String(o)).trim());
}

function matchReplyOptions(content, optTexts) {
  const matched = new Set();
  if (!content || !optTexts || !optTexts.length) return { matched, pure: false };
  const raw = String(content).trim();
  if (!raw) return { matched, pure: false };
  const parts = raw.split(/\s+—\s+|\n+/).map((s) => s.trim()).filter(Boolean);
  let allPartsMatched = parts.length > 0;
  for (const part of parts) {
    const idx = optTexts.findIndex((t) => t === part);
    if (idx >= 0) matched.add(idx);
    else allPartsMatched = false;
  }
  if (matched.size === 0) {
    for (let i = 0; i < optTexts.length; i++) {
      if (optTexts[i] && raw.includes(optTexts[i])) matched.add(i);
    }
  }
  return { matched, pure: allPartsMatched && matched.size > 0 };
}

function selectedOptionsForQuestion(m, byId) {
  const optTexts = questionOptionTexts(m);
  const chosen = new Set();
  if (!optTexts || !byId) return chosen;
  for (const cand of byId.values()) {
    if (!cand || cand.reply_to !== m.id || cand.deleted_at || cand.hidden_at) continue;
    const { matched } = matchReplyOptions(cand.content, optTexts);
    for (const idx of matched) chosen.add(idx);
  }
  return chosen;
}

function isPureChoiceReply(m, byId) {
  if (!m || m.kind !== 'message' || !m.reply_to || !byId) return false;
  const parent = byId.get(m.reply_to);
  const optTexts = questionOptionTexts(parent);
  if (!optTexts) return false;
  return matchReplyOptions(m.content, optTexts).pure;
}

function pillDoc(m) {
  const title = m.viewed_doc_title || `#${m.viewed_doc}`;
  return h('a', { class: 'doc-ref', href: `/threads/${m.thread_id}/doc/d${m.viewed_doc}`,
    title: tp('msg.see_doc_n', { n: m.viewed_doc }) },
  h('span', { class: 'doc-ref-t' }, tp('msg.on_the_document'), h('strong', { text: tp('ev.quoted', { texte: title }) })),
  h('span', { class: 'doc-sign lire', text: tp('msg.to_read') }));
}

function evidenceEl(e) {
  return h('div', { class: 'ev' },
    h('div', { class: 'ev-head',
      text: [tp('msg.measure'), e.host, e.ran_at ? when(e.ran_at) : null,
        e.exit_code !== null && e.exit_code !== undefined ? tp('msg.exit_code', { n: e.exit_code }) : null,
        e.truncated ? tp('msg.truncated') : null].filter(Boolean).join(' · ') }),
    h('pre', { text: '$ ' + e.command }),
    e.output ? h('pre', { class: 'out', text: e.output }) : null);
}

function messageFilesEl(m, files) {
  const tid = m.thread_id;
  const images = files.filter((f) => !f.archived && attachmentRendered(f) === 'image');
  const others = files.filter((f) => f.archived || attachmentRendered(f) !== 'image');
  if (images.length) {
    recordImages(tid, images.map((f) => ({ ...f, message_id: m.id, auteur: m.author, created_at: m.created_at })));
  }
  const grid = images.length
    ? h('div', { class: 'msg-files-grid', role: 'group', 'aria-label': tn('ev.n_files', images.length) },
      images.map((f) => {
        const img = h('img', { class: 'msg-file-thumb-img', alt: f.name, loading: 'lazy' });
        thumbnail(tid, f.id, 's').then((url) => { img.src = url; }).catch(() => {});
        const btn = h('button', {
          class: 'msg-file-thumb',
          type: 'button',
          title: `${f.name} · ${readableSize(f.size)}`,
          'aria-label': f.name,
        }, img);
        btn.addEventListener('click', (ev) => {
          ev.stopPropagation();
          enlargeImage(tid, { ...f, message_id: m.id, auteur: m.author, created_at: m.created_at });
        });
        return btn;
      }))
    : null;
  const rows = others.map((f) => lineEl([{ ...m, attachment: f }]));
  return h('div', { class: 'msg-files' }, grid, ...rows);
}

function carrierCapsuleEl(m) {
  const files = messageFiles(m);
  const f = files[0];
  const who = authorName(m.author);
  const tid = m.thread_id;
  const isImage = !!(f && !f.archived && attachmentRendered(f) === 'image');
  if (isImage) {
    recordImages(tid, [{ ...f, message_id: m.id, auteur: m.author, created_at: m.created_at }]);
  }
  let preview = null;
  if (isImage) {
    const img = h('img', { class: 'msg-capsule-thumb-img', alt: f.name, loading: 'lazy' });
    thumbnail(tid, f.id, 's').then((url) => { img.src = url; }).catch(() => {});
    preview = h('span', { class: 'msg-capsule-thumb' }, img);
  } else if (f) {
    preview = h('span', { class: 'msg-capsule-ic', 'aria-hidden': 'true' }, attachmentIcon(lineKind(f) === 'fichier' ? 'fichier' : lineKind(f), '14'));
  }
  const extraCount = files.length > 1 ? ` (+${files.length - 1})` : '';
  const openCapsule = async (ev) => {
    ev.stopPropagation();
    if (!f || f.archived) return;
    if (isImage) {
      enlargeImage(tid, { ...f, message_id: m.id, auteur: m.author, created_at: m.created_at });
    } else {
      try {
        const r = await api('GET', tokenPath(tid, f.id));
        if (r && r.token) {
          window.open(`${attachmentPath(tid, f.id)}?token=${encodeURIComponent(r.token)}`, '_blank', 'noopener');
        }
      } catch (e) {
        if (e && e.status === 401) return;
      }
    }
  };
  const pill = h('button', {
    class: 'msg-sys-pill msg-capsule-btn',
    type: 'button',
    title: f ? `${f.name} · ${readableSize(f.size)}` : '',
    onclick: openCapsule,
  },
  preview,
  h('span', { class: 'msg-sys-x' },
    h('b', { class: 'msg-sys-who', text: who }),
    ' · ',
    h('span', { class: 'msg-capsule-name', text: (f ? f.name : '') + extraCount }),
    f && f.size ? h('span', { class: 'msg-capsule-size', text: ` · ${readableSize(f.size)}` }) : null),
  h('span', { class: 'msg-sys-t', text: when(m.created_at) }));
  return h('div', { class: 'msg-sys msg-file-capsule', dataset: { mid: m.id }, role: 'note' },
    h('span', { class: 'msg-sys-rang' }, pill));
}

/**
 * Builds the message card renderer (`messageEl`, `msgHead`, `replyLine`) bound to a
 * `messages.js` instance.
 */
export function createMessageCardRenderer({
  getMsgsById,
  summaryFlipStore,
  renderText,
  refNodes,
  renderLazyBlocks,
  pillEl,
  actions,
}) {
  function msgHead(m, deleteBtn) {
    const a = m.author;
    const human = a && a.agent_type === HUMAN_TYPE;
    const col = a && a.session_code ? sessionStyle(a.session_code, a.repo) : null;
    const showLentOwner = !human && a && (a.session_role || shouldAppendOwner(a));
    const lentOwner = showLentOwner ? participantOwnerLabel(a, null) : null;
    const titleText = a ? (human ? (a.handle || authorName(a))
      : [formatAgentAddress(a, { shortModel: false }) || sessionAddress(a), identText(a)].filter(Boolean).join('\n')) : null;
    return h('div', { class: 'msg-head' },
      h('div', { class: 'msg-who', title: titleText },
        col ? h('span', { class: 'sess-dot', style: col, 'aria-hidden': 'true' }) : null,
        human || !a || !a.session_code ? h('span', { class: 'msg-name', text: authorName(a) })
          : h('span', { class: 'msg-name', style: col, text: doSessionName(a) }),
        lentOwner ? h('span', { class: 'msg-lent', text: tp('disp.lent_by', { qui: lentOwner }) }) : null,
        m.for ? h('span', { class: 'msg-for', title: forTitle(m.for),
          text: tp('msg.for_x', { nom: forName(m.for) }) }) : null,
        m.external && !human ? tag(tp('msg.external'), 'op externe', titleExternal(m.external)) : null,
        a && (a.agent_type === 'invite' || a.agent_type === 'guest') ? h('span', { class: 'msg-guest', text: tp('msg.guest'), title: tp('msg.guest_tip') }) : null,
        m.kind === 'request' ? (announcementOf(m)
          ? tag(tp(withdrawnOf(m) ? 'msg.announcement_withdrawn' : 'msg.announcement'), 'qtag annonce')
          : tag(tp(withdrawnOf(m) ? 'msg.question_withdrawn' : 'msg.question'), 'qtag')) : null),
      h('span', { class: 'msg-time', title: `#${m.id}`, text: when(m.created_at) }),
      deleteBtn || null);
  }

  function replyLine(m, byId) {
    const t = byId.get(m.reply_to);
    if (!t) return h('div', { class: 'msg-reply' }, tp('msg.reply_to_n', { n: m.reply_to }));
    const ex = readableExcerpt(t.content);
    return h('div', { class: 'msg-reply', title: `#${m.reply_to}` }, tp('msg.reply_to'),
      h('strong', { text: authorName(t.author) }), tp('msg.colon'),
      h('span', { class: 'msg-reply-x', text: ex.length > 140 ? ex.slice(0, 139) + '…' : ex }));
  }

  function requestOptionsEl(m, byId) {
    const optTexts = questionOptionTexts(m);
    if (!optTexts) return null;
    const reco = (m.request && typeof m.request.recommended === 'number')
      ? m.request.recommended
      : (typeof m.recommended === 'number' ? m.recommended : -1);
    const chosen = selectedOptionsForQuestion(m, byId);
    const answered = chosen.size > 0;
    return h('div', { class: 'msg-options-ro' + (answered ? ' answered' : ''), role: 'list' },
      optTexts.map((label, i) => {
        const isReco = reco === i;
        const isChosen = chosen.has(i);
        return h('div', { class: 'msg-opt-ro' + (isChosen ? ' chosen' : '') + (isReco ? ' reco' : ''), role: 'listitem' },
          h('span', { class: 'msg-opt-k', text: isChosen ? '✓' : String.fromCharCode(65 + i) }),
          h('span', { class: 'msg-opt-t' }, refNodes(label)),
          isReco ? h('span', { class: 'msg-opt-reco', text: tp('pt.recommended_badge') }) : null);
      }));
  }

  function announcementEl(m) {
    const a = announcementOf(m);
    if (!a) return null;
    const team = (a.team && a.team.name) || tp('msg.the_team');
    const status = h('div', { class: 'msg-announcement-stat' });
    const action = (filePath, label) => {
      const b = h('button', { class: 'btn small', type: 'button', text: label });
      b.addEventListener('click', async () => {
        b.disabled = true;
        clear(status);
        try {
          const out = await api('POST', `/api/v3/ui/requests/${m.id}/${filePath}`);
          const fresh = { ...m, request: { ...m.request, announcement: out.announcement } };
          const msgsById = getMsgsById();
          msgsById.set(m.id, fresh);
          const old = document.querySelector(`.msg[data-mid="${m.id}"]`);
          if (old) old.replaceWith(messageEl(fresh, msgsById));
        } catch (e) {
          b.disabled = false;
          if (e.status !== 401) status.appendChild(errorBox(e));
        }
      });
      return b;
    };
    const taken = a.state === 'taken';
    return h('div', { class: 'msg-announcement' + (taken ? ' taken' : '') },
      h('span', { class: 'msg-annonce-x' },
        tp('msg.announcement_to_team', { equipe: team }),
        h('strong', { text: stateAnnouncement(a) })),
      !taken ? action('take', tp('msg.i_take')) : a.mine ? action('release', tp('msg.i_release')) : null,
      status);
  }

  function summaryFlipEl(m, bodyText) {
    let expanded = summaryFlipStore.isExpanded(m.id);
    let fullWrap = null;
    const summaryText = m.summary.trim();

    function launchFocus(triggerEl) {
      const a = m.author;
      const human = a && a.agent_type === HUMAN_TYPE;
      const authorLabel = authorName(a);
      const roleParts = !human && a ? [
        a.session_role && a.session_role !== authorLabel ? a.session_role : null,
        a.repo || null,
      ].filter(Boolean) : [];
      const roleLabel = roleParts.length ? roleParts.join(' · ') : null;
      const timeLabel = m.created_at ? `${when(m.created_at)} · #${m.id}` : `#${m.id}`;
      openFocusSheet({
        message: m,
        bodyText,
        renderText,
        renderLazyBlocks,
        authorLabel,
        roleLabel,
        timeLabel,
        canReply: actions.replyable(m),
        onReply: () => actions.triggerQuickReply(m),
        onQuote: (passage) => {
          window.dispatchEvent(new CustomEvent('agora:citer', {
            detail: { tid: m.thread_id, mid: m.id, message: m, passage, el: flipEl },
          }));
        },
        returnFocusEl: triggerEl || null,
      });
    }

    const summaryToggleBtn = h('button', {
      class: 'msg-summary-main',
      type: 'button',
      'aria-expanded': 'false',
      'aria-label': tp('msg.summary_flip_open_aria'),
    },
    h('span', { class: 'msg-flip-badge', text: tp('msg.summary_label') }),
    h('span', { class: 'msg-flip-cue' },
      h('span', { text: tp('msg.summary_flip_open') }),
      chevronDownIcon()));

    const summaryFocusBtn = h('button', {
      class: 'msg-focus-btn msg-summary-focus',
      type: 'button',
      title: tp('msg.focus_open_tip'),
      'aria-label': tp('msg.focus_open_tip'),
      onclick: (ev) => {
        ev.stopPropagation();
        launchFocus(summaryFocusBtn);
      },
    }, focusExpandIcon());

    const summaryFace = h('div', { class: 'msg-flip-face msg-flip-summary' },
      h('div', { class: 'msg-flip-summary-head' }, summaryToggleBtn, summaryFocusBtn),
      h('div', { class: 'msg-flip-summary-text', text: summaryText }));

    function buildFullWrap() {
      if (fullWrap) return fullWrap;
      const barFocusBtn = h('button', {
        class: 'msg-acc-btn msg-focus-btn',
        type: 'button',
        title: tp('msg.focus_open_tip'),
        'aria-label': tp('msg.focus_open_tip'),
        onclick: (ev) => {
          ev.stopPropagation();
          launchFocus(barFocusBtn);
        },
      }, focusExpandIcon(), h('span', { text: tp('msg.focus_btn') }));

      const barCollapseBtn = h('button', {
        class: 'msg-acc-btn msg-acc-collapse',
        type: 'button',
        title: tp('msg.summary_flip_close_aria'),
        'aria-label': tp('msg.summary_flip_close_aria'),
        onclick: (ev) => {
          ev.stopPropagation();
          collapseWithScroll();
        },
      }, h('span', { text: tp('msg.summary_flip_close') }), chevronUpIcon());

      const stickyBar = h('div', { class: 'msg-acc-bar' },
        h('span', { class: 'msg-acc-hint' },
          h('span', { class: 'msg-flip-badge', text: tp('msg.summary_label') }),
          h('span', { class: 'msg-acc-summary-one', text: summaryText, title: summaryText })),
        h('span', { class: 'msg-acc-actions' }, barFocusBtn, barCollapseBtn));

      const fullFace = h('div', { class: 'msg-flip-face msg-flip-full msg-body' },
        renderText(bodyText));

      fullWrap = h('div', { class: 'msg-acc-open' }, stickyBar, fullFace);
      return fullWrap;
    }

    const flipEl = h('div', {
      class: 'msg-flip ' + (expanded ? 'is-full' : 'is-summary'),
      'aria-expanded': String(expanded),
    }, expanded ? buildFullWrap() : summaryFace);

    function setExpandedState(next) {
      if (expanded === next) return;
      expanded = summaryFlipStore.setExpanded(m.id, next);
      flipEl.classList.toggle('is-full', expanded);
      flipEl.classList.toggle('is-summary', !expanded);
      flipEl.setAttribute('aria-expanded', String(expanded));
      flipEl.replaceChildren(expanded ? buildFullWrap() : summaryFace);
      if (expanded) renderLazyBlocks(flipEl);
    }

    function collapseWithScroll() {
      const anchor = flipEl.closest ? (flipEl.closest('.msg') || flipEl) : flipEl;
      const stream = flipEl.closest ? flipEl.closest('.thread-stream') : null;
      const cardTop = typeof anchor.getBoundingClientRect === 'function'
        ? anchor.getBoundingClientRect().top : null;
      const containerTop = stream && typeof stream.getBoundingClientRect === 'function'
        ? stream.getBoundingClientRect().top : 0;
      const needsScroll = shouldCollapseRestoreScroll(cardTop, containerTop);
      setExpandedState(false);
      if (needsScroll && typeof anchor.scrollIntoView === 'function') {
        const reduced = typeof window !== 'undefined'
          && typeof window.matchMedia === 'function'
          && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        anchor.scrollIntoView({ block: 'nearest', behavior: reduced ? 'auto' : 'smooth' });
      }
      if (typeof summaryToggleBtn.focus === 'function') {
        summaryToggleBtn.focus({ preventScroll: true });
      }
    }

    // Only the collapsed summary card opens on click; the expanded body is NEVER a click trap.
    flipEl.addEventListener('click', (ev) => {
      if (expanded) return;
      if (typeof window !== 'undefined' && typeof window.getSelection === 'function'
        && window.getSelection().toString().trim()) return;
      if (ev.target && ev.target.closest && ev.target.closest('.msg-focus-btn')) return;
      setExpandedState(true);
    });
    summaryFace.addEventListener('keydown', (ev) => {
      if (expanded || ev.target !== summaryToggleBtn) return;
      if (!shouldFlipOnKey(ev.key)) return;
      ev.preventDefault();
      setExpandedState(true);
    });

    return h('div', { class: 'msg-flip-stage' }, flipEl);
  }

  function messageEl(m, byId, group, withdrawal) {
    byId = byId || getMsgsById();
    if (m.kind === 'system') return pillEl({ m, membres: [m], rendu: eventRendering(m) });
    const human = m.author && m.author.agent_type === HUMAN_TYPE;
    const mine = human && !(m.author.externe || m.author.external);
    const col = m.author && m.author.session_code
      ? sessionStyle(m.author.session_code, m.author.repo) : null;
    const lentOwner = !human && m.author ? participantOwnerLabel(m.author, null) : null;
    const cls = 'msg ' + m.kind + (mine ? ' mine' : '') + (lentOwner ? ' msg-lent-agent' : '');
    const sid = m.author && m.author.session_id != null ? m.author.session_id : null;
    const av = mine ? null : h('span', { class: 'msg-av' + (working(sid) ? ' act-on' : ''), 'aria-hidden': 'true',
      dataset: sid != null ? { s: String(sid) } : null, text: initials(authorName(m.author)) });
    if (m.deleted) {
      return h('div', { class: cls, style: col, dataset: { mid: m.id } }, av, msgHead(m),
        h('div', { class: 'msg-body msg-deleted',
          text: tp('msg.deleted_by', { qui: m.deleted_by || '—', quand: when(m.deleted_at), raison: m.deleted_reason || '' }) }));
    }
    const seen = !!m.hidden && actions.viewHidden(m.thread_id);
    if (m.hidden && !seen) return actions.hiddenLine(m);
    const withdrawn = withdrawnOf(m) && !(withdrawal && withdrawal.depliee);
    if (withdrawn) {
      if (actions.locallyHiddenQuestion(m)) return actions.hiddenQuestionLine(m);
      return actions.retreatCardEl(m, byId, withdrawal, { cls, style: col, av, humain: mine });
    }
    const del = m._local ? { bouton: null, panneau: null }
      : carriesHide(m) ? { bouton: actions.menuMessage(m, mine), panneau: null }
        : mine ? actions.deleteControl(m) : { bouton: null, panneau: null };
    const head = msgHead(m, del.bouton);
    const menuAnchor = del.bouton && del.bouton.parentNode === head ? del.bouton : null;
    if (canReact(m)) head.insertBefore(reactButton(m), menuAnchor);
    if (actions.replyable(m)) head.insertBefore(actions.quickReplyButton(m), menuAnchor);
    const dataAttrs = m._local ? { localId: String(m.id) } : { mid: m.id };
    if (!human && m.author) {
      const bare = isExternalAgent(m.author)
        ? String(m.author.ref || m.author.name || '').toLowerCase()
        : String(m.author.name || (m.author.handle || '').split('@')[0] || '').toLowerCase();
      if (bare) dataAttrs.lentAgent = bare;
    }
    const localStateEl = m._local && m._etatLocal === 'envoi'
      ? h('div', { class: 'msg-dlv msg-dlv-local', text: tp('gs.sending_lower') })
      : null;
    if (isPureChoiceReply(m, byId)) {
      const parent = byId.get(m.reply_to);
      const optTexts = questionOptionTexts(parent) || [];
      const { matched } = matchReplyOptions(m.content, optTexts);
      const letters = [...matched].sort((a, b) => a - b).map((i) => String.fromCharCode(65 + i)).join(', ');
      const who = authorName(m.author);
      const fullText = String(m.content || '').trim();
      const shortText = fullText.length > 55 ? fullText.slice(0, 54) + '…' : fullText;
      const summary = letters ? `${who} — ✓ ${letters} · ${shortText}` : `${who} — ✓ ${shortText}`;
      const detail = h('div', { class: 'msg-sys-detail', hidden: true },
        h('div', { class: 'msg-sys-detail-x', text: fullText }));
      const detailBtn = fullText.length > 55 ? h('button', {
        class: 'msg-sys-link', type: 'button', 'aria-expanded': 'false', text: tp('msg.detail'),
        onclick: () => {
          detail.hidden = !detail.hidden;
          detailBtn.setAttribute('aria-expanded', String(!detail.hidden));
        },
      }) : null;
      return h('div', { class: 'msg-sys', dataset: { mid: m.id }, role: 'note' },
        h('span', { class: 'msg-sys-rang' },
          h('span', { class: 'msg-sys-pill' },
            h('span', { class: 'msg-sys-x', text: summary }),
            h('span', { class: 'msg-sys-t', text: when(m.created_at) }),
            detailBtn)),
        detail);
    }
    if (isStandaloneCarrier(m)) return carrierCapsuleEl(m);
    const carriedFiles = messageFiles(m);
    const useLargeLegacy = !!(m.attachment && displayOf(m) === 'large' && !m._mergedFiles
      && !(Array.isArray(m.files) && m.files.length > 1));
    const useFilesBelow = !useLargeLegacy && carriedFiles.length > 0;
    const bodyText = (m.attachment || carriedFiles.length) ? noCarrierText(m.content) : m.content;
    const flipEligible = isSummaryFlipEligible(m, { viewer: getCurrentUser(), bodyText, width: window.innerWidth });
    const el = h('div', { class: cls + (seen ? ' msg-masque-seen' : '') + (m._local ? ' msg-local' : ''), style: col, dataset: dataAttrs }, av, head,
      seen ? actions.hiddenHead(m) : null,
      m.reply_to ? replyLine(m, byId) : null,
      !flipEligible && m.summary ? h('div', { class: 'msg-summary' }, h('strong', { text: tp('msg.summary_colon') }), refNodes(m.summary)) : null,
      m.viewed_doc ? pillDoc(m) : null,
      useLargeLegacy ? attachmentEl(m) : null,
      m.secret ? secretEl(m)
        : flipEligible ? summaryFlipEl(m, bodyText)
          : (m.attachment || carriedFiles.length) ? (bodyText
            ? h('div', { class: 'msg-body' }, renderText(bodyText)) : null)
            : h('div', { class: 'msg-body' }, renderText(m.content)),
      useFilesBelow ? messageFilesEl(m, carriedFiles) : null,
      announcementEl(m),
      requestOptionsEl(m, byId),
      reactionsRow(m),
      m._local ? localStateEl : (mine ? deliveryEl(m.delivery) : null),
      (m.evidence || []).map(evidenceEl),
      m.secret_like && m.secret_like.length ? h('div', { class: 'msg-secret',
        text: tp('msg.published_despite_guard', { secrets: m.secret_like.join(', ') }) }) : null,
      del.panneau);
    if (canReact(m)) {
      el.classList.add('rx-ok');
      longPress(el, m, actions.messageText(m));
    }
    if (group && group.length > 1) {
      el.dataset.groupe = group.map((x) => x.id).join(',');
      el.append(...group.slice(1).map((x) => h('span', { class: 'msg-ancre', dataset: { mid: x.id }, 'aria-hidden': 'true' })));
    }
    return el;
  }

  return { messageEl, msgHead, replyLine };
}
