/*
 * Agora v2 — the user's interface, documents-screen-views.js: detail views mounted inside
 * the thread document layer managed by documents-screen.js — Markdown document reading
 * (with remarks, pin/archive controls and read-only reopen banner) and the grid of files
 * exchanged in the thread.
 *
 * Native ES module, no build tool; imported lazily through documents-screen.js.
 */

import { tp } from './i18n-pure.js';
import { $, api, clear, errorBox, h, navigate, doSessionName, when } from './core.js';
import { registerPoll } from './poll.js';
import { POLL_DELAY_MS } from './core-pure.js';
import { layerPath, threadPath } from './documents-screen-pure.js';
import {
  doneHelp, archivePath, attachmentArchivePath, erasePath, pinPath,
  attachmentKind, archivedOnesLabel, archiveBannerLabel, filesLabel, finishedLabel,
  archivedAttachmentLabel, archivedDocumentMessage, partitionAttachments,
  carriesAttachmentArchive, openingRef, deletionRefusal, archiveReturn,
} from './documents-pure.js';
import { loadRemarks, setAffordanceScroll, composeRemark, suppression, downloadMarkdown } from './documents.js';
import { imageFrame, icon, pinIcon, audioReader, textReader, download, zoneVideo } from './attachments.js';
import { detectAttachmentReader } from './readers-pure.js';
import { inlineReaderCard } from './readers.js';
import { divertAnswer, recordImages } from './viewer.js';
import { authorName, eraseWindow, menuPoints, rememberRefs, renderText, renderMermaid } from './messages.js';
import { readableSize } from './attachments-pure.js';

// -- a Markdown document: reading, remarks on the right --------------------------------------

