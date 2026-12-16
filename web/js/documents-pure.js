// @ts-check
/*
 * Odea v2 — documents-pure.js: the documents of a thread, pure rules side. Markdown
 * documents and review decks are mixed in a single list, most recent first; exchanged files
 * are no longer card lines but the bottom line ("N files exchanged in the thread"), which
 * opens the grid of the layer. Neither DOM nor network: testable by node alone
 * (tests/front/documents.test.mjs, tests/front/docs-fil-598.test.mjs).
 * The rail has only ONE "Documents" card: all the documents of the thread (to decide or to
 * read), the 5 most recent and "+ N others" unfolding the list in the card; no more Images
 * or Other files cards, no more full-screen view with filters: everything opens in the
 * thread layer (documents-screen.js), a single layer.
 * The label of news since the last visit (`ajoutes`, `modifies`, `remarques`, `reponses`). A
 * single function, shared by the document screen, the thread card and "For You".
 */

// -- the names: document and review deck -------------------------------------
//
// The user's definitions: a document is a single file (a deposited Markdown, an image, a
// PDF…); a review deck is made of blocks, to read or to decide. Code and API keep `travail`:
// only the words read follow.

/**
 * `assemblage` or `document`: to decide, or more than one block, it is a deck; a Markdown,
 * or a `lire` of at most one block (a deposit), a document. `x`: a card line, an item of the
 * Documents view (without a block count: its nature alone) or a document of the API.
 */
export function readKind(x) {
  if (!x || x.genre === 'texte') return 'document';
  if (x.nature === 'decide' || (x.genre === 'travail' && x.nature !== 'read')) return 'assemblage';
  const n = Number.isInteger(x.block_count) ? x.block_count : Number.isInteger(x.blocks) ? x.blocks : 0;
  return n > 1 ? 'assemblage' : 'document';
}

/**
 * The two names and their articles; both masculine in French, so agreements ("archivé",
 * "tranché", "lu") do not change.
 */
import { tn, tp } from './i18n-pure.js';

export const WORDS = {
  document: {
    get nom() { return tp('docs.kind_document'); }, get Nom() { return tp('docs.w_doc_Nom'); },
    get le() { return tp('docs.w_doc_le'); }, get Le() { return tp('docs.w_doc_Le'); },
    get ce() { return tp('docs.w_doc_ce'); }, get Ce() { return tp('docs.w_doc_Ce'); },
    get du() { return tp('docs.w_doc_du'); }, get au() { return tp('docs.w_doc_au'); },
    get un() { return tp('docs.w_doc_un'); },
  },
  assemblage: {
    get nom() { return tp('docs.kind_assemblage'); }, get Nom() { return tp('docs.w_deck_Nom'); },
    get le() { return tp('docs.w_deck_le'); }, get Le() { return tp('docs.w_deck_Le'); },
    get ce() { return tp('docs.w_deck_ce'); }, get Ce() { return tp('docs.w_deck_Ce'); },
    get du() { return tp('docs.w_deck_du'); }, get au() { return tp('docs.w_deck_au'); },
    get un() { return tp('docs.w_deck_un'); },
  },
};

/** The words of `x` (see `readKind`). */
export function wordsOf(x) { return WORDS[readKind(x)]; }

/**
 * 'image', 'pdf', 'zip', 'video', 'audio' or 'texte', 'fichier' (generic) from the type of
 * an attachment; null if unknown.
 */
export function attachmentKind(type) {
  if (type === 'application/pdf') return 'pdf';
  if (type === 'application/zip') return 'zip';
  if (type === 'application/octet-stream') return 'fichier';
  // Video, played in the thread.
  if (type === 'video/mp4' || type === 'video/webm') return 'video';
  // Audio and text, likewise.
  if (/^audio\/(mpeg|wav|mp4|ogg|flac)$/.test(type || '')) return 'audio';
  if (type === 'text/plain') return 'texte';
  return /^image\/(png|jpeg|gif|webp)$/.test(type || '') ? 'image' : null;
}

/**
 * The server has already merged the documents when at least one deck carries `nature`
 * (`read` or `decide`). While the field is absent, the double list (Markdown + decks)
 * stays.
 */
export function listFromDeck(decks) {
  return (decks || []).some((d) => d && (d.nature === 'read' || d.nature === 'decide'));
}

/**
 * `read` or `decide`. `nature` wins; without it, a deck is to decide and everything else
 * (a Markdown) is to read.
 */
export function lineNature(line) {
  if (line && (line.nature === 'read' || line.nature === 'decide')) return line.nature;
  return line && line.genre === 'travail' ? 'decide' : 'read';
}

/**
 * The sign of a document says what remains: to decide, "to decide · N" if N blocks remain to
 * see (`to_review`), "decided" at 0, "to decide" without the count (older server); to read,
 * "read" once opened with nothing new since (`seen` carries `seen_at` and `news` of GET
 * /api/v3/ui/documents), "to read" otherwise. `aide` ends the line tooltip. The thread card,
 * the Documents view and the document screen all go through here. `genre` names what is read
 * in the tooltip; failing that, "to decide" is a deck.
 */
