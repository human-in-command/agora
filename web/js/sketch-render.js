/*
 * Odea v2 — sketch-render.js:
 * Canvas 2D rendering primitives (`drawBackgroundGrid`, `drawImageContain`, `drawCurve`,
 * `drawArrow`, `drawShapeLabel`, `drawObject`), `cloneObjects`, and `loadImageBlob` for the
 * thread composer sketch board (`sketch.js`).
 *
 * Native ES module, no build tool; leaf module imported by `sketch.js`.
 */

import { tp } from './i18n-pure.js';
import { toneColor, strokeWidthPx } from './sketch-pure.js';

export function cloneObjects(list) {
  return (list || []).map((o) => ({
    ...o,
    ...(o.pts ? { pts: o.pts.map((p) => [p[0], p[1]]) } : {}),
  }));
}

export function loadImageBlob(blob) {
  return new Promise((ok, ko) => {
    const r = new FileReader();
    r.onload = () => {
      const img = new Image();
      img.onload = () => ok({ img, dataUrl: r.result });
      img.onerror = () => ko(new Error(tp('crq.err_unreadable')));
      img.src = /** @type {string} */ (r.result);
    };
    r.onerror = () => ko(new Error(tp('crq.err_read')));
    r.readAsDataURL(blob);
  });
}

export function drawBackgroundGrid(ctx, w, h) {
  ctx.fillStyle = '#0d101d';
  ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = 'rgba(148, 163, 196, 0.07)';
  ctx.lineWidth = 1;
  for (let x = 80; x < w; x += 80) {
    ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, h); ctx.stroke();
  }
  for (let y = 80; y < h; y += 80) {
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
  }
  ctx.fillStyle = 'rgba(148, 163, 196, 0.16)';
  for (let x = 20; x < w; x += 20) {
    for (let y = 20; y < h; y += 20) {
      ctx.fillRect(x - 0.6, y - 0.6, 1.2, 1.2);
    }
  }
}

export function drawImageContain(ctx, img, w, h) {
  const iw = img.naturalWidth || img.width || 1;
  const ih = img.naturalHeight || img.height || 1;
  const ratio = Math.min(w / iw, h / ih);
  const rw = iw * ratio;
  const rh = ih * ratio;
  const rx = (w - rw) / 2;
  const ry = (h - rh) / 2;
  ctx.drawImage(img, rx, ry, rw, rh);
}

function drawCurve(ctx, pts) {
  if (!pts.length) return;
  if (pts.length === 1) {
    ctx.beginPath();
    ctx.arc(pts[0][0], pts[0][1], ctx.lineWidth * 0.65, 0, Math.PI * 2);
    ctx.fill();
    return;
  }
  ctx.beginPath();
  ctx.moveTo(pts[0][0], pts[0][1]);
  if (pts.length === 2) {
    ctx.lineTo(pts[1][0], pts[1][1]);
  } else {
    for (let i = 1; i < pts.length - 1; i += 1) {
      const mx = (pts[i][0] + pts[i + 1][0]) / 2;
      const my = (pts[i][1] + pts[i + 1][1]) / 2;
      ctx.quadraticCurveTo(pts[i][0], pts[i][1], mx, my);
    }
    const last = pts[pts.length - 1];
    ctx.lineTo(last[0], last[1]);
  }
  ctx.stroke();
}

function drawArrow(ctx, x1, y1, x2, y2) {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const dist = Math.hypot(dx, dy);
  ctx.beginPath();
  ctx.moveTo(x1, y1);
  ctx.lineTo(x2, y2);
  ctx.stroke();
  if (dist < 4) return;
  const angle = Math.atan2(dy, dx);
  const wing = Math.min(18, Math.max(9, dist * 0.25, ctx.lineWidth * 3.2));
  ctx.save();
  ctx.setLineDash([]);
  ctx.beginPath();
  ctx.moveTo(x2 - wing * Math.cos(angle - Math.PI / 6), y2 - wing * Math.sin(angle - Math.PI / 6));
  ctx.lineTo(x2, y2);
  ctx.lineTo(x2 - wing * Math.cos(angle + Math.PI / 6), y2 - wing * Math.sin(angle + Math.PI / 6));
  ctx.stroke();
  ctx.restore();
}

