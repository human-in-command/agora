/*
 * Agora v2 — the user's interface, attachments.js:
 * the attachments of a thread: carrier message rendering (`attachmentEl`), compact inline
 * thread lines (`lineEl`), and unified public entry point re-exporting media/icon/cache
 * helpers (`attachments-media.js`), preview cards (`attachments-cards.js`), and composer
 * upload / display preference / drop-zone helpers (`attachments-composer.js`).
 * Pure rules: attachments-pure.js.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { clear, h } from './core.js';
import { recordImages } from './viewer.js';
import { detectAttachmentReader } from './readers-pure.js';
import { inlineReaderCard, openReaderAttachment } from './readers.js';
import { lineKind, label, archivedLabel, lineLabel, rendered, readableSize,
  lineHead } from './attachments-pure.js';
import { icon, pinIcon, download, videoReader, audioReader, cutLesMedia, TEXT_MAX,
  wireMarkdown, textReader, zoneVideo, enlargeImage, imageFrame, readPreview,
  thumbnail, readPdf } from './attachments-media.js';
import { fileCard } from './attachments-cards.js';
import { readPreference, displayGroup, attachmentsZone, filesAttach,
  forbidOpeningFile, wireRepo } from './attachments-composer.js';

export {
  icon, pinIcon, download, videoReader, audioReader, TEXT_MAX, wireMarkdown,
  textReader, zoneVideo, enlargeImage, imageFrame, readPreview, thumbnail, readPdf,
  fileCard, readPreference, displayGroup, attachmentsZone, filesAttach,
  forbidOpeningFile, wireRepo,
};

/**
 * The attachment of a carrier message: the image as a preview (a click enlarges it), the
 * pdf, the archive and the generic file as cards, the video as a thumbnail with a play
 * button; "Download" for all. null without an attachment.
 */
export function attachmentEl(m) {
  const p = m.attachment;
  // Archived, it fits on one line (the file grid of the thread shows it under "Archived").
  if (p && p.archived) {
    return h('div', { class: 'attachment-archived', role: 'note', title: tp('pieces.archived_tip') },
      icon('archive', '14'), h('span', { text: archivedLabel(p) }));
  }
  const kind = rendered(p);
  if (!kind) return null;
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const dl = h('button', { class: 'chip', type: 'button', text: tp('de.download'),
    title: tp('pieces.save_file', { nom: p.name }) });
  dl.addEventListener('click', (ev) => { ev.stopPropagation(); download(m.thread_id, p, status); });
  const readingInfo = detectAttachmentReader(p);
  const openViewer = (ev) => {
    if (ev) ev.stopPropagation();
    openReaderAttachment(m.thread_id, { ...p, auteur: m.author, created_at: m.created_at },
      { telecharger: () => download(m.thread_id, p, status) });
  };
  const readBtn = readingInfo ? h('button', { class: 'chip poser', type: 'button', text: readingInfo.action,
    title: `${readingInfo.action} — ${p.name}`, onclick: openViewer }) : null;
  const footer = h('div', { class: 'attachment-footer' },
    h('span', { class: 'attachment-lib', text: label(p) }), readBtn, dl);
  if (kind === 'video') {
    return h('div', { class: 'piece piece-video' }, zoneVideo(m.thread_id, p), footer, status);
  }
  if (kind === 'audio') {
    // The native bar fits in the card, without a thumbnail first (nothing starts by itself).
    return h('div', { class: 'piece piece-audio' }, audioReader(m.thread_id, p), footer, status);
  }
  if (kind !== 'image' && readingInfo) {
    return h('div', { class: 'piece attachment-reader-host' },
      inlineReaderCard(m.thread_id, { ...p, auteur: m.author, created_at: m.created_at }, {
        telecharger: (st) => download(m.thread_id, p, st || status),
      }),
      status);
  }
  if (kind === 'pdf') {
    const icEl = h('span', { class: 'attachment-ic', 'aria-hidden': 'true', text: 'PDF' });
    return h('div', { class: 'piece piece-pdf' }, icEl, footer, status);
  }
  if (kind === 'archive' || kind === 'fichier') {
    const icEl = h('span', { class: 'attachment-ic', 'aria-hidden': 'true' }, icon(kind, '22'));
    return h('div', { class: `piece piece-pdf piece-${kind}` }, icEl, footer, status);
  }
  if (kind === 'texte') {
    // Text is read in the card, escaped: the name only decides the rendering (Markdown for a
    // .md).
    const zone = h('div', { class: 'piece-texte' });
    textReader(m.thread_id, p).then((el) => clear(zone).appendChild(el));
    return h('div', { class: 'piece attachment-text-host' }, zone, footer, status);
  }
  // The viewer moves from one thread image to the next.
  recordImages(m.thread_id, [{ ...p, message_id: m.id, auteur: m.author, created_at: m.created_at }]);
  return h('div', { class: 'piece piece-image' }, imageFrame(m.thread_id, p), footer, status);
}

