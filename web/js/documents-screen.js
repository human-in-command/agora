/*
 * Agora v2 — the user's interface, documents-screen.js: the single layer of a thread's
 * document (instead of the former full-screen view with filters). Opening a document
 * (Markdown, review deck) or the exchanged files replaces the center, the rail and, on
 * desktop, the list of threads: the layer takes the full width under the menu. On a phone it
 * is already full screen.
 *
 * At the top, a breadcrumb "← <thread> › <document>": the arrow (and Escape outside input,
 * and the browser's Back button) leads back to the thread, at its position. The thread stays
 * mounted underneath, inert: nothing moves, nothing reloads. No cross, no layer underneath.
 *
 * The address carries the state (documents-screen-pure.js, tested): /threads/<id>/doc/t5 (review
 * deck), /threads/<id>/doc/d73 (Markdown), /threads/<id>/files (the grid of exchanged files).
 * The server serves the page for any screen path (fallback of app.py,
 * chemins.est_chemin_ecran): direct reload works, with no route to add.
 * `openDocumentsScreen` keeps its name: IT is what navigates, all opening paths go through
 * it (rail card, system lines of the thread, pill of a message).
 *
 * The review deck mounts the block screen (decks-screen.js) in the layer, without its back
 * button or header: the breadcrumb carries the title, the sign, "Afficher" and the "…" menu.
 * Markdown is read like the former page (rendering of the message engine, remarks and input
 * on the right, "Télécharger (.md)"). The thread's files are shown as a plain grid; an image
 * opens in the viewer browsing the images of that thread, and the remark on a file stays as
 * today: the reply to its carrier message.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { $, api, clear, errorBox, h, HUMAN_TYPE, navigate, doSessionName, when, timeDateWhen } from './core.js';
import { registerPoll } from './poll.js';
import { POLL_DELAY_MS } from './core-pure.js';
import { layerPath, threadPath, validRef } from './documents-screen-pure.js';
import { doneHelp, archivePath, attachmentArchivePath, erasePath, pinPath, detachPath, isAttachedDocument,
  attachedThreadsBadge, originThreadInfo, attachmentKind, archivedOnesLabel, archiveBannerLabel,
  filesLabel, finishedLabel, archivedAttachmentLabel, archivedDocumentMessage, partitionAttachments, carriesAttachmentArchive, openingRef,
  deletionRefusal, archiveReturn, lineState, pageTag, wordsOf, lineNature, isNew, isNote, whatsNewLabel, dateRange as filedDate,
  filedWord, stateWord, lineAccount, lineHelp as docLineHelp, fileAwayHelp, sign, signClass } from './documents-pure.js';
import { loadRemarks, loadViewDocsThread, setAffordanceScroll, composeRemark, suppression, downloadMarkdown } from './documents.js';
import { imageFrame, icon, pinIcon, audioReader, textReader, download, zoneVideo } from './attachments.js';
import { detectAttachmentReader } from './readers-pure.js';
import { inlineReaderCard } from './readers.js';
import { divertAnswer, recordImages } from './viewer.js';
import { authorName, eraseWindow, menuPoints, rememberRefs, renderText, renderMermaid } from './messages.js';
import { proposalsLabel, documentProposals, threadBannerState, threadReopenPath } from './decks-pure.js';
import { readableSize } from './attachments-pure.js';
import { DOC_FILTERS, CONTENT_TYPES, docProgress, docRound, docPreviewAttachmentIds, docExcerpt,
  matchesContentType, isDraftDocument, isAgentNote, isReading } from './all-documents-pure.js';
import { buildDocumentCard, cardIcon } from './document-card.js';
import { mountWork } from './decks-screen.js';

let layer = null;       // { tid, ref, racine, corps, titreDoc, fin, outils, travail,
                         // minuteur, avant }
let promiseThread = null;  // the read of the thread of the open layer (title, state,
                         // participants)

/**
 * The thread of the layer, read once: breadcrumb title, state and participants (the input of
 * a remark follows the same condition as the thread composer). null if the read fails:
 * reading stays.
 */
function readThread(tid) {
  if (!promiseThread) promiseThread = api('GET', `/api/v3/threads/${tid}`).catch(() => null);
  return promiseThread;
}