export function documentSign(natureKind, toReview, seen, kind) {
  const name = (kind && WORDS[kind]) ? kind : natureKind === 'decide' ? 'assemblage' : 'document';
  const said = tp(`docs.kind_${name}`);
  if (natureKind !== 'decide') {
    // Opening no longer files; "read" once the human has filed it (`state` of GET
    // /api/v3/ui/documents, `human_state` of a read document). An older server, without a
    // state: the visit, as before.
    const state = seen && (seen.state || (seen.human_state && seen.human_state.state));
    const seenAndFiled = state ? state === 'filed' : !!(seen && seen.seen_at);
    if (seenAndFiled && !whatsNewLabel(seen.news)) {
      return { libelle: tp('docs.sign_lu'), classe: 'lu', aide: tp('docs.sign_lu_tip', { nom: said }) };
    }
    return { libelle: tp('docs.sign_lire'), classe: 'lire', aide: tp('docs.sign_lire_tip', { nom: said }) };
  }
  if (!Number.isInteger(toReview) || toReview < 0) {
    return { libelle: tp('docs.sign_trancher'), classe: 'trancher', aide: tp('docs.sign_trancher_tip', { nom: said }) };
  }
  if (!toReview) return { libelle: tp('docs.sign_tranche'), classe: 'tranche', aide: tp('docs.sign_tranche_tip', { nom: said }) };
  return { libelle: tp('docs.sign_n', { n: toReview }), classe: 'trancher',
    aide: tn('docs.sign_n_tip', toReview, { nom: said }) };
}

// A deck without any live block is not "decided": it is waiting for its blocks.
function lineSignOf(line) {
  const empty = line && line.genre === 'travail' && line.blocks === 0;
  return documentSign(lineNature(line), empty ? undefined : line && line.to_review, line, readKind(line));
}

/** The action that files a finished document into the archived ones. */
export const DONE_LABEL = 'J’ai fini';
export const HELP_DONE = 'Le ranger dans les archivés : il ne s’affiche plus dans le fil';
export function finishedLabel() { return tp('docs.done_btn'); }
export function doneHelp() { return tp('docs.done_tip'); }

/** The label of the sign of a card line. */
export function sign(line) { return lineSignOf(line).libelle; }

/** The tooltip of a line: "title — decided document, nothing left to see". */
export function lineHelp(line) { return `${line.titre} — ${lineSignOf(line).aide}`; }

/**
 * What changed since the visit. Zeros are omitted, plurals are right, the order is fixed.
 * Empty string if nothing, or if `n` is missing: the "modified" sign is this non-empty
 * string.
 */
const WHATS_NEW = [
  ['added', 'docs.new_added'],
  ['modified', 'docs.new_edited'],
  ['remarks', 'docs.remarks'],
  ['replies', 'docs.new_replies'],
];
export function whatsNewLabel(n) {
  if (!n) return '';
  const shares = [];
  for (const [key, k] of WHATS_NEW) {
    const v = Math.trunc(Number(n[key]));
    if (!v || v < 0) continue;
    shares.push(tn(k, v));
  }
  return shares.join(', ');
}

/** The badge class: `trancher`, `tranche` or `lire`. */
export function signClass(line) { return lineSignOf(line).classe; }

/**
 * A document that is read, without status buttons or counters. An API document without
 * `nature` (older server) is not a reading: the `genre` field only exists on a card line.
 */
export function isReading(x) {
  if (!x) return false;
  if (x.nature === 'read') return true;
  if (x.nature === 'decide') return false;
  return x.genre === 'texte';
}

/**
 * Where an old number opens. `deck_id` (GET documents/{d}, or the response of a deposit)
 * leads to the block screen; without it, Markdown reading.
 */
export function openingRef(documentId, deckId) {
  const t = Number(deckId);
  if (Number.isInteger(t) && t > 0) return `t${t}`;
  const d = Number(documentId);
  if (Number.isInteger(d) && d > 0) return `d${d}`;
  return null;
}

/**
 * The sign of a system line that opens a document. `nature` wins; a deck or added files are
 * to decide; a Markdown deposit is to read.
 */
export function threadLineSign(m) {
  const d = m && m.event_data;
  if (d && (d.nature === 'lire' || d.nature === 'read')) return tp('msg.to_read');
  if (d && (d.nature === 'trancher' || d.nature === 'decide' || d.travail || d.fichiers)) return tp('msg.to_decide');
  return tp('msg.to_read');
}

/**
 * Links a `read` deck to the old number (`documents[].deck_id`), so that `regarde_doc`
 * remarks still count on its line.
 */
export function linkOldOnes(lines, documents) {
  const par = new Map();
  for (const d of documents || []) {
    const t = Number(d && d.deck_id);
    if (Number.isInteger(t) && t > 0) par.set(t, d.id);
  }
  if (!par.size) return lines || [];
  return (lines || []).map((l) => (
    l && l.genre === 'travail' && par.has(l.id) ? { ...l, regard: par.get(l.id) } : l));
}

/**
 * The single list of the thread's documents: Markdown and review decks (dated by their last
 * modification), most recent first. At equal date, the greater id; at equal id, the document
 * before the deck. Attachments no longer go in (they have their own line at the bottom of
 * the card); `pieces` is still accepted and ignored, until all former callers have moved
 * over.
 */
