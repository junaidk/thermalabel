// interactions.js — mouse and touch hit-testing, dragging, and corner-resize on the
// editor canvas. Hit-testing uses each element's axis-aligned box (rotation is
// ignored for picking, which is good enough for v1).
import { HANDLE } from './canvas.js';

// attachCanvas wires pointer events. app must provide:
//   app.doc, app.scale (screen px per dot), app.selectedId, app.select(id), app.render()
const TOUCH_SLOP = 22; // handle reach for a finger, screen px

export function attachCanvas(canvas, app) {
  let mode = null; // 'move' | 'resize'
  let tapped = null; // the element under a finger that is not yet selected
  let startX = 0, startY = 0, orig = null;

  const toDots = (ev) => {
    const r = canvas.getBoundingClientRect();
    return { x: (ev.clientX - r.left) / app.scale, y: (ev.clientY - r.top) / app.scale };
  };

  const inside = (e, p) => p.x >= e.x && p.x <= e.x + e.w && p.y >= e.y && p.y <= e.y + e.h;
  const topHit = (p) => {
    for (let i = app.doc.elements.length - 1; i >= 0; i--) {
      if (inside(app.doc.elements[i], p)) return app.doc.elements[i];
    }
    return null;
  };

  const onHandle = (e, p, touch) => {
    const hx = e.x + e.w, hy = e.y + e.h;
    // On a small element, keep most of the area free for a move.
    const m = Math.min((touch ? TOUCH_SLOP : HANDLE) / app.scale, Math.max(HANDLE / app.scale, Math.min(e.w, e.h) / 2));
    return p.x >= hx - m && p.x <= hx + m && p.y >= hy - m && p.y <= hy + m;
  };

  canvas.addEventListener('pointerdown', (ev) => {
    if (!ev.isPrimary) return; // a second finger does not start a drag
    const p = toDots(ev);
    const sel = app.doc.elements.find((e) => e.id === app.selectedId);
    if (sel && onHandle(sel, p, ev.pointerType === 'touch')) {
      mode = 'resize';
    } else if (ev.pointerType === 'touch') {
      // A finger drags only the selected element. On other elements, a swipe
      // scrolls and a tap selects.
      if (sel && inside(sel, p)) mode = 'move';
      else tapped = { id: topHit(p)?.id ?? null };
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
    if (!mode || !ev.isPrimary) return;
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

  // This runs after pointerdown. A drag stops the page scroll, but a touch on an
  // empty area still scrolls.
  canvas.addEventListener('touchstart', (ev) => { if (mode) ev.preventDefault(); }, { passive: false });

  const end = (ev) => {
    if (tapped && ev.isPrimary) {
      if (ev.type === 'pointerup') { app.select(tapped.id); app.render(); }
      tapped = null; // a scroll sends pointercancel
    }
    if (mode && ev.isPrimary) {
      mode = null;
      orig = null;
      try { canvas.releasePointerCapture(ev.pointerId); } catch {}
    }
  };
  canvas.addEventListener('pointerup', end);
  canvas.addEventListener('pointercancel', end);
}