/** Does the human take part in the thread (same rule as the thread sheet)? */
function threadHuman(t) {
  if (!t) return false;
  if (t.scope === 'team') return !!t.me_participant;
  return (t.participants || []).some((p) => p.agent_type === HUMAN_TYPE);
}

/** An input has focus in the layer: the discreet poll steps aside. */
function activeInput() {
  const a = document.activeElement;
  return !!(layer && a && layer.racine.contains(a) && a.matches('input, textarea, select'));
}

// -- the entry point
// -------------------------------------------------------------------------

/**
 * Opens the layer of document `ref` ('t<n>' deck, 'd<n>' Markdown, 'files' the grid) of
 * thread `tid`: the address is set, the router (app.js) responds by mounting the layer. A
 * single path, from the rail as from the thread's system lines or the pill of a message.
 */
export function openDocumentsScreen(tid, ref) {
  if (!validRef(ref)) return;
  navigate(layerPath(tid, ref));
}

/**
 * What the address asks for: `demande` { tid, ref } mounts the layer (or changes it), null
 * (or a request without a reference: the thread without a layer) unmounts it. Called by the
 * router at each navigation, going and Back alike. Nothing if the requested layer is already
 * open.
 */
export function updateLayerDocument(request) {
  const d = request && request.ref ? request : null;
  if (layer && (!d || d.tid !== layer.tid || d.ref !== layer.ref)) unmount();
  if (!d || layer) return;
  mount(d);
}

// -- mounting
// --------------------------------------------------------------------------------

function mount({ tid, ref }) {
  const layout = $('#threads-layout');
  if (!layout) return;
  const main = $('#thread-main');
  // The breadcrumb: "← <thread> › <document>". The arrow leads back to the thread: no cross,
  // no layer underneath.
  const threadTitle = h('span', { class: 'breadcrumb-thread-t', text: tp('de.thread_n', { tid }) });
  const back = h('button', { class: 'breadcrumb-thread', type: 'button', title: tp('de.back_thread') },
    h('span', { class: 'breadcrumb-arrow', 'aria-hidden': 'true', text: '←' }), threadTitle);
  back.addEventListener('click', () => navigate(threadPath(tid)));
  const docTitle = h('h1', { class: 'breadcrumb-title',
    text: ref === 'files' ? tp('de.thread_files')
      : ref === 'docs' ? tp('de.thread_docs')
      : ref[0] === 't' ? tp('common.loading') : tp('docs.w_doc_Nom') });
  const end = h('div', { class: 'breadcrumb-end' });
  // "Afficher", the filters and the "…" menu of a review deck are placed here, at the right
  // of the same bar. Empty for the rest.
  const tools = h('div', { class: 'breadcrumb-tools' });
  const body = h('div', { class: 'layer-body' });
  const root = h('div', { class: 'layer-doc', role: 'region',
    'aria-label': ref === 'files' ? tp('de.thread_files')
      : ref === 'docs' ? tp('de.thread_docs') : tp('de.thread_doc') },
    h('header', { class: 'layer-breadcrumb' }, back,
      h('span', { class: 'breadcrumb-chevron', 'aria-hidden': 'true', text: '›' }),
      docTitle, end, tools),
    body);
  layer = { tid, ref, racine: root, corps: body, titreDoc: docTitle, fin: end, outils: tools, travail: null, minuteur: null,
    avant: document.activeElement };
  // The thread stays mounted underneath, inert, in its column: it waits for the return, its
  // scroll position is its own, the 5 s poll keeps it up to date. The thread list is masked
  // with it: it keeps its place in the grid, hence its position, and comes back on unmount.
  if (main) { main.inert = true; main.setAttribute('aria-hidden', 'true'); }
  const side = $('.thread-side', layout);
  if (side) { side.inert = true; side.setAttribute('aria-hidden', 'true'); }
  layout.classList.add('docs-open');
  layout.appendChild(root);
  document.addEventListener('keydown', keyStroke);
  back.focus({ preventScroll: true });
  // The thread title: the sheet underneath already has it, the API confirms it (and carries
  // the state for the input of a remark).
  const alreadyLa = $('.thread-title', main);
  if (alreadyLa && alreadyLa.textContent) threadTitle.textContent = alreadyLa.textContent;
  readThread(tid).then((t) => {
    if (!layer || layer.tid !== tid || !t) return;
    layer.fil = t;
    if (t.subject) {
      threadTitle.textContent = t.subject;
      back.title = tp('de.back_thread_named', { subject: t.subject });
    }
  });
  if (ref === 'files') mountFiles();
  else if (ref === 'docs') mountDocsThread();
  else if (ref[0] === 't') mountWorkLayer(Number(ref.slice(1)));
  else mountMarkdown(Number(ref.slice(1)));
}