export function merge(documents, attachments, decks) {
  const lines = [];
  // Once `nature` is there, GET …/travail is the only list. Before the deployment, Markdown
  // and decks stay side by side.
  if (!listFromDeck(decks)) {
    for (const d of documents || []) {
      const line = { genre: 'texte', cle: `d${d.id}`, id: d.id, titre: d.title,
        auteur: d.author, created_at: d.created_at,
        archived_at: d.archived_at || null, archived_by: d.archived_by || null,
        pinned_at: d.pinned_at || null, pinned_by: d.pinned_by || null };
      // The remark count comes from the server.
      if (Number.isInteger(d.remarks)) line.remarks = d.remarks;
      if (Number.isInteger(d.version) && d.version > 1) line.version_max = d.version;
      if (Array.isArray(d.preview_attachment_ids)) line.preview_attachment_ids = d.preview_attachment_ids;
      if (typeof d.excerpt === 'string' && d.excerpt) line.excerpt = d.excerpt;
      if (typeof d.has_images === 'boolean') line.has_images = d.has_images;
      if (typeof d.has_text === 'boolean') line.has_text = d.has_text;
      if (typeof d.has_files === 'boolean') line.has_files = d.has_files;
      lines.push(line);
    }
  }
  for (const d of decks || []) {
    const line = { genre: 'travail', cle: `t${d.id}`, id: d.id, titre: d.title,
      auteur: d.owner, created_at: d.modified_at || d.created_at, blocks: d.block_count || 0,
      archived_at: d.archived_at || null, archived_by: d.archived_by || null,
      pinned_at: d.pinned_at || null, pinned_by: d.pinned_by || null };
    if (d.nature === 'read' || d.nature === 'decide') line.nature = d.nature;
    if (Number.isInteger(d.to_review)) line.to_review = d.to_review;
    if (Number.isInteger(d.version_max) && d.version_max > 1) line.version_max = d.version_max;
    // For whom, and where the thread's human stands.
    if (d.audience) line.audience = d.audience;
    if (d.human_state) line.human_state = d.human_state;
    // The remark count comes from the server.
    if (Number.isInteger(d.remarks)) line.remarks = d.remarks;
    if (Array.isArray(d.preview_attachment_ids)) line.preview_attachment_ids = d.preview_attachment_ids;
    if (typeof d.excerpt === 'string' && d.excerpt) line.excerpt = d.excerpt;
    if (typeof d.has_images === 'boolean') line.has_images = d.has_images;
    if (typeof d.has_text === 'boolean') line.has_text = d.has_text;
    if (typeof d.has_files === 'boolean') line.has_files = d.has_files;
    if (d.state) line.deck_state = d.state;
    if (Number.isInteger(d.round)) line.round = d.round;
    lines.push(line);
  }
  const t = (l) => Date.parse(l.created_at) || 0;
  const docFirst = (l) => (l.genre === 'texte' ? 0 : 1);
  return lines.sort((a, b) => (t(b) - t(a)) || (b.id - a.id) || docFirst(a) - docFirst(b));
}

/**
 * The remark summary of each line, by key: the count is carried by the line (`remarks`,
 * computed in SQL by the server: the rule `bilanRemarques` applied when rereading the
 * thread). Absent (older server): 0.
 */
export function remarkSummaries(lines) {
  return new Map((lines || []).map((l) => [l.cle,
    { total: Number.isInteger(l.remarks) ? l.remarks : 0 }]));
}

// -- the "Documents" card of the rail -----------------------------------------

/**
 * The Documents card of the rail: the documents of the thread (already sorted by
 * `fusionner`), its `recents` most recent shown and how many remain hidden behind "+ N
 * others". `total` (the whole count returned by the API) wins over the list length when the
 * source is truncated (more than 200 documents: the displayed count is then a minimum,
 * `tronque` says so).
 */
export function documentsCard(lines, { recents: recentOnes = 5, total = null } = {}) {
  const l = lines || [];
  const account = total != null ? total : l.length;
  return {
    compte: account,
    montrees: l.slice(0, recentOnes),
    autres: Math.max(0, Math.min(account, l.length) - recentOnes),
    tronque: total != null && total > l.length,
  };
}

/** The button that unfolds the rest of the card: "+ N others". */
export function othersLabel(n) { return tn('docs.more_n', n); }

/**
 * The banner of an archived document: "Archived by X, on …". `quand` is already the readable
 * time (when); "Restore" is the button beside it.
 */
export function archiveBannerLabel(par, whenAt) {
  return tp('docs.archived_by_on', { par: par || tp('docs.someone'), quand: whenAt || '—' });
}

/**
 * The news counters of a thread and the visit date of each document (`vu_le`, hence "read"):
 * all documents of the thread, `thread_id`, at most 200 per page. `after` is the cursor of
 * the next page; absent on the first.
 */
export function countersPath(tid, after) {
  // `view=all`, filed ones included (without a view, they are omitted).
  const q = new URLSearchParams({ limit: '200', thread_id: String(tid), view: 'all' });
  if (after) q.set('after', after);
  return `/api/v3/ui/documents?${q}`;
}

/**
 * The interface route that archives or restores a whole document, without a body. `genre`:
 * 'texte' (Markdown) or 'travail'. `action`: archive | restore.
 */