export async function mountMarkdown(ctx, id) {
  const cur = ctx.getLayer();
  if (!cur) return;
  const { tid } = cur;
  cur.titreDoc.textContent = tp('de.doc_n', { id });
  let d;
  try {
    d = await api('GET', `/api/v3/threads/${tid}/documents/${id}`);
  } catch (e) {
    const active = ctx.getLayer();
    if (active && active.tid === tid && active.ref === `d${id}`) {
      clear(active.corps).appendChild(h('div', { class: 'doc-reading-empty' }, errorBox(e)));
    }
    return;
  }
  const activeAfterFetch = ctx.getLayer();
  if (!activeAfterFetch || activeAfterFetch.tid !== tid || activeAfterFetch.ref !== `d${id}`) return;
  rememberRefs(d && d.refs, d && d.content ? [d.content] : []);
  // The old number opens the document through `deck_id`.
  // Without that field (server not deployed yet), Markdown reading stays.
  const ref = openingRef(id, d.deck_id);
  if (ref && ref !== `d${id}`) {
    navigate(layerPath(tid, ref), true);
    return;
  }
  const actionError = h('div', { class: 'doc-archive-err', role: 'alert' });
  const paint = (doc) => {
    const layer = ctx.getLayer();
    if (!layer || layer.tid !== tid || layer.ref !== `d${id}`) return;
    clear(actionError);
    clear(layer.fin);
    clear(layer.outils);
    layer.titreDoc.textContent = doc.title;
    layer.fin.appendChild(h('span', { class: 'doc-sign lire', text: tp('msg.to_read') }));
    // No more "Delete": the document is archived (⋯, "I'm done"); "Erase permanently…"
    // for a secret sits at the bottom of ⋯.
    const mdBody = h('div', { class: 'msg-body doc-body' }, renderText(doc.content));
    const left = h('div', { class: 'doc-reading-g' },
      h('p', { class: 'doc-reading-meta', text: tp('de.posted_meta', { qui: doSessionName(doc.author), quand: when(doc.created_at), tid: doc.thread_id }) }),
      h('div', { class: 'doc-actions' },
        h('button', { class: 'btn small', type: 'button', text: tp('de.download_md'),
          title: tp('de.download_md_tip'),
          onclick: () => downloadMarkdown(doc) })),
      mdBody,
      doc.secret_like && doc.secret_like.length ? h('div', { class: 'msg-secret',
        text: tp('de.secret_guard_warn', { liste: doc.secret_like.join(', ') }) }) : null);
    const remarks = h('div', { class: 'card doc-remarks', dataset: { doc: doc.id } });
    remarks.__doc = doc;
    const right = h('aside', { class: 'doc-reading-d' }, remarks);
    const threadBannerHost = h('div', { class: 'doc-archive-host' });
    const ban = archiveBanner(doc, () => archiveAction(doc, 'restore'));
    clear(layer.corps).append(...[threadBannerHost, ban, actionError, h('div', { class: 'doc-reading' }, left, right)].filter(Boolean));
    loadRemarks(remarks);
    setAffordanceScroll(left);
    renderMermaid().then(() => setAffordanceScroll(left));
    if (document.fonts) document.fonts.ready.then(() => setAffordanceScroll(left));
    ctx.readThread(tid).then((t) => {
      const live = ctx.getLayer();
      if (!live || live.tid !== tid || live.ref !== `d${id}` || !t) return;
      clear(threadBannerHost);
      const reopenBanner = ctx.renderReopenBanner(t, tid, actionError, () => paint(doc));
      if (reopenBanner) threadBannerHost.appendChild(reopenBanner);
      const archivable = !doc.archived_at && t.state === 'open';
      const human = ctx.threadHuman(t);
      if (archivable) {
        const ep = !!doc.pinned_at;
        const bPin = h('button', { class: `trv-pin-b${ep ? ' on' : ''}`, type: 'button',
          'aria-pressed': String(ep),
          title: ep ? tp('de.pin_on_tip') : tp('de.pin_off_tip'),
          onclick: () => pinAction(doc, ep ? 'unpin' : 'pin') },
        pinIcon(ep, 13),
        h('span', { text: tp(ep ? 'rx.e_pin' : 'sec.mark_pin') }));
        live.outils.append(bPin);
        live.outils.append(h('button', { class: 'btn small doc-finished', type: 'button', text: finishedLabel(), title: doneHelp(),
          onclick: () => archiveAction(doc, 'archive') }));
      }
      if (archivable || human) live.outils.append(menuArchiver(doc, archivable, human));
      // The remark field follows the thread composer; an archived document no longer receives writes.
      if (archivable && human) right.appendChild(composeRemark(doc));
    });
  };
  async function pinAction(doc, action) {
    clear(actionError);
    try {
      const update = await api('POST', pinPath(tid, 'texte', doc.id, action));
      paint(update && update.id ? { ...doc, ...update } : doc);
    } catch (e) {
      const light = archivedDocumentMessage(e);
      actionError.appendChild(light
        ? h('div', { class: 'error-line', role: 'alert', text: light })
        : errorBox(e));
    }
  }
  async function archiveAction(doc, action) {
    clear(actionError);
    try {
      const update = await api('POST', archivePath(tid, 'texte', doc.id, action));
      paint(update && update.id ? { ...doc, ...update } : doc);
    } catch (e) {
      const light = archivedDocumentMessage(e);
      actionError.appendChild(light
        ? h('div', { class: 'error-line', role: 'alert', text: light })
        : errorBox(e));
    }
  }
  function menuArchiver(doc, archivable, human) {
    const menu = h('div', { class: 'trv-menu', hidden: true });
    const b = h('button', { class: 'docv-b trv-menu-b', type: 'button', text: '…',
      'aria-label': tp('de.more_options'), 'aria-expanded': 'false', title: tp('de.more_options') });
    const close = () => { menu.hidden = true; b.setAttribute('aria-expanded', 'false'); };
    const item = archivable ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('de.archive'),
      title: tp('de.archive_doc_tip') }) : null;
    const done = archivable ? h('button', { class: 'chip trv-arch doc-finished-m', type: 'button', text: finishedLabel(), title: doneHelp() }) : null;
    for (const x of [done, item].filter(Boolean)) {
      x.addEventListener('click', () => { close(); archiveAction(doc, 'archive'); });
    }
    const erase = human ? h('button', { class: 'chip trv-eff', type: 'button', text: tp('de.erase_perm_dots'),
      title: tp('de.erase_secret_tip') }) : null;
    if (erase) {
      erase.addEventListener('click', () => {
        close();
        eraseWindow({ genre: 'document', nom: doc.title, chemin: erasePath(tid, 'document', doc.id), rangeable: archivable,
          apres: () => navigate(threadPath(tid)) });
      });
    }
    menu.append(...[done, item, done && erase ? h('div', { class: 'trv-menu-sep', role: 'separator' }) : null, erase].filter(Boolean));
    b.addEventListener('click', () => {
      const opened = menu.hidden;
      menu.hidden = !opened;
      b.setAttribute('aria-expanded', String(opened));
    });
    return h('div', { class: 'trv-menu-corner' }, b, menu);
  }
  paint(d);
  // The discreet poll of the former page: only the list of remarks.
  // The reread carries a poll timeout: beyond it, a missed tick.
  activeAfterFetch.minuteur = registerPoll('doc-remarks', () => {
    if (ctx.getLayer() && !ctx.activeInput()) {
      const card = $('.layer-doc .doc-remarks');
      if (card) loadRemarks(card, { delaiMs: POLL_DELAY_MS });
    }
  }, {
    intervalMs: 20000,
    sse: 'slow',
    respectHidden: true,
  });
}

