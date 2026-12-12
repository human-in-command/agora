/*
 * Agora v2 — the user's interface, attachments.js:
 * the attachments of a thread: attach from a thread's composer (paste an image, drag a file,
 * "Add a file" button), preview of the image in the carrier message and download.
 * The ZIP archive (Office included) shows as a card with a line icon, and can only be
 * downloaded. Pure rules: attachments-pure.js.
 *
 * Bytes are read through the authenticated API (interface header): an `<img src>` tag would
 * not send it. So the preview goes through a `data:` URL (the page CSP admits `img-src
 * data:`, not `blob:`); the download through an ephemeral `blob:` link, like a document.
 * A click on the image opens it full screen (viewer.js).
 * What the server reads from an attachment (`…/apercu`) and its thumbnails: a PDF as a card
 * (page 1, "Read the PDF" page by page), an archive as a list per folder, an image as an m
 * thumbnail (the original in the viewer). Without a preview: the former sheet.
 * By default, the attachment fits on a clickable line in the thread (`lineEl`); the former
 * preview stays for `affichage: "grand"` (server v67). The human's preference (⋯ menu,
 * `displayGroup`) and the choice of a send (the composer) only show if the server knows
 * it.
 * Any file can be attached; one the server does not recognize (`application/octet-stream`)
 * shows as a "file" card (icon, name, size, "Download"), with no preview requested and
 * nothing opened.
 * A video attachment (MP4, WebM) plays in the thread: thumbnail with a play button, then
 * `<video controls preload="metadata">` inline, nothing starting by itself. The tag does not
 * carry the interface header: its source is the attachment's direct URL with a signed token
 * requested from the API (`videoReader`), and the browser makes its Range requests there.
 * An audio attachment (MP3, M4A, OGG, WAV, FLAC) plays likewise (`audioReader`): a native
 * bar, without a thumbnail first, since it fits in the card.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { api, clear, sendFile, errorBox, h, readFile, svgIcon } from './core.js';
import { t as tr } from './i18n.js';
import { recordImages, openImage } from './viewer.js';
import { detectAttachmentReader } from './readers-pure.js';
import { wireMarkdownReader, inlineReaderCard, openReaderAttachment } from './readers.js';
import { hasPreview, ACCEPT, addHelp, showablePreview, zipTree, previewPath, depositPath,
  tokenPath, attachmentPath, thumbnailPath, brief, isMarkdown, SEEN_FILES,
  fileKind, lineKind, label, archivedLabel, filesLabel, lineLabel, pagesLabel,
  readDisplay, entryMarks,
  fileCount, pasteName, refusalBeforeSend, rendered, zipSummary, readableSize,
  lineHead } from './attachments-pure.js';

const NS = 'http://www.w3.org/2000/svg';
const TRACES = {
  archive: ['M4 1.5h5.5l3 3v10h-8.5z', 'M7.5 2v1.2', 'M8.5 3.2v1.2', 'M7.5 4.4v1.2',
    'M8.5 5.6v1.2', 'M7 7.5h2v2.5h-2z'],
  fichier: ['M4 1.5h5.5l3 3v10h-8.5z', 'M9.5 1.5v3h3'],
  // The icons of the "Documents" panel: text (page and lines), image (frame, sun, relief),
  // PDF (page and fold).
  texte: ['M4 1.5h5.5l3 3v10h-8.5z', 'M9.5 1.5v3h3', 'M6 8h4.5', 'M6 10.5h4.5'],
  // A review deck, made of blocks (two stacked pieces).
  blocs: ['M3.5 2.5h9v4h-9z', 'M3.5 9.5h9v4h-9z'],
  image: ['M2 3h12v10h-12z', 'M2 11l3.5-3.5 3 3 2-2 3.5 3.5', 'M10.5 6.2h.01'],
  pdf: ['M4 1.5h5.5l3 3v10h-8.5z', 'M9.5 1.5v3h3', 'M6 11.5c1-1.5 2-3.5 2-5 0 2 1 3.5 2.5 4.5'],
  // The enlargement of the Documents card header (two opposite corners).
  agrandir: ['M9.5 2h4.5v4.5', 'M14 2l-5.5 5.5', 'M6.5 14h-4.5v-4.5', 'M2 14l5.5-5.5'],
  // The list of an archive, read a PDF, save it.
  dossier: ['M1.5 3.5h4.5l1.5 1.5h7v8h-13z'],
  ouvrir: ['M9 2.5h4.5v4.5', 'M13.5 2.5l-5.5 5.5', 'M12 9.5v4h-9.5v-9.5h4'],
  telecharger: ['M8 2.5v8', 'M4.8 7.3l3.2 3.2 3.2-3.2', 'M2.5 13.5h11'],
  // The video: its frame, and the play triangle.
  video: ['M2 3.5h12v9H2z', 'M6.5 6.1l3.4 1.9-3.4 1.9z'],
  lecture: ['M6 3.8l5.8 4.2L6 12.2z'],
  // The audio: its speaker, and two waves.
  audio: ['M2.5 6.5h2L8 3.8v8.4L4.5 9.5h-2z', 'M10.6 5.7a3.2 3.2 0 0 1 0 4.6',
    'M12.6 3.7a6 6 0 0 1 0 8.6'],
  // Agora's diagonal pushpin.
  epingle: ['M10.2 1.6 14.4 5.8 12.9 6.4 10.6 8.7 10.9 11.6 9.9 12.6 7 9.7 3.1 13.6 2.4 12.9 6.3 9 3.4 6.1 4.4 5.1 7.3 5.4 9.6 3.1Z'],
};
/** A line icon, text color (like secret.js). */
export function icon(kind, size) {
  return svgIcon(TRACES[kind], { viewBox: '0 0 16 16', size, className: 'ic-attachment ic-' + kind, strokeWidth: 1.2 });
}