// -- one line in the thread ----------------------------------------------------------------

const LINE_ICON = { image: 'image', pdf: 'pdf', archive: 'archive', fichier: 'fichier',
  video: 'video', audio: 'audio', texte: 'texte' };
const OPEN = {
  get image() { return tp('pieces.open_image'); },
  get pdf() { return tp('pieces.read_pdf'); },
  get archive() { return tp('pieces.open_archive'); },
  get fichier() { return tp('de.download'); },
  get video() { return tp('pieces.play_video'); },
  get audio() { return tp('pieces.play_audio'); },
  get texte() { return tp('pieces.read_text'); },
};

/**
 * Opens the attachment of message `m`: an image in the viewer (with "Download"), a PDF page
 * by page (without a preview: downloaded), an archive unfolds its list into `hote` (a second
 * click folds it), a video unfolds its player there, audio likewise, another file is
 * downloaded.
 */
function openAttachment(m, status, hostName, button) {
  const tid = m.thread_id;
  const p = m.attachment;
  const dl = (st) => download(tid, p, st || status);
  const kind = lineKind(p);
  const readingInfo = detectAttachmentReader(p);
  if (kind === 'image') {
    enlargeImage(tid, p, { telecharger: (x) => download(tid, x, status) });
  } else if (kind === 'video' || kind === 'audio' || readingInfo || kind === 'archive' || kind === 'texte') {
    // A player, video, audio, archive or text card unfolds right in place under the line; a
    // second click folds it (and `⤢ Agrandir` opens the full-screen modal if wanted).
    const opened = !hostName.hidden && hostName.dataset.piece === String(p.id);
    for (const b of hostName.parentElement.querySelectorAll('[aria-expanded]')) b.setAttribute('aria-expanded', 'false');
    cutLesMedia(hostName);
    clear(hostName).hidden = opened;
    if (!opened) {
      hostName.dataset.piece = String(p.id);
      if (kind === 'video') {
        hostName.appendChild(videoReader(tid, p, { jouer: true }));
      } else if (kind === 'audio') {
        hostName.appendChild(audioReader(tid, p));
      } else if (readingInfo) {
        hostName.appendChild(inlineReaderCard(tid, { ...p, auteur: m.author, created_at: m.created_at }, {
          telecharger: dl,
        }));
      } else if (kind === 'archive') {
        hostName.appendChild(fileCard(tid, p, { fiche: () => attachmentEl({ ...m, display: 'large' }) }));
      } else {
        hostName.appendChild(h('p', { class: 'faint pfc-text-waiting', role: 'status',
          text: tp('pieces.text_loading') }));
        textReader(tid, p).then((el) => {
          if (hostName.firstChild && hostName.dataset.piece === String(p.id)) clear(hostName).appendChild(el);
        });
      }
      button.setAttribute('aria-expanded', 'true');
    }
  } else {
    dl();
  }
}

/**
 * The reduced thumbnail of a video in an "Inline" line: the same server preview (size `s`),
 * put in place of the kind icon when it arrives; the icon stays without a thumbnail (tool
 * missing, older server), and the click on the button carrying it unfolds the player
 * (`openAttachment`).
 */
function thumbnailMini(tid, p) {
  const ic = icon('video', '15');
  thumbnail(tid, p.id, 's').then((url) => {
    ic.replaceWith(h('img', { class: 'pl-thumb-img', alt: '', src: url }));
  }, () => {});
  return ic;
}

/**
 * The unfolding of a line of several videos: a grid of clickable thumbnails, each opening
 * its player in place; "Close" stops and folds. The thumbnails are the same server ones as
 * in the line (size `s`, the cache goes through).
 */
function videosGrid(tid, ms, hostName, button) {
  const grid = h('div', { class: 'pl-grid', role: 'group', 'aria-label': tp('pieces.msg_videos') });
  ms.forEach((m) => {
    const p = m.attachment;
    const card = h('button', { class: 'pl-gv', type: 'button',
      title: `${OPEN.video} — ${p.name}` },
      thumbnailMini(tid, p), h('span', { class: 'pl-gv-name', text: p.name }));
    card.addEventListener('click', (ev) => {
      ev.stopPropagation();
      cutLesMedia(hostName);
      const close = h('button', { class: 'btn small', type: 'button', text: tp('pieces.close_player'),
        title: tp('pieces.stop_close') });
      close.addEventListener('click', (ev2) => {
        ev2.stopPropagation();
        cutLesMedia(hostName);
        clear(hostName).hidden = true;
        button.setAttribute('aria-expanded', 'false');
      });
      clear(hostName).append(videoReader(tid, p, { jouer: true }), close);
      hostName.hidden = false;
    });
    grid.appendChild(card);
  });
  return grid;
}