export function archivePath(tid, kind, id, action) {
  const seg = kind === 'travail' ? 'decks' : 'documents';
  return `/api/v3/ui/threads/${tid}/${seg}/${id}/${action}`;
}

/**
 * The interface route that pins or unpins a document or deck of the thread (`geste`:
 * pin | unpin).
 */
export function pinPath(tid, kind, id, action) {
  const seg = kind === 'travail' ? 'decks' : 'documents';
  return `/api/v3/ui/threads/${tid}/${seg}/${id}/${action}`;
}

/**
 * The interface route that detaches a document from a thread (either detaching the current
 * thread itself with an empty body, or revoking another thread via `{ target_thread_id }`).
 */
export function detachPath(tid, id) {
  return `/api/v3/ui/threads/${tid}/decks/${id}/detach`;
}

/**
 * True when `doc` is viewed from an attached thread rather than its origin thread.
 */
export function isAttachedDocument(doc) {
  return !!(doc && doc.is_origin === false && Number(doc.origin_thread_id) > 0);
}

/**
 * True when `doc` is effectively read-only in its current thread (explicit `--readonly`
 * attachment or origin thread with an active external guest gateway).
 */
export function isEffectiveReadOnly(doc) {
  if (!doc || !isAttachedDocument(doc)) return false;
  return doc.effective_access_mode === 'read'
    || doc.access_mode === 'read'
    || doc.origin_has_active_gateway === true;
}

/**
 * Normalized list of non-origin threads where `doc` is attached.
 */
export function attachedThreadsList(doc) {
  if (!doc || !Array.isArray(doc.attached_threads)) return [];
  return doc.attached_threads.filter((l) => l && !l.is_origin && Number(l.thread_id) > 0);
}

/**
 * Number of non-origin threads attached to `doc` (prefers explicit `attached_count`).
 */
export function attachedThreadsCount(doc) {
  if (!doc) return 0;
  const n = Number(doc.attached_count);
  if (Number.isInteger(n) && n > 0) return n;
  return attachedThreadsList(doc).length;
}

/**
 * Compact `+N threads` badge descriptor for multi-thread documents, or null when a document
 * belongs to a single thread.
 */
export function attachedThreadsBadge(doc) {
  const count = attachedThreadsCount(doc);
  if (!(count > 0)) return null;
  const list = attachedThreadsList(doc);
  const summary = list.map((l) => {
    const subj = l.thread_subject ? ` ${String(l.thread_subject).trim()}` : '';
    const ro = l.access_mode === 'read' ? ` (${tp('docs.attached_readonly')})` : '';
    return `#${l.thread_id}${subj}${ro}`;
  }).join(', ');
  const label = tn('docs.attached_threads_n', count);
  return {
    label,
    cls: 'shared',
    title: summary ? `${tp('docs.shared_in_label')} ${summary}` : label,
  };
}

/**
 * Origin thread metadata for an attached document (`{ id, subject, href, label, readonly }`),
 * or null when viewed from its origin thread.
 */
export function originThreadInfo(doc) {
  if (!isAttachedDocument(doc)) return null;
  const id = Number(doc.origin_thread_id);
  const subject = typeof doc.origin_thread_subject === 'string' ? doc.origin_thread_subject.trim() : '';
  return {
    id,
    subject,
    href: `/threads/${id}`,
    label: subject ? tp('docs.origin_thread_named', { id, subject }) : tp('docs.origin_thread_short', { id }),
    shortLabel: tp('docs.origin_thread_short', { id }),
    readonly: isEffectiveReadOnly(doc),
  };
}

/**
 * The 409 `document_archived` said plainly; null for another refusal. `m`: the words of what
 * is written (`wordsOf`).
 */
export function archivedDocumentMessage(e, m = WORDS.document) {
  if (!e || e.status !== 409 || !e.body || e.body.error !== 'document_archived') return null;
  return tp('docs.is_archived_restore', { ce: m.Ce });
}

/** The bottom line of the card: the files exchanged in the thread. */
export function filesLabel(n) {
  return tn('docs.files_shared', n);
}

/**
 * The phone jump to the card, next to "Participants": "Documents · N" when N await the
 * human, "Documents" alone otherwise, or "Files (N)" in a thread without a document; null if
 * the thread has neither document nor file (no card).
 */
export function jumpLabel(documents, files, pendingWait = 0) {
  if (documents) return pendingWait ? tp('docs.jump_docs_n', { n: pendingWait }) : tp('docs.title');
  if (files) return tp('docs.jump_files_n', { n: files });
  return null;
}

/**
 * The count line of a document: "5 blocks · 2 remarks" for a deck, "2 remarks" for a
 * Markdown (a Markdown has no blocks; the mockup counts them the day the model carries
 * them).
 */
export function lineAccount(line, remarks) {
  const r = tn('docs.remarks', remarks);
  // A document to read has no blocks to decide: the count says the remarks.
  if (lineNature(line) !== 'decide') return r;
  const b = line.blocks || 0;
  return `${tn('docs.blocks', b)} · ${r}`;
}

// -- delete a deposit ----------------------------------------------------