async function mountDocsThread(activeFilter = '', activeContentType = '') {
  const { tid } = layer;
  clear(layer.corps).append(h('div', { class: 'fich-body' },
    h('div', { class: 'faint', text: tp('de.loading_docs') })));
  let view;
  try {
    view = await loadViewDocsThread(tid, () => { if (layer && layer.tid === tid && layer.ref === 'docs') mountDocsThread(activeFilter, activeContentType); });
  } catch (e) {
    if (layer && layer.tid === tid && layer.ref === 'docs') {
      clear(layer.corps).append(h('div', { class: 'doc-reading-empty' }, errorBox(e)));
    }
    return;
  }
  if (!layer || layer.tid !== tid || layer.ref !== 'docs') return;
  const { cl, total, summaries, file, togglePin } = view;
  clear(layer.outils).append(
    h('button', { class: 'btn small', type: 'button', text: tp('de.see_attachments'),
      onclick: () => openDocumentsScreen(tid, 'files') }),
  );
  const allDocs = [...(cl.epingles || []), ...(cl.pourToi || []), ...(cl.ranges || []), ...(cl.notes || [])];
  const matchesFilter = (l, flt) => {
    const raw = (l && l.raw) || l;
    if (activeContentType && !matchesContentType(raw, activeContentType)) return false;
    if (!flt) return !isDraftDocument(raw) && !isAgentNote(raw) && !(raw && raw.archived_at);
    if (flt === 'to_decide') return !isDraftDocument(raw) && !isAgentNote(raw) && !(raw && raw.archived_at) && !isReading(raw && raw.nature);
    if (flt === 'to_read') return !isDraftDocument(raw) && !isAgentNote(raw) && !(raw && raw.archived_at) && isReading(raw && raw.nature);
    if (flt === 'agent_notes') return isAgentNote(raw) && !(raw && raw.archived_at);
    if (flt === 'drafts') return isDraftDocument(raw) && !(raw && raw.archived_at);
    if (flt === 'archived') return !!(raw && raw.archived_at);
    return true;
  };
  const renderCard = (l, group) => {
    const raw = (l && l.raw) || l;
    const decide = lineNature(l) === 'decide';
    const pinValue = group === 'epingle' || !!l.pinned_at;
    const isFiled = !!(lineState(l) && lineState(l).state === 'filed');
    const fresh = isNew(l) ? '' : whatsNewLabel(l.news);
    const newItem = (group === 'pour' || (group === 'epingle' && !isNote(l) && !isFiled)) && isNew(l);
    const summary = summaries && summaries.get(l.cle);
    const count = summary ? summary.total : 0;
    const isSingleDoc = wordsOf(l).nom === 'document';
    const whenAt = filedDate(l);
    const rawHead = group === 'note' ? tp('docs.state_note')
      : group === 'range' ? `${filedWord(l)}${whenAt ? ` · ${when(whenAt)}` : ''}`
      : group === 'epingle' ? (isFiled ? filedWord(l) : isNote(l) ? tp('docs.state_note') : stateWord(l))
      : stateWord(l);
    const head = (fresh && rawHead === tp('docs.state_modifie')) ? '' : rawHead;
    const metaParts = [
      head,
      group !== 'range' && (decide || count) ? lineAccount(l, count) : null,
      authorName(l.auteur),
    ].filter(Boolean);
    const timestamp = group === 'range' ? ''
      : ((group === 'pour' || group === 'epingle') ? timeDateWhen(l.created_at) : when(l.created_at));
    const baseTip = docLineHelp(l);

    let signLabel = '';
    let signCls = '';
    if ((group === 'pour' || group === 'epingle') && decide) {
      signLabel = sign(l);
      signCls = signClass(l);
    } else if (l.archived_at) {
      signLabel = tp('core.palier_archive');
      signCls = 'archive';
    } else if (group === 'note') {
      signLabel = tp('docs.state_note');
      signCls = 'note';
    } else if (group === 'range') {
      signLabel = filedWord(l);
      signCls = 'range';
    } else if (newItem) {
      signLabel = tp('docs.state_nouveau');
      signCls = 'neuf';
    } else if (fresh) {
      signLabel = tp('docs.state_modifie');
      signCls = 'modifie';
    } else {
      signLabel = stateWord(l);
      signCls = 'ouvert';
    }

    const extraBadges = [];
    if (fresh && signCls !== 'modifie' && group !== 'range') {
      extraBadges.push({ label: tp('docs.state_modifie'), cls: 'modifie', title: fresh });
    }
    const origin = originThreadInfo(raw);
    if (origin) {
      extraBadges.push({ label: origin.shortLabel, cls: 'origin', title: origin.label });
      if (origin.readonly) {
        extraBadges.push({ label: tp('docs.attached_readonly'), cls: 'ro' });
      }
    } else {
      const sharedBadge = attachedThreadsBadge(raw);
      if (sharedBadge) extraBadges.push(sharedBadge);
    }

    const actions = [];
    if (isAttachedDocument(raw) && l.genre === 'travail') {
      const detachBtn = h('button', {
        class: 'btn small',
        type: 'button',
        title: tp('docs.detach_tip'),
        text: tp('docs.detach_btn'),
      });
      detachBtn.addEventListener('click', async (ev) => {
        ev.stopPropagation();
        detachBtn.disabled = true;
        try {
          await api('POST', detachPath(tid, l.id), {});
          if (layer && layer.tid === tid && layer.ref === 'docs') {
            mountDocsThread(activeFilter, activeContentType);
          }
        } catch (err) {
          detachBtn.disabled = false;
        }
      });
      actions.push(detachBtn);
    }
    if (togglePin && !l.archived_at) {
      const pinBtn = h('button', {
        class: `doc-l-pin${pinValue ? ' on' : ''}`,
        type: 'button',
        'aria-pressed': String(pinValue),
        title: pinValue ? tp('docs.pin_on_tip') : tp('docs.pin_off_tip'),
        'aria-label': tp(pinValue ? 'docs.unpin_aria' : 'docs.pin_aria', { titre: l.titre }),
      }, pinIcon(pinValue, 13));
      pinBtn.addEventListener('click', (ev) => { ev.stopPropagation(); togglePin(l); });
      actions.push(pinBtn);
    }
    if (group === 'pour' && file && l.genre === 'travail') {
      const fileBtn = h('button', {
        class: 'docs-r-file',
        type: 'button',
        title: fileAwayHelp(l),
        'aria-label': tp(decide ? 'docs.file_no_reply_aria' : 'docs.file_aria', { titre: l.titre }),
      }, cardIcon('check', 14), h('span', { class: 'docs-r-file-l', text: tp('docs.dismiss') }));
      fileBtn.addEventListener('click', (ev) => { ev.stopPropagation(); file([l]); });
      actions.push(fileBtn);
    }

    const versionMax = Number.isInteger(raw && raw.version_max) && raw.version_max > 1 ? raw.version_max : null;
    return buildDocumentCard({
      id: l.id,
      threadId: tid,
      title: l.titre,
      tooltip: fresh ? `${baseTip} — ${fresh}` : baseTip,
      onOpen: () => openDocumentsScreen(tid, l.cle),
      isNew: newItem,
      showDot: group === 'pour' || (group === 'epingle' && newItem),
      newAriaLabel: tp('docs.state_nouveau'),
      isSingleDoc,
      pinned: pinValue,
      filed: group === 'range',
      versionMax,
      round: docRound(raw),
      draft: isDraftDocument(raw),
      signLabel,
      signClass: signCls,
      extraBadges,
      excerpt: docExcerpt(raw),
      previewIds: docPreviewAttachmentIds(raw),
      metaParts,
      whatsNew: fresh,
      timestamp,
      progress: docProgress(raw),
      actions,
    });
  };
  const filterBar = h('div', { class: 'filters docs-pill-filters', role: 'group', 'aria-label': tp('dt.aria_filters') },
    DOC_FILTERS.map((f) => {
      const on = activeFilter === f.cle;
      return h('button', {
        class: `chip docs-pill-flt${on ? ' on' : ''}`,
        type: 'button',
        'aria-pressed': String(on),
        'data-doc-filter': f.cle,
        text: tp(f.key),
        onclick: () => {
          if (f.cle === 'files') { openDocumentsScreen(tid, 'files'); return; }
          mountDocsThread(on ? '' : f.cle, activeContentType);
        },
      });
    }));
  const ctBar = h('div', { class: 'filters docs-ct-group', role: 'group', 'aria-label': tp('docs.ct_aria') },
    CONTENT_TYPES.map((ct) => {
      const on = activeContentType === ct.cle;
      return h('button', {
        class: `chip docs-ct-btn${on ? ' on' : ''}`,
        type: 'button',
        'aria-pressed': String(on),
        'data-content-type': ct.cle,
        text: tp(ct.key),
        onclick: () => {
          if (ct.cle === 'files') { openDocumentsScreen(tid, 'files'); return; }
          mountDocsThread(activeFilter, ct.cle);
        },
      });
    }));
  const secBlock = (title, items, group) => {
    const filtered = (items || []).filter((l) => matchesFilter(l, activeFilter));
    return filtered.length
      ? h('section', { class: 'docs-thread-sec' },
        h('h2', { class: 'docs-thread-sec-t', text: `${title} (${filtered.length})` }),
        h('div', { class: 'docs-thread-list', role: 'list' }, filtered.map((l) => renderCard(l, group))))
      : null;
  };
  let contentNodes;
  if (activeFilter === 'agent_notes') {
    const notes = allDocs.filter((l) => matchesFilter(l, 'agent_notes'));
    contentNodes = [notes.length
      ? h('section', { class: 'docs-thread-sec' },
        h('h2', { class: 'docs-thread-sec-t', text: tp('de.sec_notes', { n: notes.length }) }),
        h('div', { class: 'docs-thread-list', role: 'list' }, notes.map((l) => renderCard(l, 'note'))))
      : h('div', { class: 'faint', text: tp('de.no_docs') })];
  } else if (activeFilter === 'drafts' || activeFilter === 'archived') {
    const matched = allDocs.filter((l) => matchesFilter(l, activeFilter));
    contentNodes = [matched.length
      ? h('section', { class: 'docs-thread-sec' },
        h('div', { class: 'docs-thread-list', role: 'list' }, matched.map((l) => renderCard(l, activeFilter))))
      : h('div', { class: 'faint', text: tp('de.no_docs') })];
  } else {
    const sections = [
      secBlock(tp('de.sec_pinned'), cl.epingles, 'epingle'),
      secBlock(tp('de.sec_pending'), cl.pourToi, 'pour'),
      secBlock(tp('de.sec_filed'), cl.ranges, 'range'),
    ].filter(Boolean);
    contentNodes = sections.length ? sections : [h('div', { class: 'faint', text: tp('de.no_docs') })];
  }
  clear(layer.corps).append(h('div', { class: 'fich-body' },
    h('div', { class: 'docs-thread-body' },
      h('div', { class: 'docs-thread-bars' }, filterBar, ctBar),
      !total ? h('div', { class: 'faint', text: tp('de.no_docs') }) : null,
      ...(total ? contentNodes : []))));
}