/**
 * Agora's diagonal pushpin (filled and periwinkle when pinned, discreet outline otherwise;
 * same shape as pinned threads).
 */
export function pinIcon(full, size = 13) {
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', String(size)], ['height', String(size)],
    ['aria-hidden', 'true'], ['class', 'ic-mark ic-epingle']]) svg.setAttribute(k, v);
  const p = document.createElementNS(NS, 'path');
  for (const [k, v] of [['d', TRACES.epingle[0]], ['fill', full ? 'currentColor' : 'none'],
    ['stroke', 'currentColor'], ['stroke-width', '1.3'],
    ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
  svg.appendChild(p);
  return svg;
}

// -- in a message
// ------------------------------------------------------------------------------

// Previews already read, per attachment: the thread redraws without rereading the bytes.
const previews = new Map();

function readDataUrl(blob) {
  return new Promise((ok, ko) => {
    const r = new FileReader();
    r.onload = () => ok(r.result);
    r.onerror = () => ko(r.error);
    r.readAsDataURL(blob);
  });
}

function preview(tid, id) {
  const key = `${tid}/${id}`;
  let p = previews.get(key);
  if (!p) {
    p = readFile(attachmentPath(tid, id)).then(readDataUrl);
    previews.set(key, p);
    p.catch(() => previews.delete(key)); // a failure will be retried
  }
  return p;
}

export async function download(tid, attachment, status) {
  try {
    const blob = await readFile(attachmentPath(tid, attachment.id));
    const url = URL.createObjectURL(blob);
    const a = h('a', { href: url, download: attachment.name });
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  } catch (e) {
    clear(status).appendChild(errorBox(e));
  }
}

// -- video
// ------------------------------------------------------------------------------------

/**
 * The real ratio of loaded content, for the box (`naturalWidth` of an image, `videoWidth` of
 * a video): the box takes it, and thumbnail and player then paint in the same geometry, so
 * the layout does not jump on playing.
 */
function ratioOf(content) {
  const w = content.naturalWidth || content.videoWidth;
  const hgt = content.naturalHeight || content.videoHeight;
  return w > 0 && hgt > 0 ? w / hgt : null;
}

/**
 * An inline `<video controls>` player in the message: nothing starts by itself
 * (`preload="metadata"`, no autoplay; `playsinline` on phones, full screen stays in its
 * controls). The source is the attachment's direct URL with a signed token (a tag does not
 * carry the interface header), and the browser makes its own `Range` requests there: seeking
 * in the video, Safari. The box is bounded (420 px wide, 320 px high), at the real video
 * ratio, content in `contain`. The viewer keeps its images: its gestures (swipe to close,
 * pinch to zoom) and the player's controls would fight.
 */
export function videoReader(tid, p, { jouer: play = false } = {}) {
  const video = h('video', { class: 'pfc-video-el pfc-box-video', controls: true,
    preload: 'metadata', playsinline: true, 'aria-label': tp('pieces.video_aria', { nom: p.name }) });
  video.addEventListener('loadedmetadata', () => {
    const r = ratioOf(video);
    if (r) video.style.aspectRatio = String(r);
  });
  const pendingWait = h('p', { class: 'pfc-video-waiting faint', role: 'status',
    text: tp('pieces.video_loading') });
  api('GET', tokenPath(tid, p.id)).then((r) => {
    if (!r || !r.token) {
      pendingWait.replaceWith(errorBox(new Error(tp('pieces.no_stream_token'))));
      return;
    }
    pendingWait.remove();
    video.src = `${attachmentPath(tid, p.id)}?token=${encodeURIComponent(r.token)}`;
    // Opened by a click on a thumbnail, a deliberate gesture, playback starts; if the
    // browser refuses it, its native controls remain.
    if (play) video.play().catch(() => {});
  }, (e) => pendingWait.replaceWith(errorBox(e)));
  return h('div', { class: 'pfc-video' }, video, pendingWait);
}

/**
 * Stops whatever would still play in `hote` (a player detached from the DOM would keep
 * sounding).
 */
function cutLeVideo(hostName) {
  const v = hostName.querySelector('video');
  if (v) v.pause();
}

// -- audio
// -------------------------------------------------------------------------------------

/**
 * An inline `<audio controls>` player, a native bar: nothing starts by itself
 * (`preload="metadata"`, no autoplay). Like video, its source is the attachment's direct URL
 * with a signed token (`cheminJeton`), since a tag does not carry the interface header, and
 * the browser makes its `Range` requests there to seek in a long recording.
 */
export function audioReader(tid, p) {
  const audio = h('audio', { class: 'pfc-audio-el', controls: true, preload: 'metadata',
    'aria-label': tp('pieces.audio_aria', { nom: p.name }) });
  const pendingWait = h('p', { class: 'pfc-audio-waiting faint', role: 'status',
    text: tp('pieces.audio_loading') });
  api('GET', tokenPath(tid, p.id)).then((r) => {
    if (!r || !r.token) {
      pendingWait.replaceWith(errorBox(new Error(tp('pieces.no_stream_token'))));
      return;
    }
    pendingWait.remove();
    audio.src = `${attachmentPath(tid, p.id)}?token=${encodeURIComponent(r.token)}`;
  }, (e) => pendingWait.replaceWith(errorBox(e)));
  return h('div', { class: 'pfc-audio' }, audio, pendingWait);
}

/** Stops an audio that would still play in `hote`, like `cutLeVideo`. */
function cutLeAudio(hostName) {
  const a = hostName.querySelector('audio');
  if (a) a.pause();
}

/**
 * Whatever would still play in `hote` stops: video and audio alike, since a player detached
 * from the DOM would keep sounding.
 */
function cutLesMedia(hostName) {
  cutLeVideo(hostName);
  cutLeAudio(hostName);
}

// -- text
// --------------------------------------------------------------------------------------

/**
 * What is shown of a text attachment (1 MB at most: beyond it, the rest is downloaded; the
 * attachment can go up to 100 MB).
 */
export const TEXT_MAX = 1024 * 1024;

// The Markdown rendering of a `.md` is that of messages (`renderText`), passed as a
// parameter so as not to create a cyclic import (messages.js already imports attachments.js).
// messages.js wires it at load; without wiring, the reader falls back to the escaped `pre`,
// the safest rendering. `var` and not `let`: the existing graph (noyau -> app -> … ->
// messages) may evaluate messages.js (and hence the wiring) while attachments.js is still being
// evaluated; a `let` would raise the TDZ there.
var renderMarkdown = null;

/**
 * Wires the message Markdown engine for `.md` attachments (no cyclic import: it is
 * messages.js, above, that calls).
 */
export function wireMarkdown(fn) {
  renderMarkdown = typeof fn === 'function' ? fn : null;
  wireMarkdownReader(renderMarkdown);
}

/**
 * A text reader, never HTML: the file is fetched by the authenticated API, then rendered by
 * the DOM: a `.md` goes through the message engine, everything else holds in a `pre` set by
 * `textContent`: no tag from the file is interpreted. The name does not decide the TYPE (the
 * server read it from the bytes): it chooses a rendering, and both are escaped the same.
 */
export async function textReader(tid, p) {
  const hostName = h('div', { class: 'pfc-text' });
  const pendingWait = h('p', { class: 'pfc-text-waiting faint', role: 'status',
    text: tp('pieces.text_loading') });
  hostName.append(pendingWait);
  let blob;
  try {
    blob = await readFile(attachmentPath(tid, p.id));
  } catch (e) {
    pendingWait.replaceWith(errorBox(e));
    return hostName;
  }
  const integer = await blob.text();
  const shows = integer.slice(0, TEXT_MAX);
  clear(hostName);
  if (isMarkdown(p.name) && renderMarkdown) {
    hostName.append(...renderMarkdown(shows));
  } else {
    hostName.appendChild(h('pre', { class: 'pfc-text-pre' },
      h('code', { text: shows.endsWith('\n') ? shows.slice(0, -1) : shows })));
  }
  if (integer.length > TEXT_MAX) {
    hostName.appendChild(h('p', { class: 'pfc-trunc', role: 'note',
      text: tp('pieces.text_truncated', { montre: readableSize(TEXT_MAX), total: readableSize(p.size || integer.length) }) }));
  }
  return hostName;
}

/**
 * Paints the background of a video thumbnail: the image the server derives (ffmpeg, a frame
 * around 1 s, computed once); without it (tool missing, older server), the first image via
 * the tag itself (`preload="metadata"`, `#t=0.1` fragment). `boite` receives the real ratio
 * as soon as known.
 */
async function paintThumbnail(tid, p, background, box) {
  const putDown = (content) => {
    const r = ratioOf(content);
    if (r) box.style.aspectRatio = String(r);
  };
  try {
    const img = h('img', { class: 'pfc-thumb-img', alt: '' });
    img.addEventListener('load', () => putDown(img));
    img.src = await thumbnail(tid, p.id, 'm');
    background.replaceWith(img);
    return;
  } catch (e) { /* no server thumbnail: the first image, below */ }
  try {
    const r = await api('GET', tokenPath(tid, p.id));
    if (!r || !r.token) return;
    const v = h('video', { class: 'pfc-thumb-img', muted: true, preload: 'metadata',
      playsinline: true, tabindex: '-1', 'aria-hidden': 'true',
      src: `${attachmentPath(tid, p.id)}?token=${encodeURIComponent(r.token)}#t=0.1` });
    v.addEventListener('loadedmetadata', () => putDown(v));
    background.replaceWith(v);
  } catch (e2) { /* the frame with the play button is enough */ }
}

/**
 * The video area of an attachment: first a thumbnail with a play button; on click, the
 * player takes its place, "Close" brings it back. Thumbnail and player start from the same
 * bounded box at the real ratio (16:9 meanwhile, the true one from the first image): no
 * layout jump. The file grid of a thread (documents-screen.js) also places it, full card.
 */
export function zoneVideo(tid, p) {
  const zone = h('div', { class: 'pfc-zone-video' });
  const thumbnail = () => {
    const background = h('span', { class: 'pfc-thumb-background', 'aria-hidden': 'true' });
    const b = h('button', { class: 'pfc-thumb pfc-box-video', type: 'button',
      'aria-label': tp('pieces.play_video_aria', { nom: p.name }), title: tp('pieces.play_video') },
    background, h('span', { class: 'pfc-reading', 'aria-hidden': 'true' }, icon('lecture', '22')));
    paintThumbnail(tid, p, background, b);
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const reader = videoReader(tid, p, { jouer: true });
      const close = h('button', { class: 'btn small', type: 'button', text: tp('pieces.close_player'),
        title: tp('pieces.stop_close_video') });
      close.addEventListener('click', (ev2) => {
        ev2.stopPropagation();
        cutLeVideo(reader);
        clear(zone).appendChild(thumbnail());
      });
      clear(zone).append(reader, close);
    });
    return b;
  };
  zone.appendChild(thumbnail());
  return zone;
}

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