/** The banner "Archived by X, on … — Restore". */
function archiveBanner(d, restore) {
  if (!d || !d.archived_at) return null;
  const b = h('button', { class: 'btn small', type: 'button', text: tp('de.restore') });
  b.addEventListener('click', restore);
  return h('div', { class: 'doc-archive', role: 'status' },
    h('span', { text: archiveBannerLabel(d.archived_by, when(d.archived_at)) }),
    h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }),
    b);
}

// -- the files exchanged in the thread: a plain grid ------------------------------------------

/**
 * The grid also reads archived attachments (`?archived=true`), hidden by default behind
 * "Archived · N". `back`: { texte, annuler }, the return line that follows an action.
 */
export async function mountFiles(ctx, back) {
  const cur = ctx.getLayer();
  if (!cur) return;
  const { tid } = cur;
  if (!back) clear(cur.corps).appendChild(h('div', { class: 'doc-reading-empty faint', text: tp('common.loading') }));
  let attachments;
  let thread;
  try {
    [attachments, thread] = await Promise.all([
      api('GET', `/api/v3/threads/${tid}/attachments?limit=200&order=recent&archived=true`),
      ctx.readThread(tid),
    ]);
  } catch (e) {
    const active = ctx.getLayer();
    if (active && active.tid === tid && active.ref === 'files') {
      clear(active.corps).appendChild(h('div', { class: 'doc-reading-empty' }, errorBox(e)));
    }
    return;
  }
  const layer = ctx.getLayer();
  if (!layer || layer.tid !== tid || layer.ref !== 'files') return;
  const all = (attachments && attachments.items) || [];
  // A server older than this feature ignores `archived`: everything is alive.
  // Archive, restore, erase: the human taking part in the thread.
  const batch = all.some(carriesAttachmentArchive) ? { humain: ctx.threadHuman(thread) } : null;
  const { vivantes: aliveOnes, archivees: archivedOnes } = partitionAttachments(all);
  if (!archivedOnes.length) layer.archivees = false;
  const shown = layer.archivees ? archivedOnes : aliveOnes;
  // The thread's images become the viewer's sequence.
  recordImages(tid, shown.map((p) => ({ ...p, auteur: p.author })));
  const total = Math.max(aliveOnes.length, ((attachments && attachments.total) || 0) - archivedOnes.length);
  const account = h('p', { class: 'fich-account faint', role: 'status',
    text: total ? filesLabel(total) : tp('de.no_shared_files') });
  const filter = archivedOnes.length ? h('button', { class: `chip fich-filter${layer.archivees ? ' on' : ''}`, type: 'button',
    'aria-pressed': String(!!layer.archivees), text: archivedOnesLabel(archivedOnes.length),
    title: layer.archivees ? tp('de.back_files_tip') : tp('de.show_archived_tip'),
    onclick: () => { layer.archivees = !layer.archivees; mountFiles(ctx, {}); } }) : null;
  const backLine = back && back.texte ? h('div', { class: 'fich-back', role: 'status' },
    h('span', { text: back.texte }),
    back.annuler ? h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: back.annuler }) : null) : null;
  const empty = layer.archivees ? tp('de.no_archived_files') : tp('de.no_files_yet');
  clear(layer.corps).append(h('div', { class: 'fich-body' },
    h('div', { class: 'fich-head' }, account, filter), backLine,
    shown.length ? h('div', { class: 'fich-grid' }, shown.map((p) => fileCard(ctx, tid, p, batch)))
      : h('div', { class: 'faint', text: empty })));
  // "Reply on this image" (viewer): the remark on a file remains the reply to its
  // carrier message. Return to the thread, whose composer prepares the reply (thread.js,
  // event "agora:reponse-image").
  divertAnswer((t, attachment) => {
    const live = ctx.getLayer();
    if (!live || live.tid !== t) return;
    navigate(threadPath(t));
    let attempts = 20; // the thread sheet may still be loading
    const tryValue = () => {
      if ($(`.composer[data-fil="${t}"]`)) {
        dispatchEvent(new CustomEvent('agora:reponse-image', { detail: { tid: t, piece: attachment } }));
        return;
      }
      if (attempts-- > 0) setTimeout(tryValue, 100);
    };
    setTimeout(tryValue, 60);
  });
}

/**
 * The card of a file: thumbnail for an image (click opens the thread viewer), inline player
 * for video/audio, escaped text or inline reader for supported formats, icon otherwise;
 * name, size, author, time, "Download". With `batch`, the ⋯ menu archives/restores and
 * offers "Erase permanently…".
 */
