// @ts-check
/*
 * Odea v2 — events-documents-pure.js: the lines about documents and the feedback on their blocks: deposit,
 * attach, files, archive, pin, decisions and remarks on a block or a document.
 * Each renderer takes the `event_data` and the line, and returns `{famille, ton, qui, texte,
 * ...}`, or null to leave the line to the neutral rendering (the server's text). Pure.
 */

import { tn, tp } from './i18n-pure.js';
import { readableName } from './events-shared-pure.js';


/**
 * The deposit of a document, the opening of a deck, adding files, archiving, deletion
 * ("domain/events.py::_document").
 */
export function documentText(d) {
  const who = readableName(d.qui);
  const said = (key) => tp(key, { qui: who, titre: d.titre });
  if (d.action === 'ready') return said('ev.ready_doc');
  if (d.action === 'attach') {
    const ro = d.effective_access_mode === 'read' || d.access_mode === 'read';
    return tp(ro ? 'ev.attached_doc_ro' : 'ev.attached_doc', { qui: who, titre: d.titre, origin: d.origin_thread_id || '' });
  }
  if (d.action === 'detach') return said('ev.detached_doc');
  if (d.fichiers) {
    return tp('ev.added_files_to', { qui: who, fichiers: tn('ev.n_files', d.fichiers), titre: d.titre });
  }
  // A new version of the document (`deposer --remplace`).
  if (d.version != null) return tp('ev.updated_doc', { qui: who, titre: d.titre, version: d.version });
  if (d.archive_doc === 'restaurer') return said('ev.restored_doc');
  // The human's "I'm done"
  if (d.archive_doc === 'archiver' && d.fini) return said('ev.done_with_doc');
  if (d.archive_doc === 'archiver') return said('ev.archived_doc');
  // Pin or unpin a document of the thread
  if (d.epingle_doc === 'epingler') return said('ev.pinned_doc');
  if (d.epingle_doc === 'desepingler') return said('ev.unpinned_doc');
  if (d.retours) return said('ev.sent_feedback') + (d.resume ? ` (${d.resume})` : '');
  if (d.travail) return said('ev.opened_assembly');
  if (d.supprime) return said('ev.deleted_doc');
  return said('ev.deposited_doc');
}

/**
 * The action of a decision on a block: the wording that says the status. The default choices
 * have their verb, their feminine variants too (keys come from the set label: "Retenue" →
 * `retenue`), and a free choice reads "has decided" (its label is shown next to it). Pure.
 */
function localizeBlockStatusLabel(status, label) {
  if (!label) return null;
  const folded = String(label).trim().toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
  if ((status === 'retenu' || status === 'kept') && (folded === 'retained' || folded === 'kept' || folded === 'keep' || folded === 'retenu' || folded === 'garder')) {
    return tp('trv.st_kept');
  }
  if ((status === 'a_refaire' || status === 'to_redo') && (folded === 'to redo' || folded === 'redo' || folded === 'a refaire' || folded === 'reprendre')) {
    return tp('trv.st_redo');
  }
  if ((status === 'ecarte' || status === 'discarded') && (folded === 'discarded' || folded === 'discard' || folded === 'ecarte' || folded === 'ecarter')) {
    return tp('trv.st_discarded');
  }
  return label;
}

function statusVerb(status) {
  switch (status) {
    case 'retenu': case 'retenue': case 'kept': return { avant: tp('ev.v_kept'), apres: '' };
    case 'ecarte': case 'ecartee': case 'discarded': return { avant: tp('ev.v_rejected'), apres: '' };
    case 'a_refaire': case 'to_redo': return { avant: tp('ev.v_marked'), apres: tp('ev.to_redo') };
    case 'a_revoir': return { avant: tp('ev.v_marked'), apres: tp('ev.to_review') };
    case 'a_voir': case 'to_review': return { avant: tp('ev.v_deferred'), apres: tp('ev.to_see') };
    default: return { avant: tp('ev.v_decided'), apres: '' };
  }
}

/** The renderers of this family, keyed by event kind. */
export const DOCUMENT_RENDERERS = {
  document: (d) => {
    const who = readableName(d.qui);
    return { famille: 'document', ton: 'accent', qui: who, texte: documentText(d) };
  },
  block_status: (d) => {
    const who = readableName(d.qui);
    const v = statusVerb(d.statut);
    return { famille: 'document', ton: 'accent', qui: who,
      texte: tp('ev.bloc_status', { qui: who, verbe: v.avant, extrait: d.extrait, apres: v.apres }),
      libelle: localizeBlockStatusLabel(d.statut, d.libelle), document: d.document || null, bloc: d.bloc || null };
  },
  block_remark: (d) => {
    const who = readableName(d.qui);
    return { famille: 'document', ton: 'accent', qui: who,
      texte: tp('ev.remark_on_bloc', { qui: who, extrait: d.extrait }),
      libelle: null, document: d.document || null, bloc: d.bloc || null };
  },
  document_remark: (d) => {
    const who = readableName(d.qui);
    return { famille: 'document', ton: 'accent', qui: who,
      texte: tp('ev.remark_on_doc', { qui: who, titre: d.titre }),
      libelle: null, document: d.document || null };
  },
};