// -- the human's default display (server v67) -------------------------------------------

const DISPLAY_PATH = '/api/v3/ui/me/display';
const DISPLAY_CHOICE = [['inline', 'pieces.disp_inline'], ['large', 'pieces.disp_large']];
let preference = null;    // the read: Promise<'ligne' | 'grand' | null>
let knownPref = null;    // its value once come; null: server without v67 (or not read yet)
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
  addEventListener('agora:navigation', () => { if (g.hidden) readPreference(); });
  readPreference();
  return g;
}

/**
 * Opens image `p` of thread `tid` full screen; `opts`: those of `openImage` (only the
 * images of a document).
 */
export function enlargeImage(tid, p, opts) {
  openImage(tid, p, preview, opts);
}

/**
 * The image of an attachment as a preview (a click opens it full screen); used by the
 * carrier message (the "Documents" panel opens the viewer from its line). `visio()`: the
 * viewer options, read at click (a review deck puts its images there).
 */
export function imageFrame(tid, p, { visio: video, taille: size } = {}) {
  const img = h('img', { class: 'piece-img', alt: p.name, title: tp('pieces.enlarge') });
  const frame = h('button', { class: 'attachment-frame', type: 'button',
    'aria-label': tp('pieces.enlarge_aria', { nom: p.name }) }, img);
  frame.addEventListener('click', () => enlargeImage(tid, p, video ? video() : undefined));
  // The thumbnail `taille` first (the original stays for the viewer); without it (older
  // server, refusal), the original
  (size ? thumbnail(tid, p.id, size).catch(() => preview(tid, p.id)) : preview(tid, p.id))
    .then((url) => { img.src = url; })
    .catch((e) => { frame.replaceWith(h('div', { class: 'piece-manque' }, errorBox(e))); });
  return frame;
}

