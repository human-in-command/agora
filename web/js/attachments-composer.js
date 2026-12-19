/*
 * Odea v2 — the user's interface, attachments-composer.js:
 * default attachment display preference ("Inline" / "Large" in the ⋯ menu and composer),
 * thread composer pending attachment queue/upload (`attachmentsZone`), and page-level
 * drag-and-drop overlay (`filesAttach`, `forbidOpeningFile`, `wireRepo`).
 *
 * Imports `attachments-media.js`; never imports `attachments.js` or `attachments-cards.js`.
 */

import { tp } from './i18n-pure.js';
import { api, clear, sendFile, errorBox, h } from './core.js';
import { t as tr } from './i18n.js';
import { ACCEPT, addHelp, depositPath, fileKind, readDisplay, pasteName,
  refusalBeforeSend, readableSize } from './attachments-pure.js';
import { icon, readDataUrl } from './attachments-media.js';

// -- the human's default display (server v67) ----------------------------------------------

const DISPLAY_PATH = '/api/v3/ui/me/display';
const DISPLAY_CHOICE = [['inline', 'pieces.disp_inline'], ['large', 'pieces.disp_large']];
let preference = null;    // the read: Promise<'ligne' | 'grand' | null>
let knownPref = null;     // its value once come; null: server without v67 (or not read yet)
const subscribers = new Set(); // (value) => void: the group of the ⋯ menu

function setPreference(v) {
  knownPref = v;
  for (const f of subscribers) f(v);
}

/**
 * The human's preference, read once; null if the server does not know it (404 of a server
 * without v67). A missing network or a session not yet open (401) will be retried.
 */
export function readPreference() {
  if (!preference) {
    preference = api('GET', DISPLAY_PATH).then((r) => {
      setPreference(readDisplay(r));
      return knownPref;
    }, (e) => {
      if (!e || !e.status || e.status === 401) preference = null;
      return null;
    });
  }
  return preference;
}

/**
 * An "Inline / Large" segment: `choisir(v)` on click, left and right arrows for the
 * neighbor; `menu`: its buttons are entries of the ⋯ menu. Returns `{ el, marquer(v) }`.
 */
function displaySegment(choose, tagLabel, menu) {
  const el = h('div', { class: 'seg', role: menu ? 'group' : 'radiogroup', 'aria-label': tagLabel },
    ...DISPLAY_CHOICE.map(([v, key]) => h('button', { type: 'button', role: menu ? 'menuitemradio' : 'radio', dataset: { affichage: v }, text: tp(key) })));
  const btns = [...el.querySelectorAll('[data-affichage]')];
  const mark = (v) => {
    for (const b of btns) {
      b.classList.toggle('on', b.dataset.affichage === v);
      b.setAttribute('aria-checked', String(b.dataset.affichage === v));
    }
  };
  el.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-affichage]');
    if (!b) return;
    ev.stopPropagation();
    choose(b.dataset.affichage);
  });
  el.addEventListener('keydown', (ev) => {
    if (ev.key !== 'ArrowLeft' && ev.key !== 'ArrowRight') return;
    const i = btns.indexOf(document.activeElement);
    if (i < 0) return;
    ev.preventDefault();
    ev.stopPropagation();
    const j = (i + 1) % btns.length;
    choose(btns[j].dataset.affichage);
    btns[j].focus();
  });
  return { el, marquer: mark };
}

/**
 * The "Attachments in the thread" group of the ⋯ menu, under Appearance: "Inline" or
 * "Large", the default of the attachments the human sends. Hidden while the server does not
 * answer (and for good without v67). The choice leaves right away; a refusal restores the
 * old one.
 */
export function displayGroup() {
  const seg = displaySegment(async (v) => {
    const before = knownPref;
    if (!before || v === before) return;
    seg.marquer(v);
    try {
      setPreference(readDisplay(await api('PUT', DISPLAY_PATH, { display: v })) || v);
      preference = Promise.resolve(knownPref);
    } catch (e) {
      setPreference(before);
    }
  }, tp('pieces.disp_label'), true);
  const g = h('div', { class: 'menu-theme menu-affichage', role: 'group', 'aria-label': tp('pieces.disp_label'), hidden: true,
    title: tp('pieces.disp_tip') },
  h('span', { class: 'menu-theme-t', text: tp('pieces.disp_label') }), seg.el);
  subscribers.add((v) => {
    if (v) seg.marquer(v);
    g.hidden = !v;
  });
  // Set before the session opens: the read is retried at navigation.
  addEventListener('odea:navigation', () => { if (g.hidden) readPreference(); });
  readPreference();
  return g;
}

// -- in a thread's composer ----------------------------------------------------------------