function unmount() {
  if (!layer) return;
  const c = layer;
  layer = null;
  promiseThread = null;
  if (c.minuteur) c.minuteur();
  if (c.travail) c.travail.demonter();
  divertAnswer(null);
  document.removeEventListener('keydown', keyStroke);
  c.racine.remove();
  const layout = $('#threads-layout');
  if (layout) layout.classList.remove('docs-open');
  const side = layout && $('.thread-side', layout);
  if (side) { side.inert = false; side.removeAttribute('aria-hidden'); }
  const main = $('#thread-main');
  if (main) { main.inert = false; main.removeAttribute('aria-hidden'); }
  // Focus returns to what had it (the card line, the system line); the element survived
  // under the layer.
  if (c.avant && c.avant.isConnected && !c.avant.inert && typeof c.avant.focus === 'function') {
    c.avant.focus({ preventScroll: true });
  }
}

// -- Escape: the breadcrumb arrow, on the keyboard
// --------------------------------------------

function keyStroke(ev) {
  if (!layer || ev.defaultPrevented) return; // the viewer has already taken the key
  if (document.documentElement.classList.contains('video-open')) return;
  if (layer.travail && layer.travail.touche(ev)) return; // the block screen decides
  if (ev.key !== 'Escape') return;
  const input = ev.target && ev.target.closest && ev.target.closest('input, textarea, select');
  if (input && layer.racine.contains(input)) return; // Escape in an input leaves it
  ev.preventDefault();
  navigate(threadPath(layer.tid));
}

