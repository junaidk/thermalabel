// canvas.js — draw the landscape editor (scaled-up dot grid) and the optional
// 1-bpp burn preview. Shares compositing with raster.js so the preview matches.
import { drawElement, compositeGray, floydSteinberg } from './raster.js';

export const HANDLE = 12; // resize-handle square size, screen px

// drawEditor renders doc into canvas. scale = canvas px per printer dot, and ui =
// canvas px per screen px, which keeps lines and handles the same size on screen.
export function drawEditor(canvas, doc, scale, selectedId, showBitmap, ui = 1) {
  const W = doc.lengthDots, H = doc.widthDots;
  canvas.width = W * scale;
  canvas.height = H * scale;
  const ctx = canvas.getContext('2d');
  ctx.imageSmoothingEnabled = false;
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, canvas.width, canvas.height);

  if (showBitmap) {
    drawBitmapPreview(ctx, doc, scale, W, H);
  } else {
    ctx.save();
    ctx.scale(scale, scale);
    for (const e of doc.elements) drawElement(ctx, e);
    ctx.restore();
  }

  // 1-dot label border for orientation.
  ctx.strokeStyle = '#bbb';
  ctx.lineWidth = ui;
  ctx.strokeRect(ui / 2, ui / 2, canvas.width - ui, canvas.height - ui);

  const sel = doc.elements.find((e) => e.id === selectedId);
  if (sel) drawSelection(ctx, sel, scale, ui);
}

function drawBitmapPreview(ctx, doc, scale, W, H) {
  const bits = floydSteinberg(compositeGray(doc));
  ctx.fillStyle = '#000';
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      if (bits[y * W + x]) ctx.fillRect(x * scale, y * scale, scale, scale);
    }
  }
}

function drawSelection(ctx, e, scale, ui) {
  const x = e.x * scale, y = e.y * scale, w = e.w * scale, h = e.h * scale;
  ctx.strokeStyle = '#1a73e8';
  ctx.lineWidth = 1.5 * ui;
  ctx.strokeRect(x, y, w, h);
  ctx.fillStyle = '#1a73e8';
  const s = HANDLE * ui;
  ctx.fillRect(x + w - s, y + h - s, s, s); // bottom-right resize handle
}
