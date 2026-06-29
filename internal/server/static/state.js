// state.js — the label document model: a landscape grid (lengthDots x 96) plus
// an ordered list of elements. Pure data; no DOM.

export function newDoc(lengthDots = 278) {
  return { widthDots: 96, lengthDots, elements: [], seq: 0 };
}

export function find(doc, id) {
  return doc.elements.find((e) => e.id === id) || null;
}

export function addText(doc, text = 'Text') {
  const e = { id: ++doc.seq, type: 'text', x: 8, y: 8, w: 140, h: 40, rot: 0, text, fontPx: 28, align: 'left', bold: false, italic: false, underline: false };
  doc.elements.push(e);
  return e;
}

export function addImage(doc, src, img) {
  const w = img ? Math.min(img.width, doc.lengthDots) : 80;
  const h = img ? Math.round(w * (img.height / img.width)) : 80;
  const e = { id: ++doc.seq, type: 'image', x: 8, y: 8, w, h, rot: 0, src, _img: img };
  doc.elements.push(e);
  return e;
}

export function addBox(doc) {
  const e = { id: ++doc.seq, type: 'rect', x: 0, y: 0, w: doc.lengthDots, h: doc.widthDots, rot: 0, stroke: true, lineW: 2 };
  doc.elements.push(e);
  return e;
}

export function removeElement(doc, id) {
  doc.elements = doc.elements.filter((e) => e.id !== id);
}

function indexOf(doc, id) {
  return doc.elements.findIndex((e) => e.id === id);
}

export function bringForward(doc, id) {
  const i = indexOf(doc, id);
  if (i >= 0 && i < doc.elements.length - 1) {
    [doc.elements[i], doc.elements[i + 1]] = [doc.elements[i + 1], doc.elements[i]];
  }
}

export function sendBack(doc, id) {
  const i = indexOf(doc, id);
  if (i > 0) {
    [doc.elements[i], doc.elements[i - 1]] = [doc.elements[i - 1], doc.elements[i]];
  }
}

export function setLengthMM(doc, mm) {
  doc.lengthDots = Math.max(8, Math.round(mm * 8)); // 8 dots = 1 mm
}