// -- previews of an attachment -------------------------------------------------------------

// What the server reads from each attachment, and its thumbnails as `data:` URLs: the screen
// redraws without rereading.
const read = new Map();
const thumbnails = new Map();

/**
 * The attachment preview (`GET …/apercu`), or null: a server that cannot, a refused
 * attachment. A missing network will be retried.
 */
export function readPreview(tid, id) {
  const key = `${tid}/${id}`;
  let p = read.get(key);
  if (!p) {
    p = api('GET', previewPath(tid, id)).catch((e) => {
      if (!e || !e.status) read.delete(key);
      return null;
    });
    read.set(key, p);
  }
  return p;
}

/** The thumbnail (s, m, l; page `page` of a PDF) as a `data:` URL. */
export function thumbnail(tid, id, size, page = 1) {
  const key = `${tid}/${id}/${size}/${page}`;
  let p = thumbnails.get(key);
  if (!p) {
    p = readFile(thumbnailPath(tid, id, size, page)).then(readDataUrl);
    thumbnails.set(key, p);
    p.catch(() => thumbnails.delete(key));
  }
  return p;
}

/**
 * The pages of a PDF in the viewer, as `l` thumbnails; `telecharger()`: its "Download"
 * button, which saves the PDF.
 */
export function readPdf(tid, p, pages, since = 1, { telecharger: dl } = {}) {
  void pages; void since;
  openReaderAttachment(tid, p, { telecharger: dl ? () => dl() : () => download(tid, p, h('div')) });
}

