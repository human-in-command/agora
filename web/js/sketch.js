/*
 * Agora v2 — the user's interface, sketch.js:
 * Quick sketch board built into a thread's composer: toolbar, pointer interactions,
 * undo/redo, floating text labels, and two-layer PNG export with `iTXt agora:croquis`
 * metadata. Canvas 2D drawing primitives live in `sketch-render.js`.
 */

import { currentAppLanguage, tn, tp } from './i18n-pure.js';
import { h } from './core.js';
import { t as tr } from './i18n.js';
import {
  containedInBox, toneColor, extractPngChunk, injectPngChunk,
  smoothPoints, sketchName, normalizeScene, DEFAULT_CANVAS, TONES,
  STROKE_WIDTHS, touchObject,
} from './sketch-pure.js';
import {
  cloneObjects, drawBackgroundGrid, drawImageContain, drawObject, loadImageBlob,
} from './sketch-render.js';

const loc = (fr, en) => (currentAppLanguage() === 'en' ? en : fr);

const WIDTH = DEFAULT_CANVAS[0];
const HEIGHT = DEFAULT_CANVAS[1];
const EXPORT_SCALE = 2;

// Keeps the background image of a pending sketch in memory while the tab lives.
const backgroundsByFile = new WeakMap();

const TOOLS = [
  { id: 'crayon', get label() { return tp('crq.tool_pen'); }, touche: '1', get aide() { return tp('crq.tool_pen_tip'); } },
  { id: 'boite', get label() { return tp('crq.tool_box'); }, touche: '2', get aide() { return tp('crq.tool_box_tip'); } },
  { id: 'ellipse', get label() { return loc('◯ Ellipse', '◯ Ellipse'); }, touche: '6', get aide() { return loc('Tracer un cercle ou une ellipse (double-clic pour écrire)', 'Draw a circle or ellipse (double-click inside to label)'); } },
  { id: 'ligne', get label() { return loc('╱ Ligne', '╱ Line'); }, touche: '7', get aide() { return loc('Tracer une ligne droite', 'Draw a straight line'); } },
  { id: 'fleche', get label() { return tp('crq.tool_arrow'); }, touche: '3', get aide() { return tp('crq.tool_arrow_tip'); } },
  { id: 'surligneur', get label() { return loc('🖍 Surligneur', '🖍 Highlighter'); }, touche: '8', get aide() { return loc('Surligner une zone à main levée', 'Highlight an area freehand'); } },
  { id: 'texte', get label() { return tp('crq.tool_text'); }, touche: '4', get aide() { return tp('crq.tool_text_tip'); } },
  { id: 'gomme', get label() { return tp('crq.tool_eraser'); }, touche: '5', get aide() { return tp('crq.tool_eraser_tip'); } },
];

