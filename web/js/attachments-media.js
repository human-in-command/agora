/*
 * Odea v2 — the user's interface, attachments-media.js:
 * line icons, pushpin icon, authenticated byte/thumbnail caches, download helper, inline
 * video/audio/text readers, Markdown reader wiring, and image viewer/frame helpers shared
 * across the attachment modules (`attachments.js`, `attachments-cards.js`,
 * `attachments-composer.js`).
 *
 * Leaf module: never imports `attachments.js`, `attachments-cards.js` or
 * `attachments-composer.js`.
 */

import { tp } from './i18n-pure.js';
import { api, clear, errorBox, h, readFile, svgIcon } from './core.js';
import { openImage } from './viewer.js';
import { wireMarkdownReader, openReaderAttachment } from './readers.js';
import { previewPath, tokenPath, attachmentPath, thumbnailPath, isMarkdown,
  readableSize } from './attachments-pure.js';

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
  // Odea's diagonal pushpin.
  epingle: ['M10.2 1.6 14.4 5.8 12.9 6.4 10.6 8.7 10.9 11.6 9.9 12.6 7 9.7 3.1 13.6 2.4 12.9 6.3 9 3.4 6.1 4.4 5.1 7.3 5.4 9.6 3.1Z'],
};

/** A line icon, text color (like secret.js). */
export function icon(kind, size) {
  return svgIcon(TRACES[kind], { viewBox: '0 0 16 16', size, className: 'ic-attachment ic-' + kind, strokeWidth: 1.2 });
}

/**
 * Odea's diagonal pushpin (filled and periwinkle when pinned, discreet outline otherwise;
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

// -- bytes, previews and download ----------------------------------------------------------

// Previews already read, per attachment: the thread redraws without rereading the bytes.
const previews = new Map();
// What the server reads from each attachment, and its thumbnails as `data:` URLs: the screen
// redraws without rereading.
const read = new Map();
const thumbnails = new Map();

export function readDataUrl(blob) {
  return new Promise((ok, ko) => {
    const r = new FileReader();
    r.onload = () => ok(r.result);
    r.onerror = () => ko(r.error);
    r.readAsDataURL(blob);
  });
}

export function preview(tid, id) {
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
 * @param {number | string} tid
 * @param {Record<string, any>} p
 * @param {{ visio?: () => Record<string, any>, taille?: string }} [opts]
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
 * @param {number | string} tid
 * @param {Record<string, any>} p
 * @param {number} [pages]
 * @param {number} [since]
 * @param {{ telecharger?: () => void }} [opts]
 */
export function readPdf(tid, p, pages, since = 1, { telecharger: dl } = {}) {
  void pages; void since;
  openReaderAttachment(tid, p, { telecharger: dl ? () => dl() : () => download(tid, p, h('div')) });
}

// -- video ---------------------------------------------------------------------------------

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
export function cutLeVideo(hostName) {
  const v = hostName.querySelector('video');
  if (v) v.pause();
}

// -- audio ---------------------------------------------------------------------------------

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
export function cutLeAudio(hostName) {
  const a = hostName.querySelector('audio');
  if (a) a.pause();
}

/**
 * Whatever would still play in `hote` stops: video and audio alike, since a player detached
 * from the DOM would keep sounding.
 */
export function cutLesMedia(hostName) {
  cutLeVideo(hostName);
  cutLeAudio(hostName);
}

// -- text ----------------------------------------------------------------------------------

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