function downloadButton(tid, p, status) {
  const b = h('button', { class: 'btn small pfc-b', type: 'button', title: tp('pieces.save_file', { nom: p.name }) },
    icon('telecharger', '14'), h('span', { text: tp('de.download') }));
  b.addEventListener('click', (ev) => { ev.stopPropagation(); download(tid, p, status); });
  return b;
}

/**
 * A PDF: its page 1 as a thumbnail, its number of pages, "Read the PDF" (its pages as images
 * in the viewer) and "Download".
 */
function pdfCard(tid, p, a, { num, legende: caption }) {
  const n = a.pdf.pages;
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const img = h('img', { class: 'pfc-img', alt: '' });
  const thumb = h('button', { class: 'pfc-thumb', type: 'button', 'aria-label': tp('pieces.read_pdf_aria', { nom: p.name, pages: pagesLabel(n) }), title: tp('pieces.read_pdf') },
    h('span', { class: 'pfc-thumb-ic', 'aria-hidden': 'true', text: 'PDF' }), img);
  thumbnail(tid, p.id, 'm').then((u) => { img.src = u; thumb.classList.add('pret'); }, () => {});
  const read = h('button', { class: 'btn small pfc-b', type: 'button' }, icon('ouvrir', '14'), h('span', { text: tp('pieces.read_pdf') }));
  for (const x of [thumb, read]) x.addEventListener('click', (ev) => { ev.stopPropagation(); readPdf(tid, p, n); });
  return h('div', { class: 'pfc pfc-pdf' }, thumb,
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: 'PDF' }), h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [pagesLabel(n), readableSize(p.size), num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, read, downloadButton(tid, p, status)), status));
}