export function sketchZone({ pieces: attachments, focusTexte: textFocus }) {
  let tool = 'crayon';
  let tone = 'blanc';
  let strokeWidth = 'm';
  let dashed = false;
  let objectList = [];
  let undoStack = [];
  let redoStack = [];
  let inProgress = null;
  let idxHovered = -1;
  let imgBackground = null; // { img, dataUrl } | null
  let editionTarget = null; // existing entry of attachmentsZone when retouching
  let enlarged = false;

  const canvas = h('canvas', {
    class: 'sk-canvas',
    width: String(WIDTH * EXPORT_SCALE),
    height: String(HEIGHT * EXPORT_SCALE),
    'aria-label': tp('crq.canvas_aria'),
  });
  const ctx = canvas.getContext('2d');

  // Light floating field for the Text tool or the double-click in a Frame.
  const floatingInput = h('input', {
    type: 'text',
    class: 'sk-input-txt',
    maxlength: '80',
    placeholder: tp('crq.text_ph'),
    hidden: true,
  });
  let textValidation = null;

  const validateInputFloating = (cancel = false) => {
    if (floatingInput.hidden) return;
    const fn = textValidation;
    textValidation = null;
    const val = floatingInput.value.trim();
    floatingInput.hidden = true;
    floatingInput.value = '';
    if (!cancel && fn) fn(val);
    paint();
  };

  floatingInput.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); ev.stopPropagation(); validateInputFloating(false); }
    if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); validateInputFloating(true); }
  });
  floatingInput.addEventListener('blur', () => validateInputFloating(false));

  const openInputFloating = (lx, ly, initialValue, center, cb) => {
    validateInputFloating(false);
    const rect = canvas.getBoundingClientRect();
    const rx = rect.width ? (lx / WIDTH) * rect.width : lx;
    const ry = rect.height ? (ly / HEIGHT) * rect.height : ly;
    floatingInput.style.left = `${Math.max(8, Math.min((rect.width || WIDTH) - 150, center ? rx - 80 : rx))}px`;
    floatingInput.style.top = `${Math.max(8, Math.min((rect.height || HEIGHT) - 34, ry - 15))}px`;
    floatingInput.value = initialValue || '';
    textValidation = cb;
    floatingInput.hidden = false;
    requestAnimationFrame(() => { floatingInput.focus(); floatingInput.select(); });
  };

  const pushUndo = () => {
    undoStack.push(cloneObjects(objectList));
    if (undoStack.length > 40) undoStack.shift();
    redoStack = [];
  };

  const counterEl = h('span', { class: 'crq-compteur' });
  const btnUndo = h('button', { class: 'sk-tool', type: 'button', text: tp('crq.undo'), title: tp('crq.undo_tip') });
  const btnRedo = h('button', { class: 'sk-tool', type: 'button', text: loc('↷ Rétablir', '↷ Redo'), title: loc('Rétablir le geste annulé (Ctrl + Y)', 'Redo undone stroke (Ctrl + Y)') });
  const clearBtn = h('button', { class: 'sk-tool', type: 'button', text: tp('crq.clear'), title: tp('crq.clear_tip') });
  const backgroundInput = h('input', { type: 'file', accept: 'image/*', hidden: true });
  const backgroundBtn = h('button', { class: 'sk-tool', type: 'button', text: tp('crq.bg'), title: tp('crq.bg_tip') });
  const sizeBtn = h('button', { class: 'sk-tool crq-taille', type: 'button', text: tp('lect.enlarge'), title: tp('crq.size_tip') });
  const joinBtn = h('button', { class: 'btn primary sk-join', type: 'button', text: tp('crq.attach'), title: tp('crq.attach_tip') });
  const closeBtn = h('button', { class: 'sk-close', type: 'button', text: '×', 'aria-label': tp('crq.close_aria'), title: tp('visio.close_esc') });

  const toolsButtons = new Map();
  const toolsBar = TOOLS.map((o) => {
    const b = h('button', {
      class: 'sk-tool' + (o.id === tool ? ' actif' : ''),
      type: 'button', text: o.label, title: o.aide,
      onclick: () => chooseTool(o.id),
    });
    toolsButtons.set(o.id, b);
    return b;
  });

  const tonesButtons = new Map();
  const tonesBar = TONES.map((t) => {
    const b = h('button', {
      class: `sk-pill crq-ton-${t.id}` + (t.id === tone ? ' actif' : ''),
      type: 'button', 'aria-label': t.label, title: t.label,
      dataset: { tone: t.id },
      onclick: () => chooseTone(t.id),
    });
    // Set the exact fixed hex color inline so swatches never shift across UI themes.
    b.style.backgroundColor = t.css;
    tonesButtons.set(t.id, b);
    return b;
  });

  const customColorInput = h('input', {
    type: 'color',
    class: 'sk-color-input',
    value: toneColor(tone),
    'aria-label': loc('Couleur personnalisée', 'Custom color'),
    title: loc('Choisir une couleur libre', 'Pick a custom color'),
  });
  customColorInput.addEventListener('input', () => {
    chooseTone(customColorInput.value);
  });

  const widthsButtons = new Map();
  const widthsBar = STROKE_WIDTHS.map((w) => {
    const dot = h('span', { class: `sk-width-dot sk-width-${w.id}`, 'aria-hidden': 'true' });
    const b = h('button', {
      class: 'sk-tool sk-width-btn' + (w.id === strokeWidth ? ' actif' : ''),
      type: 'button', 'aria-label': w.label, title: w.label,
      onclick: () => chooseStrokeWidth(w.id),
    }, dot);
    widthsButtons.set(w.id, b);
    return b;
  });

  const dashBtn = h('button', {
    class: 'sk-tool sk-dash-btn',
    type: 'button',
    text: '┄',
    'aria-pressed': 'false',
    'aria-label': loc('Trait en pointillés', 'Dashed stroke'),
    title: loc('Basculer trait continu / pointillés', 'Toggle solid / dashed stroke'),
    onclick: () => toggleDashed(),
  });

  function chooseTool(id) {
    validateInputFloating(false);
    tool = id;
    idxHovered = -1;
    for (const [k, b] of toolsButtons) b.classList.toggle('actif', k === id);
    canvas.dataset.outil = id;
    paint();
  }

  function chooseTone(id) {
    tone = id;
    const isPreset = tonesButtons.has(id);
    for (const [k, b] of tonesButtons) b.classList.toggle('actif', k === id);
    customColorInput.classList.toggle('actif', !isPreset);
    customColorInput.value = toneColor(id);
  }

  function chooseStrokeWidth(id) {
    strokeWidth = id;
    for (const [k, b] of widthsButtons) b.classList.toggle('actif', k === id);
  }

  function toggleDashed(on) {
    dashed = typeof on === 'boolean' ? on : !dashed;
    dashBtn.classList.toggle('actif', dashed);
    dashBtn.setAttribute('aria-pressed', String(dashed));
  }

  function updateStateBar() {
    btnUndo.disabled = !undoStack.length;
    btnRedo.disabled = !redoStack.length;
    clearBtn.disabled = !objectList.length && !imgBackground;
    backgroundBtn.textContent = imgBackground ? tp('crq.bg_remove') : tp('crq.bg');
    const n = objectList.length;
    counterEl.textContent = n
      ? (imgBackground ? tn('crq.items_on_img', n) : tn('crq.items', n))
      : (imgBackground ? tp('crq.bg_ready') : tp('crq.empty_hint'));
  }

  function paint() {
    ctx.save();
    ctx.scale(EXPORT_SCALE, EXPORT_SCALE);
    drawBackgroundGrid(ctx, WIDTH, HEIGHT);
    if (imgBackground && imgBackground.img) {
      drawImageContain(ctx, imgBackground.img, WIDTH, HEIGHT);
    }
    for (let i = 0; i < objectList.length; i += 1) {
      drawObject(ctx, objectList[i], tool === 'gomme' && i === idxHovered);
    }
    if (inProgress) drawObject(ctx, inProgress, false);
    ctx.restore();
    updateStateBar();
  }

  function canvasCoords(ev) {
    const r = canvas.getBoundingClientRect();
    const sx = r.width > 0 ? WIDTH / r.width : 1;
    const sy = r.height > 0 ? HEIGHT / r.height : 1;
    return [
      Math.max(0, Math.min(WIDTH, (ev.clientX - r.left) * sx)),
      Math.max(0, Math.min(HEIGHT, (ev.clientY - r.top) * sy)),
    ];
  }

  function rubOutPoint(px, py, alreadyPushed) {
    for (let i = objectList.length - 1; i >= 0; i -= 1) {
      if (touchObject(objectList[i], px, py, 11)) {
        if (!alreadyPushed) pushUndo();
        objectList.splice(i, 1);
        idxHovered = -1;
        paint();
        return true;
      }
    }
    return alreadyPushed;
  }

  let pushEraser = false;
  let departure = null;

  canvas.addEventListener('pointerdown', (ev) => {
    if (ev.button !== 0) return;
    const [x, y] = canvasCoords(ev);
    const currentStyle = () => ({
      ...(strokeWidth !== 'm' ? { ep: strokeWidth } : {}),
      ...(dashed ? { pointille: true } : {}),
    });
    if (tool === 'texte') {
      ev.preventDefault();
      openInputFloating(x, y, '', false, (txt) => {
        if (!txt) return;
        pushUndo();
        objectList.push({ t: 'texte', ton: tone, x, y, texte: txt, ...currentStyle() });
      });
      return;
    }
    validateInputFloating(false);
    ev.preventDefault();
    try { canvas.setPointerCapture(ev.pointerId); } catch (e) { /* test/old browser */ }
    departure = [x, y];
    if (tool === 'gomme') {
      pushEraser = rubOutPoint(x, y, false);
      return;
    }
    if (tool === 'crayon') {
      inProgress = { t: 'trait', ton: tone, pts: [[x, y]], ...currentStyle() };
    } else if (tool === 'surligneur') {
      inProgress = { t: 'surligneur', ton: tone, pts: [[x, y]], ...(strokeWidth !== 'm' ? { ep: strokeWidth } : {}) };
    } else if (tool === 'boite') {
      inProgress = { t: 'boite', ton: tone, x, y, w: 0, h: 0, ...currentStyle() };
    } else if (tool === 'ellipse') {
      inProgress = { t: 'ellipse', ton: tone, x, y, w: 0, h: 0, ...currentStyle() };
    } else if (tool === 'ligne') {
      inProgress = { t: 'ligne', ton: tone, x1: x, y1: y, x2: x, y2: y, ...currentStyle() };
    } else if (tool === 'fleche') {
      inProgress = { t: 'fleche', ton: tone, x1: x, y1: y, x2: x, y2: y, ...currentStyle() };
    }
    paint();
  });

  canvas.addEventListener('pointermove', (ev) => {
    const [x, y] = canvasCoords(ev);
    if (tool === 'gomme' && !departure) {
      let idx = -1;
      for (let i = objectList.length - 1; i >= 0; i -= 1) {
        if (touchObject(objectList[i], x, y, 11)) { idx = i; break; }
      }
      if (idx !== idxHovered) { idxHovered = idx; paint(); }
      return;
    }
    if (!departure) return;
    if (tool === 'gomme') {
      pushEraser = rubOutPoint(x, y, pushEraser);
      return;
    }
    if (!inProgress) return;
    if (inProgress.t === 'trait' || inProgress.t === 'surligneur') {
      inProgress.pts.push([x, y]);
    } else if (inProgress.t === 'boite' || inProgress.t === 'ellipse') {
      inProgress.x = Math.min(departure[0], x);
      inProgress.y = Math.min(departure[1], y);
      inProgress.w = Math.abs(x - departure[0]);
      inProgress.h = Math.abs(y - departure[1]);
    } else if (inProgress.t === 'fleche' || inProgress.t === 'ligne') {
      inProgress.x2 = x;
      inProgress.y2 = y;
    }
    paint();
  });

  const finishAction = () => {
    departure = null;
    pushEraser = false;
    if (!inProgress) return;
    const obj = inProgress;
    inProgress = null;
    if (obj.t === 'trait' || obj.t === 'surligneur') {
      obj.pts = smoothPoints(obj.pts);
      pushUndo();
      objectList.push(obj);
    } else if ((obj.t === 'boite' || obj.t === 'ellipse') && obj.w >= 8 && obj.h >= 8) {
      pushUndo();
      objectList.push(obj);
    } else if ((obj.t === 'fleche' || obj.t === 'ligne') && Math.hypot(obj.x2 - obj.x1, obj.y2 - obj.y1) >= 8) {
      pushUndo();
      objectList.push(obj);
    }
    paint();
  };

  canvas.addEventListener('pointerup', finishAction);
  canvas.addEventListener('pointercancel', finishAction);
  canvas.addEventListener('pointerleave', () => {
    if (idxHovered !== -1) { idxHovered = -1; paint(); }
  });

  // Double-click in a frame (or on an existing text): edits its label.
  canvas.addEventListener('dblclick', (ev) => {
    const [x, y] = canvasCoords(ev);
    for (let i = objectList.length - 1; i >= 0; i -= 1) {
      const o = objectList[i];
      if (containedInBox(o, x, y)) {
        ev.preventDefault();
        openInputFloating(o.x + o.w / 2, o.y + o.h / 2, o.texte || '', true, (txt) => {
          if (txt === (o.texte || '')) return;
          pushUndo();
          o.texte = txt || undefined;
        });
        return;
      }
      if (o.t === 'texte' && touchObject(o, x, y, 10)) {
        ev.preventDefault();
        openInputFloating(o.x, o.y, o.texte || '', false, (txt) => {
          pushUndo();
          if (!txt) objectList.splice(i, 1);
          else o.texte = txt;
        });
        return;
      }
    }
  });

  btnUndo.addEventListener('click', () => {
    validateInputFloating(true);
    if (!undoStack.length) return;
    redoStack.push(cloneObjects(objectList));
    if (redoStack.length > 40) redoStack.shift();
    objectList = undoStack.pop();
    paint();
  });

  btnRedo.addEventListener('click', () => {
    validateInputFloating(true);
    if (!redoStack.length) return;
    undoStack.push(cloneObjects(objectList));
    if (undoStack.length > 40) undoStack.shift();
    objectList = redoStack.pop();
    paint();
  });

  clearBtn.addEventListener('click', () => {
    validateInputFloating(true);
    if (!objectList.length && !imgBackground) return;
    pushUndo();
    objectList = [];
    imgBackground = null;
    paint();
  });

  backgroundBtn.addEventListener('click', () => {
    if (imgBackground) { imgBackground = null; paint(); }
    else backgroundInput.click();
  });

  backgroundInput.addEventListener('change', async () => {
    const f = backgroundInput.files && backgroundInput.files[0];
    backgroundInput.value = '';
    if (!f) return;
    try {
      imgBackground = await loadImageBlob(f);
      paint();
    } catch (e) { /* ignored */ }
  });

  function toggleLarge(on) {
    enlarged = typeof on === 'boolean' ? on : !enlarged;
    envelope.classList.toggle('grand', enlarged);
    sizeBtn.textContent = enlarged ? tp('crq.shrink') : tp('lect.enlarge');
  }
  sizeBtn.addEventListener('click', () => toggleLarge());

  const button = h('button', {
    class: 'btn cmp-sketch',
    type: 'button',
    text: tr('threads.sketch'),
    title: tp('crq.open_tip'),
  });

  const canvasZone = h('div', { class: 'sk-zone-canvas' }, canvas, floatingInput);
  const drawer = h('div', { class: 'sk-drawer', role: 'region', 'aria-label': tp('crq.pad_aria') },
    h('div', { class: 'sk-bar' },
      h('div', { class: 'sk-group' }, ...toolsBar),
      h('span', { class: 'sk-sep', 'aria-hidden': 'true' }),
      h('div', { class: 'sk-tones' }, ...tonesBar, customColorInput),
      h('span', { class: 'sk-sep', 'aria-hidden': 'true' }),
      h('div', { class: 'sk-group sk-style-group' }, ...widthsBar, dashBtn),
      h('span', { class: 'sk-sep', 'aria-hidden': 'true' }),
      btnUndo, btnRedo, clearBtn, backgroundBtn,
      h('span', { class: 'pt-fill' }),
      sizeBtn, joinBtn, closeBtn),
    canvasZone,
    h('div', { class: 'sk-footer' },
      counterEl,
      h('span', { class: 'sk-help-footer', text: tp('crq.footer_hint') })),
    backgroundInput);

  const envelope = h('div', { class: 'sk-envelope', hidden: true },
    h('div', { class: 'sk-veil', onclick: () => close() }),
    drawer);

  function open() {
    envelope.hidden = false;
    button.classList.add('actif');
    button.setAttribute('aria-expanded', 'true');
    canvas.dataset.outil = tool;
    paint();
  }

  function close() {
    validateInputFloating(false);
    envelope.hidden = true;
    toggleLarge(false);
    button.classList.remove('actif');
    button.setAttribute('aria-expanded', 'false');
    editionTarget = null;
  }

  function reset() {
    objectList = [];
    undoStack = [];
    redoStack = [];
    inProgress = null;
    imgBackground = null;
    editionTarget = null;
    chooseTool('crayon');
    paint();
  }

  button.addEventListener('click', () => {
    if (envelope.hidden) open();
    else close();
  });
  closeBtn.addEventListener('click', () => close());

  drawer.addEventListener('keydown', (ev) => {
    if (document.activeElement === floatingInput) return;
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'z' && !ev.shiftKey) {
      ev.preventDefault();
      btnUndo.click();
      return;
    }
    if ((ev.ctrlKey || ev.metaKey) && (ev.key.toLowerCase() === 'y' || (ev.key.toLowerCase() === 'z' && ev.shiftKey))) {
      ev.preventDefault();
      btnRedo.click();
      return;
    }
    if (ev.key === 'Escape') {
      ev.preventDefault();
      close();
      if (textFocus) textFocus();
      return;
    }
    const o = TOOLS.find((it) => it.touche === ev.key);
    if (o && !ev.ctrlKey && !ev.metaKey && !ev.altKey) {
      ev.preventDefault();
      chooseTool(o.id);
    }
  });

  async function fileExporter(forceName) {
    validateInputFloating(false);
    idxHovered = -1;
    paint();
    const rawBlob = await new Promise((ok) => canvas.toBlob(ok, 'image/png'));
    if (!rawBlob) throw new Error(tp('crq.err_export'));
    const bytes = new Uint8Array(await rawBlob.arrayBuffer());
    const scene = normalizeScene(DEFAULT_CANVAS, objectList, !!imgBackground);
    const enriched = injectPngChunk(bytes, scene);
    const name = forceName || sketchName(new Date());
    const file = new File([enriched], name, { type: 'image/png' });
    if (imgBackground) backgroundsByFile.set(file, imgBackground);
    return file;
  }

  async function joinAtMessage() {
    validateInputFloating(false);
    if (!objectList.length && !imgBackground) {
      close();
      return false;
    }
    const targetName = (editionTarget && /^croquis-/i.test(editionTarget.nom))
      ? editionTarget.nom
      : sketchName(new Date());
    const file = await fileExporter(targetName);
    attachments.remplacerOuAjouter(editionTarget, file, targetName, true);
    reset();
    close();
    if (textFocus) textFocus();
    return true;
  }

  joinBtn.addEventListener('click', () => { joinAtMessage(); });

  async function editAttachmentInWaiting(entry) {
    if (!entry || !entry.fichier) return;
    try {
      const buf = await entry.fichier.arrayBuffer();
      const scene = extractPngChunk(new Uint8Array(buf));
      editionTarget = entry;
      undoStack = [];
      redoStack = [];
      if (scene) {
        objectList = cloneObjects(scene.objets);
        imgBackground = backgroundsByFile.get(entry.fichier) || null;
        chooseTool('crayon');
      } else {
        imgBackground = await loadImageBlob(entry.fichier);
        objectList = [];
        chooseTone('corail');
        chooseTool('boite');
      }
      open();
    } catch (e) { /* ignored */ }
  }

  return {
    bouton: button,
    enveloppe: envelope,
    ouvrir: open,
    fermer: close,
    editerPieceEnAttente: editAttachmentInWaiting,
    joindreAuMessage: joinAtMessage,
    aContenuEnCours: () => !envelope.hidden && (objectList.length > 0 || !!imgBackground),
  };
}
