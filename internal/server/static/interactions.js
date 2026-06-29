// interactions.js — mouse hit-testing, dragging, and corner-resize on the
// editor canvas. Hit-testing uses each element's axis-aligned box (rotation is
// ignored for picking, which is good enough for v1).
import { HANDLE } from './canvas.js';

// attachCanvas wires pointer events. app must provide:
//   app.doc, app.scale, app.selectedId, app.select(id), app.render()
export function attachCanvas(canvas, app) {
  let mode = null; // 'move' | 'resize'
  let startX = 0, startY = 0, orig = null;

  const toDots = (ev) => {
    const r = canvas.getBoundingClientRect();
    return { x: (ev.clientX - r.left) / app.scale, y: (ev.clientY - r.top) / app.scale };
  };

  const topHit = (p) => {
    for (let i = app.doc.elements.length - 1; i >= 0; i--) {
      const e = app.doc.elements[i];
      if (p.x >= e.x && p.x <= e.x + e.w && p.y >= e.y && p.y <= e.y + e.h) return e;
    }
    return null;
  };

  const onHandle = (e, p) => {
    const hx = e.x + e.w, hy = e.y + e.h, m = HANDLE / app.scale;
    return p.x >= hx - m && p.x <= hx + m && p.y >= hy - m && p.y <= hy + m;
  };

  canvas.addEventListener('pointerdown', (ev) => {
    const p = toDots(ev);
    const sel = app.doc.elements.find((e) => e.id === app.selectedId);
    if (sel && onHandle(sel, p)) {
      mode = 'resize';
    } else {
      const hit = topHit(p);
      app.select(hit ? hit.id : null);
      mode = hit ? 'move' : null;
    }
    if (mode) {
      const e = app.doc.elements.find((x) => x.id === app.selectedId);
      orig = { x: e.x, y: e.y, w: e.w, h: e.h };
      startX = p.x;
      startY = p.y;
      canvas.setPointerCapture(ev.pointerId);
    }
    app.render();
  });

  canvas.addEventListener('pointermove', (ev) => {
    if (!mode) return;
    const p = toDots(ev);
    const e = app.doc.elements.find((x) => x.id === app.selectedId);
    if (!e) return;
    const dx = p.x - startX, dy = p.y - startY;
    if (mode === 'move') {
      e.x = Math.round(orig.x + dx);
      e.y = Math.round(orig.y + dy);
    } else {
      e.w = Math.max(4, Math.round(orig.w + dx));
      e.h = Math.max(4, Math.round(orig.h + dy));
    }
    app.render();
  });

  const end = (ev) => {
    if (mode) {
      mode = null;
      orig = null;
      try { canvas.releasePointerCapture(ev.pointerId); } catch {}
    }
  };
  canvas.addEventListener('pointerup', end);
  canvas.addEventListener('pointercancel', end);
}