/**
 * The pending attachments of a composer: an "Attach" button (native selector: on mobile,
 * photo, camera or files), pasting a capture into the text area, dropping a file dragged
 * onto the composer. Each attachment shows (thumbnail or PDF, name, size) and can be removed
 * before sending. `envoyer(tid)` deposits them one by one, in order; at the first refusal,
 * it stops and keeps those not sent.
 */
export function attachmentsZone(status, aChange, opts) {
  // The waiting list comes from the caller (thread.js: one per thread, kept for the life of
  // the page), so that a rebuilt composer finds it; a zone without one keeps its own.
  const inWaiting = (opts && opts.enAttente) || [];
  const list = h('div', { class: 'cmp-attachments', hidden: true });
  const input = h('input', { type: 'file', accept: ACCEPT, multiple: true, hidden: true });
  // "Add a file…", no longer "Attach…", which read like "Join the thread" on the same page.
  const button = h('button', { class: 'btn cmp-joindre', type: 'button', text: tr('threads.attach'),
    title: tp('pieces.add_help_full', { aide: addHelp() }) });
  button.addEventListener('click', () => input.click());
  // The display of this send, taken from the human's default; shown with the pending files,
  // if the server knows it (v67).
  let choice = null;
  const seg = displaySegment((v) => { choice = v; seg.marquer(v); }, tp('pieces.in_thread_once'));
  const toggle = h('div', { class: 'cmp-display', title: tp('pieces.disp_once_tip') },
    h('span', { class: 'cmp-affichage-t', text: tp('pieces.in_thread') }), seg.el);
  readPreference();

  const redraw = () => {
    clear(list);
    list.hidden = !inWaiting.length;
    if (!inWaiting.length) choice = null;
    for (const x of inWaiting) {
      const withdraw = h('button', { class: 'cmp-attachment-x', type: 'button', text: '×',
        'aria-label': tp('pieces.remove_aria', { nom: x.nom }), title: tp('pieces.remove') });
      withdraw.addEventListener('click', () => {
        inWaiting.splice(inWaiting.indexOf(x), 1);
        redraw();
      });
      const kind = fileKind(x.fichier);
      const thumbnail = kind === 'image' ? h('img', { class: 'cmp-attachment-img', alt: '' })
        : kind === 'pdf' ? h('span', { class: 'cmp-attachment-ic', text: 'PDF' })
          : h('span', { class: 'cmp-attachment-ic', title: kind === 'archive' ? tp('pieces.kind_zip') : kind === 'video' ? tp('pieces.kind_video') : kind === 'audio' ? tp('pieces.kind_audio') : kind === 'texte' ? tp('pieces.kind_text') : tp('pieces.kind_file') },
            icon(kind, '20'));
      if (thumbnail.tagName === 'IMG') readDataUrl(x.fichier).then((u) => { thumbnail.src = u; }, () => {});
      const edit = (kind === 'image' && opts && typeof opts.surEditerImage === 'function')
        ? h('button', {
          class: 'cmp-attachment-edit', type: 'button',
          text: x.estCroquis ? tp('pieces.edit_sketch') : tp('pieces.annotate'),
          title: x.estCroquis ? tp('pieces.edit_sketch_tip') : tp('pieces.annotate_tip'),
          onclick: () => opts.surEditerImage(x),
        })
        : null;
      list.appendChild(h('div', { class: 'cmp-attachment', title: x.nom }, thumbnail,
        h('span', { class: 'cmp-attachment-name', text: x.nom }),
        h('span', { class: 'cmp-attachment-t', text: readableSize(x.fichier.size) }),
        edit, withdraw));
    }
    if (inWaiting.length && knownPref) {
      seg.marquer(choice || knownPref);
      list.appendChild(toggle);
    }
    if (aChange) aChange();
  };

  const append = (files, paste) => {
    const refusal = [];
    for (const f of files) {
      const r = refusalBeforeSend(f);
      if (r) { refusal.push(r); continue; }
      inWaiting.push({ fichier: f, nom: paste ? pasteName(f, new Date()) : (f.name || pasteName(f, new Date())) });
    }
    clear(status);
    for (const r of refusal) status.appendChild(h('div', { class: 'error-line', role: 'alert', text: r }));
    redraw();
  };

  const replaceOrAdd = (entryOld, file, name, isSketch = false) => {
    const r = refusalBeforeSend(file);
    if (r) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert', text: r }));
      return;
    }
    const item = { fichier: file, nom: name || file.name, estCroquis: isSketch };
    const idx = entryOld ? inWaiting.indexOf(entryOld) : -1;
    if (idx >= 0) inWaiting[idx] = item;
    else inWaiting.push(item);
    clear(status);
    redraw();
  };
  input.addEventListener('change', () => { append([...input.files], false); input.value = ''; });

  /** Paste (text area) and drag and drop (the whole composer). */
  const wire = (textZone, repoZone) => {
    textZone.addEventListener('paste', (ev) => {
      const files = [...((ev.clipboardData && ev.clipboardData.files) || [])];
      if (!files.length) return; // text: the ordinary paste
      ev.preventDefault();
      append(files, true);
    });
    repoZone.addEventListener('dragover', (ev) => {
      if (![...(ev.dataTransfer ? ev.dataTransfer.types : [])].includes('Files')) return;
      ev.preventDefault();
      repoZone.classList.add('depot');
    });
    repoZone.addEventListener('dragleave', (ev) => {
      if (!repoZone.contains(ev.relatedTarget)) repoZone.classList.remove('depot');
    });
    repoZone.addEventListener('drop', (ev) => {
      const files = [...((ev.dataTransfer && ev.dataTransfer.files) || [])];
      repoZone.classList.remove('depot');
      if (!files.length) return;
      ev.preventDefault();
      append(files, false);
    });
  };

  const send = async (tid) => {
    while (inWaiting.length) {
      const x = inWaiting[0];
      clear(status).appendChild(h('div', { class: 'faint', text: tp('pieces.uploading', { nom: x.nom }) }));
      try {
        await sendFile(depositPath(tid, x.nom, knownPref ? choice || knownPref : null), x.fichier);
      } catch (e) {
        clear(status).appendChild(errorBox(e));
        redraw();
        return false;
      }
      inWaiting.shift();
      redraw();
    }
    clear(status);
    return true;
  };

  // A list that arrives already filled (a composer rebuilt on a thread with pending
  // attachments) shows right away, like after a paste.
  redraw();
  return { liste: list, input, bouton: button, brancher: wire, envoyer: send, ajouter: append, remplacerOuAjouter: replaceOrAdd,
    nombre: () => inWaiting.length };
}