const NAMES = { texte: 'docs.w_doc_le', image: 'docs.w_img_le', pdf: 'docs.w_file_le', zip: 'docs.w_file_le' };
const CE = { texte: 'docs.w_doc_ce', image: 'docs.w_img_ce', pdf: 'docs.w_file_ce', zip: 'docs.w_file_ce' };

/**
 * The interface route that deletes the deposit of a line (the participating human, any
 * deposit of the thread).
 */
export function deletionPath(tid, kind, id) {
  return kind === 'texte' ? `/api/v3/ui/threads/${tid}/documents/${id}` : `/api/v3/ui/threads/${tid}/attachments/${id}`;
}

/**
 * A file deposited in a deck has no carrier message and cannot be deleted (its block is
 * archived); a document or an attachment of the thread can.
 */
export function deletable(line) {
  return !!line && (line.genre === 'texte' || line.message_id !== null && line.message_id !== undefined);
}

/**
 * The refusal of a deletion said plainly: the 409 `document_attachment` refers to the document
 * (`title`, when known); null for another refusal (the ordinary error box).
 */
export function deletionRefusal(e, title) {
  if (!e || e.status !== 409 || !e.body || e.body.error !== 'document_attachment') return null;
  return title
    ? tp('docs.del_belongs_deck_named', { titre: title })
    : tp('docs.del_belongs_deck');
}

/**
 * The button text: "Delete the document" / "Delete the image" / "Delete the file".
 */
export function deleteLabel(line) { return tp('docs.delete_thing', { quoi: tp(NAMES[line.genre] || 'docs.w_file_le') }); }

/**
 * The confirmation question: the action is irreversible (content and file erased).
 */
export function deletionQuestion(line) {
  const name = tp(CE[line.genre] || 'docs.w_file_ce');
  return tp('docs.delete_confirm', { nom: name, titre: line.titre });
}

// -- nothing is deleted any more (server v65) ----------------------------
//
// A message is hidden, an attachment or document is archived: everything can be found again.
// Only the human really erases, for a secret, with a mandatory reason. An older server
// carries neither `hidden` nor `archived_at` on an attachment: the former display stays (the
// former "delete" too).

/** Does the server carry hiding on this message? */
export function carriesHide(m) { return !!m && typeof m === 'object' && 'hidden' in m; }

/** Does the server carry archiving on this attachment of the list? */
export function carriesAttachmentArchive(p) { return !!p && typeof p === 'object' && 'archived_at' in p; }

/** Hide or put back a message (`hide` true: hide). */
export function hidePath(tid, mid, hide) {
  return `/api/v3/threads/${tid}/messages/${mid}/${hide ? 'hide' : 'unhide'}`;
}

/** Archive or restore an attachment of the thread (`geste`: archive | restore). */
export function attachmentArchivePath(tid, pid, action) {
  return `/api/v3/ui/threads/${tid}/attachments/${pid}/${action}`;
}

/** The real deletion: `genre` message, piece or document. */
export function erasePath(tid, kind, id) {
  if (kind === 'document') return `/api/v3/ui/threads/${tid}/documents/${id}/erase`;
  return `/api/v3/ui/threads/${tid}/${kind === 'message' ? 'messages' : 'attachments'}/${id}/erase`;
}

/** The body of a real deletion. */
export function eraseBody(kind, cause) {
  return { reason: cause };
}

/**
 * The name of who hid: the author by their name if they hid their own, otherwise the
 * readable part of the handle (`clara@agora` → `clara`).
 */
export function hiderName(par, authorHandle, authorName) {
  if (!par) return tp('docs.someone');
  if (typeof par === 'object') {
    const handle = typeof par.handle === 'string' ? par.handle : '';
    if (authorHandle && handle && handle === authorHandle && authorName) return authorName;
    if (par.display_name) return String(par.display_name);
    if (par.name) return String(par.name);
    if (handle) return handle.split('@')[0] || handle;
    return tp('docs.someone');
  }
  const raw = String(par);
  if (authorHandle && raw === authorHandle && authorName) return authorName;
  if (/^operateur:/.test(raw)) return tp('docs.operator');
  return raw.split('@')[0] || raw;
}

/** "Message hidden by X · date"; `quand` is already the readable time. */
export function hiddenLabel(who, whenAt) {
  return tp('docs.hidden_by', { qui: who }) + (whenAt ? ` · ${whenAt}` : '');
}

/** The attachments of the list, live and archived. */
export function partitionAttachments(items) {
  const aliveOnes = [];
  const archivedOnes = [];
  for (const p of items || []) (p && p.archived_at ? archivedOnes : aliveOnes).push(p);
  return { vivantes: aliveOnes, archivees: archivedOnes };
}

/** The filter of the file grid: "Archived · N". */
export function archivedOnesLabel(n) { return tp('docs.archived_n', { n }); }

/** An archived attachment of the grid: "Archived by X · date". */
export function archivedAttachmentLabel(par, whenAt) {
  return tp('docs.piece_archived_by', { qui: hiderName(par) }) + (whenAt ? ` · ${whenAt}` : '');
}

/** The visible feedback after archiving: "« name » archived". */
export function archiveReturn(name) { return tp('docs.piece_archived_ret', { nom: name || tp('docs.file_noun') }); }