/** A line of an archive list. */
function zipLine(f, cls = '') {
  const m = entryMarks(f);
  return h('li', { class: `pfc-f${cls}${m.length ? ' alerte' : ''}`, title: f.nom },
    icon('fichier', '13'), h('span', { class: 'n', text: f.nom }),
    m.length ? h('span', { class: 'pfc-mark', text: m.join(' · ') }) : null,
    h('span', { class: 't', text: readableSize(f.taille) }));
}

/** The files of a folder: the first ones, then "… N others" which unfolds. */
function zipFiles(files) {
  const ul = h('ul', { class: 'pfc-fs' });
  ul.append(...files.slice(0, SEEN_FILES).map((f) => zipLine(f)));
  const remainder = files.length - SEEN_FILES;
  if (remainder > 1) {
    const more = h('button', { class: 'pfc-more', type: 'button', text: tp('pieces.zip_others', { n: remainder }) });
    more.addEventListener('click', (ev) => {
      ev.stopPropagation();
      more.parentElement.replaceWith(...files.slice(SEEN_FILES).map((f) => zipLine(f)));
    });
    ul.appendChild(h('li', { class: 'pfc-f' }, more));
  } else if (remainder === 1) ul.appendChild(zipLine(files[SEEN_FILES]));
  return ul;
}

/**
 * An archive: the number of its files, their list per folder (foldable when long;
 * "truncated" when the server cut it), encrypted and suspicious paths flagged, and
 * "Download".
 */
function zipCard(tid, p, a, { num, legende: caption }) {
  const z = a.zip;
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const { dossiers: folders, racine: root } = zipTree(z.list);
  const total = fileCount(z);
  const long = total > SEEN_FILES + 2;
  const tree = h('div', { class: 'pfc-tree' });
  folders.forEach((d, i) => {
    const det = h('details', { class: 'pfc-d', open: !long || i === 0 },
      h('summary', {}, icon('dossier', '13'), h('span', { class: 'n', text: d.nom }), h('span', { class: 't', text: filesLabel(d.n) })),
      zipFiles(d.fichiers));
    det.addEventListener('click', (ev) => ev.stopPropagation());
    tree.appendChild(det);
  });
  if (root.length) tree.appendChild(zipFiles(root));
  if (z.truncated) {
    tree.appendChild(h('p', { class: 'pfc-trunc', text: tp('pieces.zip_truncated', { n: z.entries }) }));
  }
  const explore = h('button', { class: 'btn small primary pfc-b', type: 'button',
    onclick: (ev) => { ev.stopPropagation(); openReaderAttachment(tid, p, { telecharger: () => download(tid, p, status) }); } },
    icon('ouvrir', '14'), h('span', { text: tp('pieces.browse_archive') }));
  return h('div', { class: 'pfc pfc-zip' },
    h('span', { class: 'pfc-ic', 'aria-hidden': 'true' }, icon('archive', '22')),
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: 'ZIP' }), h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [zipSummary(z, p.size), num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, explore, downloadButton(tid, p, status)), status),
    total || root.length || folders.length ? tree : null);
}

/**
 * A generic file (neither image, PDF nor archive): its icon, name, size, "Download"; no
 * preview requested.
 */