// -- the enlarged drop zone ----------------------------------------------------------------

/**
 * Does the drag carry files? Dragging text or an element of the page is not a drop, it stays
 * free.
 */
export const filesAttach = (ev) =>
  [...((ev.dataTransfer && ev.dataTransfer.types) || [])].includes('Files');

/**
 * Nowhere in the application does a file dropped by mistake open the browser on it: dragover
 * and drop neutralized at window level, once at startup (app.js). Drop zones take the
 * gesture before it and warn, to say their effect; the rest is silent.
 */
export function forbidOpeningFile() {
  const guard = (ev) => { if (filesAttach(ev)) ev.preventDefault(); };
  window.addEventListener('dragover', guard);
  window.addEventListener('drop', guard);
}

/**
 * Wires an enlarged drop zone (on the model of the block column of a document): `hote`
 * (document for a whole page) receives dragover / dragleave / drop; the overlay shows when
 * hovering with a file, disappears on leaving the host or the window, on drop, on Escape or
 * when the drag is cancelled (dragend). `accepte()` returns the drop context or null (right
 * to write, sheet under a layer…); `dire(ctx)` dresses the overlay when it shows;
 * `deposer(ctx, fichiers)` takes the dropped files. A drop already taken below (a thread
 * composer, the block column) does not count: `defaultPrevented` says it.
 */
export function wireRepo({ hote: hostName = document, voile: veil, accepte: accepted, dire: say, deposer: deposit }) {
  let shows = false;
  const onEscape = (ev) => { if (ev.key === 'Escape') hide(); };
  function show() {
    if (shows) return;
    shows = true;
    // a detached overlay (set at module load, outside the page) mounts here
    if (!veil.isConnected && document.body) document.body.appendChild(veil);
    veil.hidden = false;
    document.addEventListener('keydown', onEscape, true);
  }
  function hide() {
    if (!shows) return;
    shows = false;
    veil.hidden = true;
    document.removeEventListener('keydown', onEscape, true);
  }
  hostName.addEventListener('dragover', (ev) => {
    if (!filesAttach(ev)) return;
    const ctx = accepted ? accepted(ev) : true;
    if (!ctx) { hide(); return; }
    ev.preventDefault();
    if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'copy';
    if (say) say(ctx);
    show();
  });
  hostName.addEventListener('dragleave', (ev) => {
    if (!hostName.contains(/** @type {Node|null} */ (ev.relatedTarget))) hide();
  });
  hostName.addEventListener('drop', (ev) => {
    hide();
    if (ev.defaultPrevented) return; // taken below: the thread composer got it
    const files = [...((ev.dataTransfer && ev.dataTransfer.files) || [])];
    if (!files.length) return;
    const ctx = accepted ? accepted(ev) : true;
    if (!ctx) return;
    ev.preventDefault();
    deposit(ctx, files);
  });
  // a drag started from the page, cancelled (Escape) or dropped nowhere
  hostName.addEventListener('dragend', hide);
}
