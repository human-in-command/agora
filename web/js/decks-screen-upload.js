/*
 * Odea v2 — decks-screen-upload.js: direct file dropzone, paste capture, and upload
 * tray for review decks, extracted from decks-screen.js.
 */

import { clear, sendFile, h } from './core.js';
import { wireRepo, icon } from './attachments.js';
import { fileKind, pasteName, readableSize } from './attachments-pure.js';
import { tp } from './i18n-pure.js';
import {
  ACK_MS, fileDepositPath, withPanels, CAPTION_MAX, addLabel, progression,
  refusalBeforeDeposit, depositRefusal, replaceBlock,
} from './decks-pure.js';
import { readDataUrl } from './decks-screen-shared.js';

export function createUploadTray({
  state, tid, docId, hostName, frameCenter, center, box, tray, veil, entry,
  canWrite, draw, choose, read,
}) {
  // Each file: { fichier, nom, legende, etat: attente | envoi | ok | refus, erreur, el };
  // `el`, its tray line, made once (the caption input keeps focus when another's state
  // changes).
  const repo = { liste: [], envoi: false, minuteur: null };

  function chooseFiles() { if (canWrite()) entry.click(); }
  entry.addEventListener('change', () => { addFiles([...entry.files], false); entry.value = ''; });

  /**
   * Puts files in the tray; what is refused in advance (type, size, empty) is said there,
   * without leaving.
   */
  function addFiles(files, paste) {
    if (!canWrite() || !files.length) return;
    clearTimeout(repo.minuteur);
    // a finished, successful send gives way to new ones
    if (!repo.envoi && progression(repo.liste).fini) withdrawRepo((x) => x.etat !== 'attente');
    const date = new Date();
    for (const f of files) {
      const name = paste || !f.name ? pasteName(f, date) : f.name;
      const refusal = refusalBeforeDeposit({ name, type: f.type, size: f.size });
      // `avant`: refused before sending, outside the "n / N sent" count
      repo.liste.push({ fichier: f, nom: name, legende: '', etat: refusal ? 'refus' : 'attente', erreur: refusal, avant: !!refusal, el: null });
    }
    drawRepo();
    const firstOne = repo.liste.find((x) => x.etat === 'attente' && x.el);
    if (firstOne && state.mode === 'bureau') firstOne.el.leg.focus({ preventScroll: true });
  }

  function withdrawRepo(what) {
    for (const x of repo.liste.filter(what)) if (x.el) x.el.ligne.remove();
    repo.liste = repo.liste.filter((x) => !what(x));
  }

  function closeRepo() {
    if (repo.envoi) return;
    clearTimeout(repo.minuteur);
    withdrawRepo(() => true);
    drawRepo();
  }

  /**
   * The line of a tray file: thumbnail, name and size, caption, state (sending, added,
   * refusal in plain words), remove.
   */
  function repoLine(x) {
    const kind = fileKind(x.fichier);
    const thumb = kind === 'image' ? h('img', { class: 'trv-repo-img', alt: '' })
      : h('span', { class: 'trv-repo-ic', 'aria-hidden': 'true' }, kind === 'pdf' ? 'PDF' : icon(kind === 'archive' ? 'archive' : 'fichier', '20'));
    if (kind === 'image' && x.etat !== 'refus') readDataUrl(x.fichier).then((u) => { thumb.src = u; }, () => {});
    const leg = h('input', { class: 'trv-repo-leg', type: 'text', maxlength: String(CAPTION_MAX), placeholder: tp('te.caption_opt_ph'),
      'aria-label': tp('te.caption_aria', { nom: x.nom }), autocomplete: 'off' });
    leg.addEventListener('input', () => { x.legende = leg.value; });
    leg.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); sendRepo(); }
    });
    const withdraw = h('button', { class: 'cmp-attachment-x', type: 'button', text: '×', 'aria-label': tp('te.remove_file_aria', { nom: x.nom }), title: tp('disp.remove_btn') });
    withdraw.addEventListener('click', () => { withdrawRepo((y) => y === x); drawRepo(); });
    const status = h('div', { class: 'trv-repo-st' });
    const line = h('li', { class: 'trv-repo-l' }, thumb,
      h('div', { class: 'trv-repo-c' },
        h('div', { class: 'trv-repo-n' }, h('span', { class: 'trv-repo-name', text: x.nom, title: x.nom }),
          h('span', { class: 'faint', text: readableSize(x.fichier.size || 0) })),
        leg, status),
      withdraw);
    x.el = { ligne: line, leg, statut: status, retirer: withdraw };
    return line;
  }

  function updateLineRepo(x) {
    const { ligne: line, leg, statut: status, retirer: withdraw } = x.el;
    line.dataset.etat = x.etat;
    leg.hidden = x.etat === 'refus' && !leg.value;
    leg.disabled = x.etat !== 'attente' || repo.envoi;
    withdraw.hidden = x.etat === 'envoi' || x.etat === 'ok' || repo.envoi;
    clear(status);
    status.removeAttribute('role');
    if (x.etat === 'envoi') status.textContent = tp('te.uploading');
    else if (x.etat === 'ok') status.textContent = x.bloc ? tp('te.added_to_deck_block', { id: x.bloc }) : tp('te.added_to_deck');
    else if (x.etat === 'refus') { status.setAttribute('role', 'alert'); status.textContent = x.erreur; }
  }

  let headRepo = null;
  function drawRepo() {
    tray.hidden = !repo.liste.length;
    hostName.classList.toggle('trv-depot-ouvert', !!repo.liste.length);
    if (!repo.liste.length) { clear(tray); headRepo = null; return; }
    if (!headRepo) {
      const close = h('button', { class: 'btn small trv-depot-fermer', type: 'button' });
      close.addEventListener('click', () => closeRepo());
      const send = h('button', { class: 'btn small primary trv-depot-envoyer', type: 'button' });
      send.addEventListener('click', () => sendRepo());
      headRepo = { titre: h('b', { text: tp('te.tray_title') }), etatEl: h('span', { class: 'faint trv-repo-prog', role: 'status' }),
        liste: h('ul', { class: 'trv-repo-list' }), fermer: close, envoyer: send };
      clear(tray).append(h('div', { class: 'trv-repo-h' }, headRepo.titre, headRepo.etatEl), headRepo.liste,
        h('div', { class: 'trv-repo-b' }, close, send));
    }
    for (const x of repo.liste) {
      if (!x.el) headRepo.liste.appendChild(repoLine(x));
      updateLineRepo(x);
    }
    const p = progression(repo.liste);
    headRepo.etatEl.textContent = p.texte;
    headRepo.envoyer.textContent = repo.envoi ? tp('te.uploading') : addLabel(p.attente);
    headRepo.envoyer.hidden = !p.attente && !repo.envoi;
    headRepo.envoyer.disabled = repo.envoi || !p.attente;
    headRepo.fermer.textContent = tp(p.attente ? 'common.cancel' : 'common.close');
    headRepo.fermer.disabled = repo.envoi;
  }

  /**
   * An added block takes its place right away (the following reread restores the server
   * order).
   */
  function setBlock(b) {
    state.blocs = state.blocs.some((x) => x.id === b.id) ? replaceBlock(state.blocs, b) : withPanels([...state.blocs, b]);
    draw();
  }

  /**
   * Sends, one by one and in order, the waiting files. A closed thread, a vanished document
   * or an ended session stop the send: the following ones do not leave, and say so.
   */
  async function sendRepo() {
    if (repo.envoi || !canWrite()) return;
    const batch = repo.liste.filter((x) => x.etat === 'attente');
    if (!batch.length) return;
    repo.envoi = true;
    let first = null;
    let stop = null;
    for (const x of batch) {
      if (state.demonte) return;
      if (stop) { x.etat = 'refus'; x.erreur = depositRefusal(stop, x.nom); continue; }
      x.etat = 'envoi';
      drawRepo();
      try {
        const r = await sendFile(fileDepositPath(tid, docId, x.nom, x.legende), x.fichier);
        x.etat = 'ok';
        if (r && r.block) {
          x.bloc = r.block.id;
          if (first === null) first = r.block.id;
          if (!state.demonte) setBlock(r.block);
        }
      } catch (e) {
        x.etat = 'refus';
        x.erreur = depositRefusal(e, x.nom, x.fichier.size);
        if ([401, 404].includes(e.status) || (e.body && e.body.error === 'thread_closed')) stop = e;
      }
    }
    if (state.demonte) return;
    repo.envoi = false;
    drawRepo();
    if (first !== null) { choose(first, true); read(); }
    // all gone: the tray withdraws by itself, the count says the result
    if (progression(repo.liste).fini && !repo.liste.some((x) => x.etat === 'refus')) {
      repo.minuteur = setTimeout(() => { if (!state.demonte && !repo.envoi) closeRepo(); }, ACK_MS);
    }
  }

  /**
   * The tray: on desktop, at the head of the block column; on phones, a sheet at the bottom.
   */
  function placeTray() {
    if (state.mode === 'bureau') frameCenter.insertBefore(tray, center);
    else hostName.insertBefore(tray, box);
  }

  // drag and drop on the block column (desktop): the shared enlarged drop zone: the overlay
  // says where the file lands, and withdraws cleanly (leave, drop, Escape).
  wireRepo({
    hote: /** @type {Document} */ (/** @type {unknown} */ (frameCenter)),
    voile: veil,
    accepte: () => canWrite() || null, dire: null,
    deposer: (_, files) => addFiles(files, false),
  });

  // paste an image (Ctrl+V), outside input: an input keeps its paste
  const onPaste = (ev) => {
    if (!canWrite() || state.demonte || !hostName.isConnected) return;
    const t = ev.target;
    // the caption of a tray file does not take images: the paste goes to the tray
    if (t && t.closest && t.closest('input, textarea, select, [contenteditable="true"]') && !tray.contains(t)) return;
    const files = [...((ev.clipboardData && ev.clipboardData.files) || [])];
    if (!files.length) return;
    ev.preventDefault();
    addFiles(files, true);
  };
  document.addEventListener('paste', onPaste);

  const canEscapeUpload = () => !!(repo.liste.length && !repo.envoi);

  function stopUpload() {
    clearTimeout(repo.minuteur);
    document.removeEventListener('paste', onPaste);
  }

  return { chooseFiles, addFiles, closeRepo, canEscapeUpload, placeTray, stopUpload };
}