function fileCard(ctx, tid, p, batch) {
  const kind = attachmentKind(p.type);
  const attachment = { id: p.id, name: p.name, type: p.type, size: p.size,
    message_id: p.message_id, auteur: p.author, created_at: p.created_at };
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const archivee = !!p.archived_at;
  const card = h('div', { class: `fich-card${archivee ? ' archived' : ''}` });
  const upper = batch ? null : suppression(tid, { genre: kind || 'fichier', id: p.id, titre: p.name, message_id: p.message_id },
    () => card.remove());
  const restore = archivee && batch.humain ? h('button', { class: 'btn small', type: 'button', text: tp('de.restore'),
    title: tp('de.restore_file_tip'), onclick: () => attachmentAction(ctx, tid, p, 'restore', status) }) : null;
  const readingInfo = detectAttachmentReader(attachment);
  let body;
  let alreadyOpen = false;
  if (kind === 'image') body = imageFrame(tid, attachment);
  else if (kind === 'video') body = zoneVideo(tid, attachment);
  else if (kind === 'audio') body = audioReader(tid, attachment);
  else if (readingInfo) {
    alreadyOpen = true;
    body = inlineReaderCard(tid, attachment, {
      compact: true,
      telecharger: (st) => download(tid, attachment, st || status),
    });
  } else if (kind === 'texte') {
    const zone = h('div', { class: 'pfc-text' });
    textReader(tid, attachment).then((el) => zone.replaceWith(el));
    body = zone;
  } else {
    body = h('span', { class: 'fich-ic', 'aria-hidden': 'true' },
      icon(kind === 'zip' ? 'archive' : kind === 'pdf' ? 'pdf' : 'fichier', '30'));
  }
  const footerActions = [
    alreadyOpen ? null : h('button', { class: 'btn small', type: 'button', text: tp('de.download'), title: tp('de.save_file', { nom: p.name }),
      onclick: () => download(tid, attachment, status) }),
    restore,
    !batch ? upper.bouton : batch.humain ? fileMenu(ctx, tid, p, archivee, status) : null,
  ].filter(Boolean);
  const parentDocId = Number(p.deck_id || p.document_id || 0);
  const parentDocRef = parentDocId > 0 ? `t${parentDocId}` : null;
  const parentDocLabel = p.document_title || p.deck_title || (parentDocId > 0 ? `#${parentDocId}` : '');
  const parentDocLink = parentDocRef
    ? h('button', {
      class: 'fich-c-doc',
      type: 'button',
      title: tp('docs.from_doc', { titre: parentDocLabel }),
      text: tp('docs.from_doc', { titre: parentDocLabel }),
      onclick: () => ctx.openDocumentsScreen(tid, parentDocRef),
    })
    : null;
  card.append(...[
    body,
    alreadyOpen ? null : h('div', { class: 'fich-c-name', text: p.name, title: p.name }),
    parentDocLink,
    h('div', { class: 'fich-c-meta',
      text: [alreadyOpen ? null : readableSize(p.size || 0), authorName(p.author), when(p.created_at)].filter(Boolean).join(' · ') }),
    archivee ? h('div', { class: 'fich-c-arch', text: archivedAttachmentLabel(p.archived_by, when(p.archived_at)) }) : null,
    footerActions.length ? h('div', { class: 'fich-c-act' }, ...footerActions) : null,
    status, upper ? upper.panneau : null].filter(Boolean));
  return card;
}

/**
 * The ⋯ menu of a file: Archive (a thread file; that of a review deck is archived with its
 * block), then "Erase permanently…".
 */
function fileMenu(ctx, tid, p, archivee, status) {
  const items = [];
  const archivable = !archivee && p.message_id !== null && p.message_id !== undefined;
  if (archivable) {
    items.push({ libelle: tp('de.archive'), titre: tp('de.archive_file_tip'),
      agir: () => attachmentAction(ctx, tid, p, 'archive', status) });
  }
  items.push({ libelle: tp('de.erase_perm_dots'), danger: true, titre: tp('de.erase_secret_tip'),
    agir: () => eraseWindow({ genre: 'piece', nom: p.name, chemin: erasePath(tid, 'piece', p.id), rangeable: archivable,
      apres: () => mountFiles(ctx, { texte: tp('de.erased_ret', { nom: p.name }) }) }) });
  return menuPoints(items, tp('de.actions_on', { nom: p.name }));
}

/**
 * Archive or restore an attachment, then reread the grid; archiving leaves its return line
 * with "Cancel".
 */
async function attachmentAction(ctx, tid, p, action, status) {
  try {
    await api('POST', attachmentArchivePath(tid, p.id, action));
  } catch (e) {
    const light = deletionRefusal(e);
    clear(status).appendChild(light ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
    return;
  }
  const layer = ctx.getLayer();
  if (!layer || layer.tid !== tid || layer.ref !== 'files') return;
  mountFiles(ctx, action === 'archive'
    ? { texte: archiveReturn(p.name), annuler: () => attachmentAction(ctx, tid, p, 'restore', status) }
    : { texte: tp('de.restored_ret', { nom: p.name }) });
}
