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
 * The server serves the page for any screen path: direct reload works, with no route to add.
 * `openDocumentsScreen` keeps its name: IT is what navigates, all opening paths go through
 * it (rail card, system lines of the thread, pill of a message).
 *
 * Markdown reading and the exchanged files grid live in documents-screen-views.js; review
 * decks mount decks-screen.js directly in this layer.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { $, api, clear, errorBox, h, HUMAN_TYPE, navigate, when, timeDateWhen } from './core.js';
import { layerPath, threadPath, validRef } from './documents-screen-pure.js';
import {
  detachPath, isAttachedDocument, attachedThreadsBadge, originThreadInfo, lineState,
  wordsOf, lineNature, isNew, isNote, whatsNewLabel, dateRange as filedDate, filedWord,
  stateWord, lineAccount, lineHelp as docLineHelp, fileAwayHelp, sign, signClass,
} from './documents-pure.js';
import { loadViewDocsThread, setAffordanceScroll } from './documents.js';
import { pinIcon } from './attachments.js';
import { divertAnswer } from './viewer.js';
import { authorName } from './messages.js';
import { proposalsLabel, documentProposals, threadBannerState, threadReopenPath } from './decks-pure.js';
import {
  DOC_FILTERS, CONTENT_TYPES, docProgress, docRound, docPreviewAttachmentIds, docExcerpt,
  matchesContentType, isDraftDocument, isAgentNote, isReading,
} from './all-documents-pure.js';
import { buildDocumentCard, cardIcon } from './document-card.js';
import { mountWork } from './decks-screen.js';
import { mountMarkdown, mountFiles } from './documents-screen-views.js';

let layer = null;        // { tid, ref, racine, corps, titreDoc, fin, outils, travail, minuteur, avant }
let promiseThread = null; // the read of the thread of the open layer (title, state, participants)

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

/** Closed/archived read-only banner with optional one-click reopen for Markdown documents. */
function renderReopenBanner(t, tid, actionError, onReopened) {
  const tb = threadBannerState(t);
  if (!tb) return null;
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
        onReopened(nextThread);
      } catch (e) {
        reopenBtn.disabled = false;
        actionError.appendChild(errorBox(e));
      }
    });
  }
  return h('div', { class: `doc-archive doc-thread-ro doc-thread-${tb.state}`, role: 'status' },
    h('span', { text: tb.text }),
    reopenBtn ? h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }) : null,
    reopenBtn);
}

const viewsCtx = {
  getLayer: () => layer,
  readThread,
  threadHuman,
  activeInput,
  renderReopenBanner,
  openDocumentsScreen,
};

// -- the entry point -------------------------------------------------------------------------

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
 * What the address asks for: `request` { tid, ref } mounts the layer (or changes it), null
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

// -- mounting --------------------------------------------------------------------------------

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
  // "Show", the filters and the "…" menu of a review deck are placed here, at the right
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
  if (ref === 'files') mountFiles(viewsCtx);
  else if (ref === 'docs') mountDocsThread();
  else if (ref[0] === 't') mountWorkLayer(Number(ref.slice(1)));
  else mountMarkdown(viewsCtx, Number(ref.slice(1)));
}

async function mountDocsThread(activeFilter = '', activeContentType = '') {
  const { tid } = layer;
  clear(layer.corps).append(h('div', { class: 'fich-body' },
    h('div', { class: 'faint', text: tp('de.loading_docs') })));
  let view;
  try {
    view = await loadViewDocsThread(tid, () => {
      if (layer && layer.tid === tid && layer.ref === 'docs') mountDocsThread(activeFilter, activeContentType);
    });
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

// -- Escape: the breadcrumb arrow, on the keyboard --------------------------------------------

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

// -- a review deck: the block screen, without its header --------------------------------------

function mountWorkLayer(docId) {
  const { tid } = layer;
  const hostName = h('div', { class: 'layer-work' });
  clear(layer.corps).append(hostName);
  // The block screen (decks-screen.js): no second title. "Show", the filters and the
  // "…" menu go into the breadcrumb. Its "back" leads to the thread; the question of unkept
  // drafts remains its own. The sign follows `nature`, as well as what remains to see,
  // updated by the screen after each decision, or "read" once the visit is recorded.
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