// -- a Markdown document: reading, remarks on the right
// --------------------------------------

async function mountMarkdown(id) {
  const { tid } = layer;
  layer.titreDoc.textContent = tp('de.doc_n', { id });
  let d;
  try {
    d = await api('GET', `/api/v3/threads/${tid}/documents/${id}`);
  } catch (e) {
    if (layer && layer.tid === tid && layer.ref === `d${id}`) {
      clear(layer.corps).appendChild(h('div', { class: 'doc-reading-empty' }, errorBox(e)));
    }
    return;
  }
  if (!layer || layer.tid !== tid || layer.ref !== `d${id}`) return; // navigated away in the meantime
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
    if (!layer || layer.tid !== tid || layer.ref !== `d${id}`) return;
    clear(actionError);
    clear(layer.fin);
    clear(layer.outils);
    layer.titreDoc.textContent = doc.title;
    layer.fin.appendChild(h('span', { class: 'doc-sign lire', text: tp('msg.to_read') }));
    // No more "Delete": the document is archived (⋯, "J'ai fini"); "Effacer
    // définitivement…", for a secret, is at the bottom of ⋯.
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
    readThread(tid).then((t) => {
      if (!layer || layer.tid !== tid || layer.ref !== `d${id}` || !t) return;
      const tb = threadBannerState(t);
      clear(threadBannerHost);
      if (tb) {
        const reopenBtn = tb.canReopen
          ? h('button', { class: 'btn small primary trv-reopen-btn', type: 'button', text: tb.reopenLabel })
          : null;
        if (reopenBtn) {
          reopenBtn.addEventListener('click', async () => {
            reopenBtn.disabled = true;
            clear(actionError);
            try {
              const updated = await api('POST', threadReopenPath(tid), { reason: tp('te.reopen_from_doc_reason') });
              const nextThread = updated && updated.id ? updated : { ...t, state: 'open' };
              promiseThread = Promise.resolve(nextThread);
              if (layer && layer.tid === tid) layer.fil = nextThread;
              paint(doc);
            } catch (e) {
              reopenBtn.disabled = false;
              actionError.appendChild(errorBox(e));
            }
          });
        }
        threadBannerHost.appendChild(h('div', { class: `doc-archive doc-thread-ro doc-thread-${tb.state}`, role: 'status' },
          h('span', { text: tb.text }),
          reopenBtn ? h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }) : null,
          reopenBtn));
      }
      const archivable = !doc.archived_at && t.state === 'open';
      const human = threadHuman(t);
      if (archivable) {
        const ep = !!doc.pinned_at;
        const bPin = h('button', { class: `trv-pin-b${ep ? ' on' : ''}`, type: 'button',
          'aria-pressed': String(ep),
          title: ep
            ? tp('de.pin_on_tip')
            : tp('de.pin_off_tip'),
          onclick: () => pinAction(doc, ep ? 'unpin' : 'pin') },
        pinIcon(ep, 13),
        h('span', { text: tp(ep ? 'rx.e_pin' : 'sec.mark_pin') }));
        layer.outils.append(bPin);
        layer.outils.append(h('button', { class: 'btn small doc-finished', type: 'button', text: finishedLabel(), title: doneHelp(),
          onclick: () => archiveAction(doc, 'archive') }));
      }
      if (archivable || human) layer.outils.append(menuArchiver(doc, archivable, human));
      // The remark field follows the thread composer; an archived document no longer
      // receives writes.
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
  layer.minuteur = registerPoll('doc-remarks', () => {
    if (layer && !activeInput()) {
      const card = $('.layer-doc .doc-remarks');
      if (card) loadRemarks(card, { delaiMs: POLL_DELAY_MS });
    }
  }, {
    intervalMs: 20000,
    sse: 'slow',
    respectHidden: true,
  });
}