/**
 * The attachments of consecutive messages (`ms`, one or more; rules: attachments-pure.js
 * `regrouper`), on one short line: the kind icon, "1 image: capture.png", its size and
 * "Download"; grouped ("3 images: a.png, b.png, c.png"), each name opens alone. An archived
 * attachment keeps its former line.
 */
export function lineEl(ms) {
  const m0 = ms[0];
  if (ms.length === 1 && m0.attachment && m0.attachment.archived) return attachmentEl(m0);
  const tid = m0.thread_id;
  const attachments = ms.map((m) => m.attachment);
  const kinds = new Set(attachments.map(lineKind));
  const kind = kinds.size === 1 ? [...kinds][0] : 'fichier';
  // The viewer moves from one thread image to the next.
  const images = ms.filter((m) => lineKind(m.attachment) === 'image')
    .map((m) => ({ ...m.attachment, message_id: m.id, auteur: m.author, created_at: m.created_at }));
  if (images.length) recordImages(tid, images);
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const hostName = h('div', { class: 'pl-host', hidden: true });
  const wire = (b, m) => {
    const g = lineKind(m.attachment);
    if (g === 'archive' || g === 'video' || g === 'audio' || g === 'texte') {
      b.setAttribute('aria-expanded', 'false');
    }
    b.addEventListener('click', (ev) => { ev.stopPropagation(); openAttachment(m, status, hostName, b); });
    return b;
  };
  const head = h('span', { class: 'pl-head', text: `${lineHead(attachments)} :` });
  let body;
  if (ms.length === 1) {
    const p = attachments[0];
    const dl = h('button', { class: 'pl-dl', type: 'button', title: tp('pieces.download_file', { nom: p.name }), 'aria-label': tp('pieces.download_file', { nom: p.name }) },
      icon('telecharger', '14'));
    dl.addEventListener('click', (ev) => { ev.stopPropagation(); download(tid, p, status); });
    // A lone video shows its server thumbnail in reduced format in the line: the button
    // click unfolds the player, as before; without a thumbnail, the kind icon stays.
    const alone = kind === 'video';
    body = [wire(h('button', { class: 'pl-b', type: 'button', title: `${OPEN[kind]} — ${p.name}` },
      alone ? thumbnailMini(tid, p) : icon(LINE_ICON[kind], '15'), head,
      h('span', { class: 'pl-name', text: p.name }),
      h('span', { class: 'pl-t', text: readableSize(p.size) })), m0), dl];
  } else {
    const names = h('span', { class: 'pl-names' });
    ms.forEach((m, i) => {
      if (i) names.appendChild(document.createTextNode(', '));
      names.appendChild(wire(h('button', { class: 'pl-name-b', type: 'button', text: m.attachment.nom,
        title: `${OPEN[lineKind(m.attachment)]} — ${m.attachment.nom} · ${readableSize(m.attachment.taille)}` }), m));
    });
    // A line of several videos keeps its names, but its head unfolds a grid of thumbnails,
    // since the assistant often sends several videos at once. A name keeps its own action:
    // its player, directly.
    if (ms.length > 1 && kind === 'video' && kinds.size === 1) {
      const bHead = h('button', { class: 'pl-b pl-head-b', type: 'button',
        title: tp('pieces.msg_videos_tip'), 'aria-expanded': 'false' },
        icon(LINE_ICON[kind], '15'), head);
      bHead.addEventListener('click', (ev) => {
        ev.stopPropagation();
        const opened = !hostName.hidden && hostName.dataset.piece === 'grille';
        cutLesMedia(hostName);
        clear(hostName).hidden = opened;
        bHead.setAttribute('aria-expanded', String(!opened));
        if (!opened) {
          hostName.dataset.piece = 'grille';
          hostName.appendChild(videosGrid(tid, ms, hostName, bHead));
        }
      });
      body = [bHead, names];
    } else {
      body = [wire(h('button', { class: 'pl-b pl-head-b', type: 'button', title: `${OPEN[lineKind(attachments[0])]} — ${attachments[0].nom}` },
        icon(LINE_ICON[kind], '15'), head), m0), names];
    }
  }
  return h('div', { class: `attachment-line pl-${kind}`, role: 'group', 'aria-label': lineLabel(attachments) },
    h('div', { class: 'pl-l' }, ...body), status, hostName);
}