/**
 * The reason of an erasure: mandatory, 500 characters at most. Returns the text to send, or
 * null while it is missing.
 */
export const CAUSE_MAX = 500;
export function erasureCause(text) {
  const t = String(text || '').trim();
  return t && t.length <= CAUSE_MAX ? t : null;
}

const WHAT_TO_ERASE = { message: 'docs.w_msg_ce', piece: 'docs.w_file_ce', document: 'docs.w_doc_ce' };

/**
 * The title and text of the "Erase permanently…" window. `rangeable`: the human can also
 * hide or archive it, and the notice reminds them (an agent's message cannot be hidden from
 * the interface).
 */
export function eraseText(kind, name, fileable = true) {
  const what = tp(WHAT_TO_ERASE[kind] || 'docs.w_content_ce');
  const filed = !fileable ? '.' : tp(kind === 'message' ? 'docs.erase_hide_instead' : 'docs.erase_archive_instead');
  return {
    titre: tp('docs.erase_title', { quoi: what }),
    avis: (name ? tp('docs.erase_warn_named', { nom: name }) : tp('docs.erase_warn_plain')) + filed,
  };
}

/** The refusal of an erasure said plainly; null for another refusal. */
export function eraseRefusal(e) {
  if (!e || !e.body) return null;
  if (e.status === 422 && e.body.error === 'reason_required') {
    return tp('docs.erase_reason_req');
  }
  if (e.status === 409 && e.body.error === 'system_line') return tp('docs.erase_sys_line');
  return null;
}

// -- the "Document … deposited" line of the thread ---------------------------------

/**
 * The system line of a Markdown document deposit (neither the opening of a deck, nor a
 * deletion, nor files added to a deck, nor an archiving).
 */
export function isDepositLine(m) {
  const d = m && m.event_data;
  return !!m && m.kind === 'system' && m.event === 'document' && !!d && !!d.titre
    && !d.travail && !d.supprime && !d.fichiers && !d.archive_doc && !d.epingle_doc;
}

/**
 * The silent line of an archiving or restoring: `event_data.archive_doc` is `archiver` or
 * `restaurer`. It is not a deposit, even when it carries a title.
 */
export function isArchiveLine(m) {
  const g = m && m.event_data && m.event_data.archive_doc;
  return !!m && m.kind === 'system' && m.event === 'document'
    && (g === 'archiver' || g === 'restaurer');
}

/**
 * The silent line of a pinning or unpinning: `event_data.epingle_doc` is `epingler` or
 * `desepingler`.
 */
export function isPinLine(m) {
  const g = m && m.event_data && m.event_data.epingle_doc;
  return !!m && m.kind === 'system' && m.event === 'document'
    && (g === 'epingler' || g === 'desepingler');
}

/**
 * The number of the document this line deposits: the one it carries if present; otherwise
 * the document with the same title deposited at the same instant (same transaction,
 * `db/documents.create`), otherwise the last with the same title deposited before the line;
 * null if nothing matches (deleted document).
 */
export function depositDocument(m, docList) {
  if (!isDepositLine(m)) return null;
  if (m.event_data.document) return m.event_data.document;
  const sameOnes = (docList || []).filter((d) => d.title === m.event_data.titre);
  const same = sameOnes.find((d) => d.created_at === m.created_at);
  if (same) return same.id;
  const before = sameOnes.filter((d) => d.created_at <= m.created_at)
    .sort((a, b) => (a.created_at < b.created_at ? 1 : -1));
  return before.length ? before[0].id : null;
}

// -- the thread card and the page of a document -----------------------------
//
// The user read "Archived (38) · 50 files exchanged" without knowing what was for them. The
// card now says, according to their own list: "For you" on top (new, opened, modified, to
// decide), then folded "Agent notes (N)", "Filed (N)" (filed and archived together); files
// have their line under the card, "Attachments (N)". The page of a document puts first the
// action expected of them: File (for you), I've decided (to decide), nothing (a note: "It's
// for me").

/**
 * The state of the line in the viewing human's list: `state` (`new`, `open`, `modified`,
 * `filed`), `comment` (filed: `read`, `unopened`, `decided`, `automatic`), `filed_at`. Their
 * own list (`state` of GET /api/v3/ui/documents) wins over `human_state` (the thread's human,
 * which agents read); null if neither is known.
 */
export function lineState(l) {
  if (!l) return null;
  if (l.state) return { state: l.state, comment: l.comment || null, filed_at: l.filed_at || null };
  const e = l.human_state;
  if (e && e.state) return { state: e.state, comment: e.comment || null, filed_at: e.filed_at || null };
  return null;
}

/** A note between agents; a deck to decide is never one. */
export function isNote(x) { return !!x && x.audience === 'agents' && x.nature !== 'decide'; }

/** Never opened by the human (without a known state: never visited). */
export function isNew(l) {
  const e = lineState(l);
  return e ? e.state === 'new' : !(l && l.seen_at);
}

/**
 * The card lines in four groups: `epingles` (live and pinned at the top of the thread,
 * sorted by pin date, never swept by "File all" even once read or filed), `pourToi` (for the
 * human, neither filed nor pinned: to read and to decide), `notes` (between agents, neither
 * filed nor pinned), `ranges` (filed by them or automatically, and those archived for
 * everyone); `nouveaux`: the never opened of `pourToi`.
 */