/** The banner "Archivé par X, le … — Restaurer". */
function archiveBanner(d, restore) {
  if (!d || !d.archived_at) return null;
  const b = h('button', { class: 'btn small', type: 'button', text: tp('de.restore') });
  b.addEventListener('click', restore);
  return h('div', { class: 'doc-archive', role: 'status' },
    h('span', { text: archiveBannerLabel(d.archived_by, when(d.archived_at)) }),
    h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }),
    b);
}

// -- the files exchanged in the thread: a plain grid
// ------------------------------------------

/**
 * The grid also reads archived attachments (`?archives=true`), hidden by default behind
 * "Archivées · N".
 * `retour`: { texte, annuler }, the line that follows an action.
 */
async function mountFiles(back) {
  const { tid } = layer;
  if (!back) clear(layer.corps).appendChild(h('div', { class: 'doc-reading-empty faint', text: tp('common.loading') }));
  let attachments;
  let thread;
  try {
    [attachments, thread] = await Promise.all([api('GET', `/api/v3/threads/${tid}/attachments?limit=200&order=recent&archived=true`), readThread(tid)]);
  } catch (e) {
    if (layer && layer.tid === tid && layer.ref === 'files') {
      clear(layer.corps).appendChild(h('div', { class: 'doc-reading-empty' }, errorBox(e)));
    }
    return;
  }
  if (!layer || layer.tid !== tid || layer.ref !== 'files') return; // navigated away in the meantime
  const all = (attachments && attachments.items) || [];
  // A server older than this feature ignores `archives`: everything is alive.
  // Archive, restore, erase: the human taking part in the thread.
  const batch = all.some(carriesAttachmentArchive) ? { humain: threadHuman(thread) } : null;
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
    onclick: () => { layer.archivees = !layer.archivees; mountFiles({}); } }) : null;
  const backLine = back && back.texte ? h('div', { class: 'fich-back', role: 'status' },
    h('span', { text: back.texte }),
    back.annuler ? h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: back.annuler }) : null) : null;
  const empty = layer.archivees ? tp('de.no_archived_files') : tp('de.no_files_yet');
  clear(layer.corps).append(h('div', { class: 'fich-body' },
    h('div', { class: 'fich-head' }, account, filter), backLine,
    shown.length ? h('div', { class: 'fich-grid' }, shown.map((p) => fileCard(tid, p, batch)))
      : h('div', { class: 'faint', text: empty })));
  // "Répondre sur cette image" (viewer): the remark on a file remains the reply to its
  // carrier message. We go back to the thread, whose composer prepares the reply (thread.js,
  // event "agora:reponse-image").
  divertAnswer((t, attachment) => {
    if (!layer || layer.tid !== t) return;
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
 * The card of a file: a thumbnail for an image (a click opens it in the viewer, which
 * browses the images of this thread), video plays in place (thumbnail with a play button,
 * then the player), audio puts its bar there and text is read escaped, an icon otherwise;
 * name, size, author, time, "Télécharger". With `batch`, the ⋯ menu archives or restores, and
 * at the bottom "Effacer définitivement…"; an archived one says by whom and when, and can be
 * restored. An older server: deletion of the deposit.
 */
function fileCard(tid, p, batch) {
  const kind = attachmentKind(p.type);
  const attachment = { id: p.id, name: p.name, type: p.type, size: p.size,
    message_id: p.message_id, auteur: p.author, created_at: p.created_at };
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const archivee = !!p.archived_at;
  const card = h('div', { class: `fich-card${archivee ? ' archived' : ''}` });
  const upper = batch ? null : suppression(tid, { genre: kind || 'fichier', id: p.id, titre: p.name, message_id: p.message_id },
    () => card.remove());
  const restore = archivee && batch.humain ? h('button', { class: 'btn small', type: 'button', text: tp('de.restore'),
    title: tp('de.restore_file_tip'), onclick: () => attachmentAction(tid, p, 'restore', status) }) : null;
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
    !batch ? upper.bouton : batch.humain ? fileMenu(tid, p, archivee, status) : null,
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
      onclick: () => openDocumentsScreen(tid, parentDocRef),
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
 * block), then "Effacer définitivement…".
 */
function fileMenu(tid, p, archivee, status) {
  const items = [];
  const archivable = !archivee && p.message_id !== null && p.message_id !== undefined;
  if (archivable) {
    items.push({ libelle: tp('de.archive'), titre: tp('de.archive_file_tip'),
      agir: () => attachmentAction(tid, p, 'archive', status) });
  }
  items.push({ libelle: tp('de.erase_perm_dots'), danger: true, titre: tp('de.erase_secret_tip'),
    agir: () => eraseWindow({ genre: 'piece', nom: p.name, chemin: erasePath(tid, 'piece', p.id), rangeable: archivable,
      apres: () => mountFiles({ texte: tp('de.erased_ret', { nom: p.name }) }) }) });
  return menuPoints(items, tp('de.actions_on', { nom: p.name }));
}

/**
 * Archive or restore an attachment, then reread the grid; archiving leaves its return line
 * with "Annuler".
 */
async function attachmentAction(tid, p, action, status) {
  try {
    await api('POST', attachmentArchivePath(tid, p.id, action));
  } catch (e) {
    const light = deletionRefusal(e);
    clear(status).appendChild(light ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
    return;
  }
  if (!layer || layer.tid !== tid || layer.ref !== 'files') return;
  mountFiles(action === 'archive'
    ? { texte: archiveReturn(p.name), annuler: () => attachmentAction(tid, p, 'restore', status) }
    : { texte: tp('de.restored_ret', { nom: p.name }) });
}

// -- a review deck: the block screen, without its header
// --------------------------------------

function mountWorkLayer(docId) {
  const { tid } = layer;
  const hostName = h('div', { class: 'layer-work' });
  clear(layer.corps).append(hostName);
  // The block screen (decks-screen.js): no second title. "Afficher", the filters and the
  // "…" menu go into the breadcrumb. Its "back" leads to the thread; the question of unkept
  // drafts remains its own. The sign follows `nature` (no status for a deck to read, to
  // decide otherwise), as well as what remains to see, updated by the screen after each
  // decision, or "lu" once the visit is recorded.
  readThread(tid).then((thread) => {
    if (!layer || layer.ref !== `t${docId}`) return;
    layer.travail = mountWork(hostName, { tid, docId, fil: thread,
      sansRetour: true, barre: layer.outils, retour: () => (history.length > 1 ? history.back() : navigate(threadPath(tid))),
      surFil: (nextThread) => {
        if (!layer || layer.tid !== tid || !nextThread) return;
        layer.fil = nextThread;
        promiseThread = Promise.resolve(nextThread);
      },
      surDocument: (d) => {
        if (!layer || layer.ref !== `t${docId}` || !d) return;
        const m = wordsOf(d);
        if (d.title) layer.titreDoc.textContent = d.title;
        layer.racine.setAttribute('aria-label', tp('de.kind_of_thread', { nom: m.Nom }));
        // Single progress counter lives in the bottom review bar; keep header minimal.
        const np = documentProposals(d);
        clear(layer.fin).append(...[
          np ? h('span', { class: 'doc-sign prop', text: proposalsLabel(np), title: tp('de.props_tip') }) : null]
          .filter(Boolean));
      } });
  });
}

// Resizing changes the width of the wide blocks of the reading: a single listener, set once,
// replayed on the open layer.
addEventListener('resize', () => {
  if (!layer) return;
  const zone = $('.doc-reading-g', layer.racine);
  if (zone) setAffordanceScroll(zone);
}, { passive: true });