function genericCard(tid, p, { num, legende: caption }) {
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const readingInfo = detectAttachmentReader(p);
  const read = readingInfo ? h('button', { class: 'btn small primary pfc-b', type: 'button',
    onclick: (ev) => { ev.stopPropagation(); openReaderAttachment(tid, p, { telecharger: () => download(tid, p, status) }); } },
    icon('ouvrir', '14'), h('span', { text: readingInfo.action })) : null;
  return h('div', { class: 'pfc pfc-gen' },
    h('span', { class: 'pfc-ic', 'aria-hidden': 'true' }, icon('fichier', '22')),
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: readingInfo ? readingInfo.etiquette : tp('pieces.badge_file') }), h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [readableSize(p.size || 0), num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, read, downloadButton(tid, p, status)), status));
}

/**
 * A video: its thumbnail (the server's, a frame around 1 s) with a play button; the player
 * takes its place on click, `preload="metadata"`, nothing starts by itself; "Download".
 */
function videoCard(tid, p, { num, legende: caption }) {
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  return h('div', { class: 'pfc pfc-video' },
    zoneVideo(tid, p),
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: tp('pieces.badge_video') }),
        h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [brief(p.type), readableSize(p.size || 0),
        num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, downloadButton(tid, p, status)), status));
}

/**
 * Audio: its native bar right in the card (nothing starts by itself) and "Download". No
 * preview requested: the server derives nothing.
 */
function audioCard(tid, p, { num, legende: caption }) {
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  return h('div', { class: 'pfc pfc-audio' },
    audioReader(tid, p),
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: tp('pieces.badge_audio') }),
        h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [brief(p.type), readableSize(p.size || 0),
        num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, downloadButton(tid, p, status)), status));
}

/**
 * Text: read in the card, escaped (a `.md` goes through the message engine, wired by
 * messages.js). No preview requested: the server derives nothing.
 */
function textCard(tid, p, { num, legende: caption }) {
  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const readingInfo = detectAttachmentReader(p);
  const openLarge = readingInfo ? h('button', { class: 'btn small pfc-b', type: 'button',
    onclick: (ev) => { ev.stopPropagation(); openReaderAttachment(tid, p, { telecharger: () => download(tid, p, status) }); } },
    icon('ouvrir', '14'), h('span', { text: readingInfo.action })) : null;
  const zone = h('div', { class: 'pfc-text' });
  textReader(tid, p).then((el) => clear(zone).appendChild(el));
  return h('div', { class: 'pfc pfc-texte-carte' },
    zone,
    h('div', { class: 'pfc-c' },
      h('div', { class: 'pfc-t' }, h('span', { class: 'pfc-type', text: readingInfo ? readingInfo.etiquette : tp('pieces.badge_text') }),
        h('b', { class: 'pfc-name', text: p.name, title: p.name })),
      h('div', { class: 'pfc-m', text: [isMarkdown(p.name) ? 'Markdown' : null,
        readableSize(p.size || 0), num ? `#${num}` : null].filter(Boolean).join(' · ') }),
      caption ? h('p', { class: 'pfc-leg', text: caption }) : null,
      h('div', { class: 'pfc-a' }, openLarge, downloadButton(tid, p, status)), status));
}

/**
 * A PDF, an archive or a video as a preview card. `fiche()`: what shows while waiting and,
 * without a preview (older server, "unavailable", Office), in its place. `num`: the block
 * number; `legende`: its own, in the card. A generic file has its card right away, without a
 * preview requested.
 */
export function fileCard(tid, p, { fiche: sheet, num, legende: caption } = {}) {
  void sheet;
  if (rendered(p) === 'video') return videoCard(tid, p, { num, legende: caption });
  if (rendered(p) === 'audio') return audioCard(tid, p, { num, legende: caption });
  const info = detectAttachmentReader(p);
  if (info) {
    return inlineReaderCard(tid, p, {
      num,
      legende: caption,
      telecharger: (st) => download(tid, p, st || h('div')),
    });
  }
  if (rendered(p) === 'texte') return textCard(tid, p, { num, legende: caption });
  if (!hasPreview(p)) return genericCard(tid, p, { num, legende: caption });
  const hostName = h('div', { class: 'pfc-hote' }, sheet ? sheet() : null);
  readPreview(tid, p.id).then((a) => {
    if (!showablePreview(a) || !(a.pdf || a.zip)) return;
    clear(hostName).appendChild((a.pdf ? pdfCard : zipCard)(tid, p, a, { num, legende: caption }));
  });
  return hostName;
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
    if (!hostName.contains(ev.relatedTarget)) hide();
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