export function classifyCard(lines) {
  const pins = [];
  const forYou = [];
  const notes = [];
  const filedOnes = [];
  for (const l of lines || []) {
    if (!l) continue;
    if (!l.archived_at && l.pinned_at) { pins.push(l); continue; }
    const e = lineState(l);
    if (l.archived_at || (e && e.state === 'filed')) filedOnes.push(l);
    else if (isNote(l)) notes.push(l);
    else forYou.push(l);
  }
  pins.sort((a, b) => String(a.pinned_at).localeCompare(String(b.pinned_at)) || (a.id - b.id));
  return { epingles: pins, pourToi: forYou, notes, ranges: filedOnes, nouveaux: forYou.filter(isNew).length };
}

const STATE_WORDS = { new: 'docs.state_nouveau', open: 'docs.state_ouvert', modified: 'docs.state_modifie' };

/**
 * The state word of a "For you" line, at the start of its count line: "new", "opened",
 * "modified"; nothing for one to decide (its sign says so) nor without a known state.
 */
export function stateWord(l) {
  if (lineNature(l) === 'decide') return '';
  const e = lineState(l);
  if (!e) return '';
  return STATE_WORDS[e.state] ? tp(STATE_WORDS[e.state]) : '';
}

/**
 * How a line left the list: "archived for everyone", "read", "filed unopened", "decided",
 * "filed automatically", "filed".
 */
export function filedWord(l) {
  if (l && l.archived_at) return tp('docs.filed_archived_all');
  const e = lineState(l);
  const c = e && e.comment;
  const m = { read: 'docs.state_lu', unopened: 'docs.filed_unread', decided: 'docs.sign_tranche', automatic: 'docs.filed_auto' };
  return tp(m[c] || 'docs.state_range');
}

/** The date of a filed one: the archive, or the filing (automatically: none). */
export function dateRange(l) {
  if (l && l.archived_at) return l.archived_at;
  const e = lineState(l);
  return (e && e.filed_at) || null;
}

/** "2 new"; empty at 0. */
export function newOnesLabel(n) { return n ? tn('docs.new_count', n) : ''; }

/**
 * The line under the card: the images and files exchanged in the thread, which open the grid
 * of the layer. No longer at the bottom of the card.
 */
export function attachmentsLabel(n) { return tp('docs.card_files', { n }); }

/**
 * The feedback of a filing, with "Cancel" beside it: "« title » filed", "3 documents filed".
 */
export function filingFeedback(titles) {
  const t = titles || [];
  if (t.length === 1) return tp('docs.filed_one_ret', { titre: t[0] });
  return tp('docs.filed_many_ret', { n: t.length });
}

/** The tooltip of the ✓ of a line: what the author will know. */
export function fileAwayHelp(l) {
  const opened = !isNew(l);
  if (lineNature(l) === 'decide') {
    return tp(opened ? 'docs.file_tip_decide_open' : 'docs.file_tip_decide_unread');
  }
  return opened ? tp('docs.file_tip_read')
    : tp('docs.file_tip_unread');
}

/** The fingerprint of the card: the state of each line in addition to `signature`. */
export function cardSignature(lines) {
  return (lines || []).map((l) => {
    /** @type {{state?: string, comment?: string|null, filed_at?: string|null}} */
    const e = lineState(l) || {};
    return `${l.cle}:${l.titre}:${l.nature || ''}:${l.audience || ''}:${l.to_review ?? ''}:${e.state || ''}:${e.comment || ''}:`
      + `${e.filed_at || ''}:${l.seen_at ? 1 : 0}:${l.regard || ''}:${l.archived_at || ''}:${l.pinned_at || ''}`;
  }).join('|');
}

/**
 * The routes of the human's list, in batch: `file`, `unfile` (Cancel, Put back in my
 * list), `new` (Mark "new" again). Body: `{ids}`.
 */
export function listPath(action) { return `/api/v3/ui/documents/${action}`; }

/** The route that classifies a document: `{audience}`. */
export function audiencePath(tid, id) { return `/api/v3/ui/threads/${tid}/decks/${id}/audience`; }

/** What is expected of the human on the page: `trancher`, `note` or `pour_toi`. */
export function pageCategory(doc) {
  if (!doc) return 'pour_toi';
  if (doc.nature === 'decide') return 'trancher';
  return isNote(doc) ? 'note' : 'pour_toi';
}

/**
 * The tag next to the page title: "for you · opened", "agent note", "to decide · 1", "filed
 * · read", "archived". `e`: the state of the list (`lineState`), null if unknown.
 */