function drawShapeLabel(ctx, cx, cy, maxW, col, texte, eraserHover) {
  ctx.font = '600 15px Geist, "IBM Plex Sans", system-ui, sans-serif';
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  ctx.fillStyle = '#0d101d';
  const tw = Math.min(maxW - 10, ctx.measureText(texte).width + 14);
  if (tw > 12) {
    ctx.save();
    ctx.globalAlpha = eraserHover ? 0.3 : 0.78;
    ctx.beginPath();
    ctx.roundRect(cx - tw / 2, cy - 12, tw, 24, 5);
    ctx.fill();
    ctx.restore();
  }
  ctx.fillStyle = col;
  ctx.fillText(texte, cx, cy, Math.max(24, maxW - 12));
}

export function drawObject(ctx, o, eraserHover = false) {
  const col = toneColor(o.ton);
  const lw = strokeWidthPx(o.ep);
  ctx.save();
  if (eraserHover) ctx.globalAlpha = 0.35;
  ctx.strokeStyle = col;
  ctx.fillStyle = col;
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  ctx.lineWidth = lw;
  if (o.pointille && o.t !== 'surligneur' && o.t !== 'texte') {
    ctx.setLineDash([Math.max(6, lw * 2.6), Math.max(5, lw * 2)]);
  }

  if (o.t === 'trait') {
    drawCurve(ctx, o.pts || []);
  } else if (o.t === 'surligneur') {
    ctx.lineWidth = lw * 4.5;
    ctx.globalAlpha = eraserHover ? 0.14 : 0.34;
    drawCurve(ctx, o.pts || []);
  } else if (o.t === 'boite') {
    ctx.save();
    ctx.setLineDash([]);
    ctx.fillStyle = col;
    ctx.globalAlpha = eraserHover ? 0.04 : 0.08;
    ctx.beginPath();
    ctx.roundRect(o.x, o.y, o.w, o.h, 8);
    ctx.fill();
    ctx.restore();
    ctx.beginPath();
    ctx.roundRect(o.x, o.y, o.w, o.h, 8);
    ctx.stroke();
    if (o.texte) drawShapeLabel(ctx, o.x + o.w / 2, o.y + o.h / 2, o.w, col, o.texte, eraserHover);
  } else if (o.t === 'ellipse') {
    const rx = Math.max(1, Math.abs(o.w) / 2);
    const ry = Math.max(1, Math.abs(o.h) / 2);
    const cx = o.x + o.w / 2;
    const cy = o.y + o.h / 2;
    ctx.save();
    ctx.setLineDash([]);
    ctx.fillStyle = col;
    ctx.globalAlpha = eraserHover ? 0.04 : 0.08;
    ctx.beginPath();
    ctx.ellipse(cx, cy, rx, ry, 0, 0, Math.PI * 2);
    ctx.fill();
    ctx.restore();
    ctx.beginPath();
    ctx.ellipse(cx, cy, rx, ry, 0, 0, Math.PI * 2);
    ctx.stroke();
    if (o.texte) drawShapeLabel(ctx, cx, cy, Math.abs(o.w), col, o.texte, eraserHover);
  } else if (o.t === 'ligne') {
    ctx.beginPath();
    ctx.moveTo(o.x1, o.y1);
    ctx.lineTo(o.x2, o.y2);
    ctx.stroke();
  } else if (o.t === 'fleche') {
    ctx.lineWidth = Math.max(2, lw + 0.2);
    drawArrow(ctx, o.x1, o.y1, o.x2, o.y2);
  } else if (o.t === 'texte' && o.texte) {
    const fontSize = o.ep === 'f' ? 13 : o.ep === 'e' ? 21 : 16;
    ctx.font = `600 ${fontSize}px Geist, "IBM Plex Sans", system-ui, sans-serif`;
    ctx.textAlign = 'left';
    ctx.textBaseline = 'alphabetic';
    const m = ctx.measureText(o.texte);
    ctx.save();
    ctx.fillStyle = '#0d101d';
    ctx.globalAlpha = eraserHover ? 0.3 : 0.78;
    ctx.beginPath();
    ctx.roundRect(o.x - 5, o.y - fontSize - 1, m.width + 10, fontSize + 7, 5);
    ctx.fill();
    ctx.restore();
    ctx.fillStyle = col;
    ctx.fillText(o.texte, o.x, o.y);
  }
  ctx.restore();
}
