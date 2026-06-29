// raster.js — turn a landscape document model into the printer's 1-bpp raster.
// The on-screen canvas and this module share the same compositing, so what you
// see is exactly what prints (preview == print).

// drawElement paints one element (with 90-degree rotation) onto a 2D context
// whose coordinate space is the landscape model grid (lengthDots x 96).
export function drawElement(ctx, e) {
  ctx.save();
  const cx = e.x + e.w / 2, cy = e.y + e.h / 2;
  ctx.translate(cx, cy);
  ctx.rotate((e.rot || 0) * Math.PI / 180);
  ctx.translate(-e.w / 2, -e.h / 2);
  if (e.type === 'text') {
    ctx.fillStyle = '#000';
    ctx.textBaseline = 'top';
    const style = `${e.italic ? 'italic ' : ''}${e.bold ? 'bold ' : ''}`;
    ctx.font = `${style}${e.fontPx}px sans-serif`;
    const lineH = e.fontPx * 1.2;
    const ulH = Math.max(1, Math.round(e.fontPx / 12));
    e.text.split('\n').forEach((line, i) => {
      const wln = ctx.measureText(line).width;
      let x = 0;
      if (e.align === 'center') x = (e.w - wln) / 2;
      else if (e.align === 'right') x = e.w - wln;
      const y = i * lineH;
      ctx.fillText(line, x, y);
      if (e.underline && line.length) ctx.fillRect(x, y + e.fontPx, wln, ulH);
    });
  } else if (e.type === 'image' && e._img) {
    ctx.drawImage(e._img, 0, 0, e.w, e.h);
  } else if (e.type === 'rect') {
    if (e.stroke) {
      ctx.strokeStyle = '#000';
      ctx.lineWidth = e.lineW || 2;
      ctx.strokeRect(0, 0, e.w, e.h);
    } else {
      ctx.fillStyle = '#000';
      ctx.fillRect(0, 0, e.w, e.h);
    }
  }
  ctx.restore();
}

// compositeGray renders the whole document onto a white landscape canvas and
// returns its pixels.
export function compositeGray(doc) {
  const W = doc.lengthDots, H = doc.widthDots;
  const cv = document.createElement('canvas');
  cv.width = W;
  cv.height = H;
  const ctx = cv.getContext('2d');
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, W, H);
  for (const e of doc.elements) drawElement(ctx, e);
  return ctx.getImageData(0, 0, W, H);
}

// floydSteinberg converts RGBA ImageData to a 1-bpp grid (1 = burn). Flat black
// or white regions stay crisp; only midtones (images) dither.
export function floydSteinberg(imgData) {
  const { width: W, height: H, data } = imgData;
  const g = new Float32Array(W * H);
  for (let i = 0; i < W * H; i++) {
    const r = data[i * 4], gg = data[i * 4 + 1], b = data[i * 4 + 2], a = data[i * 4 + 3];
    const lum = 0.299 * r + 0.587 * gg + 0.114 * b;
    g[i] = a < 255 ? lum * (a / 255) + 255 * (1 - a / 255) : lum; // composite over white
  }
  const out = new Uint8Array(W * H);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const i = y * W + x;
      const old = g[i];
      const nw = old < 128 ? 0 : 255;
      out[i] = nw === 0 ? 1 : 0;
      const err = old - nw;
      if (x + 1 < W) g[i + 1] += err * 7 / 16;
      if (y + 1 < H) {
        if (x > 0) g[i + W - 1] += err * 3 / 16;
        g[i + W] += err * 5 / 16;
        if (x + 1 < W) g[i + W + 1] += err * 1 / 16;
      }
    }
  }
  return out;
}

// rotate90CW rotates a bit grid 90 degrees clockwise: landscape (x,y) maps to
// printer (H-1-y, x). Flip to rotate90CCW here if a hardware test prints upside
// down (use nx = y, ny = W-1-x).
export function rotate90CW(bits, W, H) {
  const nw = H, nh = W;
  const out = new Uint8Array(nw * nh);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const nx = H - 1 - y, ny = x;
      out[ny * nw + nx] = bits[y * W + x];
    }
  }
  return { bits: out, w: nw, h: nh };
}

// packBits packs a bit grid MSB-first, width must be a multiple of 8.
export function packBits(bits, w, h) {
  const bpl = w >> 3;
  const out = new Uint8Array(bpl * h);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (bits[y * w + x]) out[y * bpl + (x >> 3)] |= 0x80 >> (x & 7);
    }
  }
  return out;
}

export function toBase64(u8) {
  let s = '';
  for (let i = 0; i < u8.length; i++) s += String.fromCharCode(u8[i]);
  return btoa(s);
}

// rasterize runs the full pipeline and returns the print payload.
export function rasterize(doc) {
  const gray = compositeGray(doc);
  const bits = floydSteinberg(gray);
  const rot = rotate90CW(bits, doc.lengthDots, doc.widthDots);
  return { width: rot.w, height: rot.h, pixelsBase64: toBase64(packBits(rot.bits, rot.w, rot.h)) };
}