export function pageTag(doc, e) {
  if (doc && doc.archived_at) return { libelle: tp('core.palier_archive'), classe: 'range', aide: tp('docs.page_archived_tip') };
  if (e && e.state === 'filed') {
    const m = { read: 'docs.state_lu', unopened: 'docs.without_opening', automatic: 'docs.auto_word' };
    const word = m[e.comment] ? tp(m[e.comment]) : '';
    return { libelle: e.comment === 'decided' ? tp('docs.sign_tranche') : tp('docs.state_range') + (word ? ` · ${word}` : ''), classe: 'range',
      aide: tp('docs.page_filed_tip') };
  }
  const cat = pageCategory(doc);
  if (cat === 'trancher') {
    const s = documentSign('decide', doc && doc.to_review, null, 'assemblage');
    return { libelle: s.libelle, classe: s.classe, aide: s.aide };
  }
  if (cat === 'note') return { libelle: tp('docs.page_agent_note'), classe: 'note', aide: tp('docs.page_agent_note_tip') };
  const word = e && STATE_WORDS[e.state] ? tp(STATE_WORDS[e.state]) : '';
  return { libelle: tp('docs.for_you_low') + (word ? ` · ${word}` : ''), classe: 'pourtoi', aide: tp('docs.page_for_you_tip') };
}

/**
 * The banner of a filed document, at the top of its page; "Put back in my list" is the
 * button beside it. `quand` is already the readable time (when).
 */
export function filedBannerLabel(e, whenAt) {
  const c = e && e.comment;
  const t = { read: tp('docs.banner_read'), unopened: tp('docs.banner_unread'),
    decided: tp('docs.banner_decided'), automatic: tp('docs.banner_auto') }[c] || tp('docs.banner_filed');
  return whenAt && c !== 'automatic' ? `${t} · ${whenAt}` : t;
}

/**
 * "Next ›": the next one of "For me" after document `cle` (`${thread_id}:${id}`). `avant`:
 * the list known before the action, to keep order once the document is out; `apres`: the
 * fresh list. The first of `apres` that followed it in `avant`, otherwise the first other;
 * null if the list is empty.
 */
export function nextInList(before, after, key) {
  const k = (x) => `${x.thread_id}:${x.id}`;
  const remainingOnes = (after || []).filter((x) => x && k(x) !== key);
  if (!remainingOnes.length) return null;
  const a = before || [];
  const i = a.findIndex((x) => x && k(x) === key);
  if (i >= 0) {
    for (const x of a.slice(i + 1)) {
      const y = remainingOnes.find((r) => k(r) === k(x));
      if (y) return y;
    }
  }
  return remainingOnes[0];
}

/**
 * Indexes the current documents/decks of a thread (the list `lignes` produced by
 * `documents.js`) so that the thread pills know whether a document is still to be handled or
 * already decided / filed / archived.
 */
export function indexThreadDocuments(lines) {
  const byDeck = new Map();
  const byDoc = new Map();
  const byTitle = new Map();
  const list = lines || [];
  for (const l of list) {
    if (!l) continue;
    if (l.genre === 'travail') {
      byDeck.set(Number(l.id), l);
      if (l.regard != null) byDoc.set(Number(l.regard), l);
    } else {
      byDoc.set(Number(l.id), l);
    }
    if (l.titre && !byTitle.has(l.titre)) byTitle.set(l.titre, l);
  }
  return { parTravail: byDeck, parDoc: byDoc, parTitre: byTitle, complet: list.length < 200 };
}

/**
 * Current status of the document targeted by a `document` system line of the thread, from
 * the index produced by `indexThreadDocuments`. Returns `{ regle: false }` if the document
 * still awaits the human, `{ regle: true, libelle, classe }` if it is already decided /
 * filed / read / archived / agent note (or deleted), or `null` if the index is not loaded
 * yet. Pure.
 */
export function threadLineDocumentStatus(m, index) {
  if (!index || !m || m.event !== 'document') return null;
  const d = m.event_data || {};
  let l = null;
  if (d.document != null) {
    const id = Number(d.document);
    l = (d.travail || d.fichiers)
      ? (index.parTravail.get(id) || index.parDoc.get(id))
      : (index.parDoc.get(id) || index.parTravail.get(id));
  }
  if (!l && d.titre) l = index.parTitre.get(d.titre) || null;
  if (!l) return index.complet ? { regle: true, libelle: tp('docs.st_deleted'), classe: 'archive' } : null;
  const natureKind = lineNature(l);
  if (l.archived_at) return { regle: true, libelle: tp('core.palier_archive'), classe: 'archive', nature: natureKind };
  const e = lineState(l);
  if (e && e.state === 'filed') {
    if (e.comment === 'decided') return { regle: true, libelle: tp('docs.sign_tranche'), classe: 'tranche', nature: natureKind };
    if (e.comment === 'read') return { regle: true, libelle: tp('docs.state_lu'), classe: 'lu', nature: natureKind };
    return { regle: true, libelle: tp('docs.state_range'), classe: 'range', nature: natureKind };
  }
  if (isNote(l)) return { regle: true, libelle: tp('docs.state_note'), classe: 'note', nature: natureKind };
  // A deck opened and still empty (0 blocks) does not yet await action from the human: it
  // stays a discreet pill as long as nothing is deposited.
  if (l.genre === 'travail' && !l.blocks) {
    return { regle: true, vide: true, libelle: tp('docs.st_empty'), classe: 'range', nature: natureKind };
  }
  if (natureKind === 'decide' && l.blocks > 0 && l.to_review === 0) {
    return { regle: true, libelle: tp('docs.sign_tranche'), classe: 'tranche', nature: natureKind };
  }
  return { regle: false, nature: natureKind };
}
