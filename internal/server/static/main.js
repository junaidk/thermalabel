// main.js — entry point: builds the app context, wires controls, renders, and
// drives connect/print (including placeholder batches and copies).
import * as state from './state.js';
import { drawEditor } from './canvas.js';
import { rasterize } from './raster.js';
import { attachCanvas } from './interactions.js';
import * as api from './api.js';
import { createBackend, unsupportedReason } from './webble.js';

const canvas = document.getElementById('editor');
const $ = (id) => document.getElementById(id);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const MIN_SCALE = 1, MAX_SCALE = 4; // a label that is too long scrolls
const PHONE = matchMedia('(max-width: 800px) and (min-height: 501px)');

const app = {
  doc: state.newDoc(),
  scale: 4, // screen px per printer dot; render() fits it to the page
  selectedId: null,
  showBitmap: false,
  connected: false,
  printing: false,
  session: 0, // changes each time the connection changes
  previewRow: 0,
  select(id) { app.selectedId = id; renderProps(); renderLayers(); },
  render() {
    // On a phone the label stays on screen, so it must not become too high.
    const max = PHONE.matches ? Math.min(MAX_SCALE, innerHeight * 0.3 / app.doc.widthDots) : MAX_SCALE;
    app.scale = Math.min(max, Math.max(MIN_SCALE, $('canvasBox').clientWidth / app.doc.lengthDots));
    // A whole number of canvas px per dot keeps the dots sharp.
    const px = Math.ceil(app.scale * (window.devicePixelRatio || 1));
    drawEditor(canvas, state.resolveDoc(app.doc, app.previewRow), px, app.selectedId, app.showBitmap, px / app.scale);
    canvas.style.width = `${app.doc.lengthDots * app.scale}px`;
    renderLayers();
    updateRunUI();
  },
};

function toast(msg) {
  const t = $('toast');
  t.textContent = msg;
  t.style.display = 'block';
  setTimeout(() => { t.style.display = 'none'; }, 3000);
}

function selected() { return state.find(app.doc, app.selectedId); }

// --- Run sizing (placeholder rows vs copies) ---------------------------------
function placeholders() {
  return app.doc.elements.filter((e) => e.type === 'placeholder' && e.values.length > 0);
}
function copiesValue() {
  return Math.max(1, Math.round(+$('copies').value) || 1);
}
function runSize() {
  const phs = placeholders();
  if (phs.length) return Math.min(...phs.map((p) => p.values.length));
  return copiesValue();
}

function updateRunUI() {
  const phs = placeholders();
  const run = runSize();
  $('copies').disabled = phs.length > 0;
  $('copiesNote').textContent = phs.length > 0 ? 'The list sets the number of labels.' : '';
  const stepper = $('variantStepper');
  if (phs.length > 0) {
    stepper.hidden = false;
    if (app.previewRow >= run) app.previewRow = run - 1;
    if (app.previewRow < 0) app.previewRow = 0;
    $('variantLabel').textContent = `Row ${app.previewRow + 1} / ${run}`;
    $('variantPrev').disabled = app.previewRow <= 0;
    $('variantNext').disabled = app.previewRow >= run - 1;
  } else {
    stepper.hidden = true;
    app.previewRow = 0;
  }
  $('print').textContent = run > 1 ? `Print ${run} labels` : 'Print';
}

// --- Properties panel --------------------------------------------------------
function fontAlignRow(e) {
  return `<div class="fields"><label>Font px<input type="number" id="pFont" value="${e.fontPx}"></label>
    <label>Align<select id="pAlign">
      <option ${e.align === 'left' ? 'selected' : ''}>left</option>
      <option ${e.align === 'center' ? 'selected' : ''}>center</option>
      <option ${e.align === 'right' ? 'selected' : ''}>right</option></select></label></div>`;
}
function styleRow(e) {
  return `<div class="row toggles">
    <label class="chk"><input type="checkbox" id="pBold" ${e.bold ? 'checked' : ''}> Bold</label>
    <label class="chk"><input type="checkbox" id="pItalic" ${e.italic ? 'checked' : ''}> Italic</label>
    <label class="chk"><input type="checkbox" id="pUnderline" ${e.underline ? 'checked' : ''}> Underline</label>
  </div>`;
}
function wireTextProps(e) {
  $('pFont').oninput = (ev) => { e.fontPx = +ev.target.value || 8; app.render(); };
  $('pAlign').onchange = (ev) => { e.align = ev.target.value; app.render(); };
  $('pBold').onchange = (ev) => { e.bold = ev.target.checked; app.render(); };
  $('pItalic').onchange = (ev) => { e.italic = ev.target.checked; app.render(); };
  $('pUnderline').onchange = (ev) => { e.underline = ev.target.checked; app.render(); };
}

function renderProps() {
  const e = selected();
  const box = $('props');
  $('elementActions').hidden = !e;
  if (!e) { box.innerHTML = '<div class="hint">Tap an element on the label to edit it.</div>'; return; }
  if (e.type === 'text') {
    box.innerHTML = `
      <label>Text<textarea id="pText" rows="2">${e.text.replace(/</g, '&lt;')}</textarea></label>
      ${fontAlignRow(e)}
      ${styleRow(e)}`;
    $('pText').oninput = (ev) => { e.text = ev.target.value; app.render(); };
    wireTextProps(e);
  } else if (e.type === 'placeholder') {
    box.innerHTML = `
      <label>Values (one per line or comma-separated)
        <textarea id="pValues" rows="4">${e.values.join('\n').replace(/</g, '&lt;')}</textarea></label>
      ${fontAlignRow(e)}
      ${styleRow(e)}
      <div class="note">Prints one label for each value.</div>`;
    $('pValues').oninput = (ev) => { e.values = state.parseList(ev.target.value); app.render(); };
    wireTextProps(e);
  } else if (e.type === 'image') {
    box.innerHTML = `<div class="row">image · ${e.w}×${e.h} dots · rot ${e.rot}°</div>
      <div class="row"><button id="pFit">Fit to label</button></div>`;
    $('pFit').onclick = () => { state.fitImage(app.doc, e); app.render(); renderProps(); };
  } else {
    box.innerHTML = `<div class="row">type: ${e.type} · ${e.w}×${e.h} dots · rot ${e.rot}°</div>`;
  }
}

// --- Layers list -------------------------------------------------------------
function layerLabel(e) {
  if (e.type === 'text') return `T  ${(e.text || '').slice(0, 18) || '(empty)'}`;
  if (e.type === 'placeholder') return `{} ${(e.values[0] || '').slice(0, 14)} (${e.values.length})`;
  if (e.type === 'image') return `IMG  ${e.w}×${e.h}`;
  if (e.type === 'rect') return e.stroke ? 'BOX  outline' : 'BOX  filled';
  return e.type;
}
function renderLayers() {
  const ul = $('layers');
  ul.innerHTML = '';
  for (let i = app.doc.elements.length - 1; i >= 0; i--) {
    const e = app.doc.elements[i];
    const li = document.createElement('li');
    li.textContent = layerLabel(e);
    if (e.id === app.selectedId) li.className = 'sel';
    li.onclick = () => { app.select(e.id); app.render(); };
    ul.appendChild(li);
  }
}

// --- Toolbar -----------------------------------------------------------------
$('addText').onclick = () => { app.select(state.addText(app.doc).id); app.render(); };
$('addPlaceholder').onclick = () => { app.select(state.addPlaceholder(app.doc).id); app.render(); };
$('addBox').onclick = () => { app.select(state.addBox(app.doc).id); app.render(); };
$('addImage').onclick = () => $('imageFile').click();
$('imageFile').onchange = (ev) => {
  const file = ev.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    const img = new Image();
    img.onload = () => { app.select(state.addImage(app.doc, reader.result, img).id); app.render(); };
    img.src = reader.result;
  };
  reader.readAsDataURL(file);
  ev.target.value = '';
};
$('rotate').onclick = () => { const e = selected(); if (e) { e.rot = (e.rot + 90) % 360; app.render(); renderProps(); } };
$('forward').onclick = () => { if (app.selectedId) { state.bringForward(app.doc, app.selectedId); app.render(); } };
$('back').onclick = () => { if (app.selectedId) { state.sendBack(app.doc, app.selectedId); app.render(); } };
$('delete').onclick = () => { if (app.selectedId) { state.removeElement(app.doc, app.selectedId); app.select(null); app.render(); } };
$('showBitmap').onchange = (ev) => { app.showBitmap = ev.target.checked; app.render(); };
$('lengthMM').oninput = (ev) => { state.setLengthMM(app.doc, +ev.target.value || 1); app.render(); };

// --- Run controls ------------------------------------------------------------
$('copies').oninput = () => updateRunUI();
$('variantPrev').onclick = () => { app.previewRow -= 1; app.render(); };
$('variantNext').onclick = () => { app.previewRow += 1; app.render(); };

// --- Printer controls --------------------------------------------------------
// browserBle is set in browser mode. Then this device connects to the printer.
// In host mode it is null and the server connects.
let browserBle = null;

async function loadMode() {
  try {
    const { bluetooth } = await api.getConfig();
    if (bluetooth === 'browser') {
      $('scanRow').hidden = true;
      const reason = unsupportedReason();
      if (reason) {
        $('bleNote').textContent = reason;
        $('bleNote').hidden = false;
        return; // Connect stays disabled
      }
      browserBle = createBackend({ onDisconnect: () => setConnected(false) });
    }
    $('connect').disabled = false;
  } catch (err) { toast(`cannot load the settings: ${err.message}`); }
}

async function connectBrowser() {
  $('connect').disabled = true;
  $('statusText').textContent = 'connecting…';
  try {
    const name = await browserBle.connect();
    setConnected(name !== null, name);
  } catch (err) { toast(err.message); setConnected(false); }
}

$('scan').onclick = async () => {
  $('scan').disabled = true;
  $('scan').textContent = 'Scanning…';
  try {
    const devs = await api.getDevices();
    const sel = $('devices');
    sel.innerHTML = devs.length ? '' : '<option value="">none found</option>';
    for (const d of devs) {
      const o = document.createElement('option');
      o.value = d.address;
      o.dataset.name = d.name;
      o.textContent = `${d.name || '(no name)'} — ${d.address}`;
      sel.appendChild(o);
    }
  } catch (err) { toast(err.message); }
  $('scan').disabled = false;
  $('scan').textContent = 'Scan';
};

function setConnected(on, name) {
  app.connected = on;
  app.session += 1;
  $('statusText').textContent = on ? `connected: ${name}` : 'disconnected';
  $('status').querySelector('.dot').classList.toggle('on', on);
  $('connect').disabled = on;
  $('connect').hidden = on;
  $('disconnect').hidden = !on;
  $('print').disabled = !on || app.printing;
}

$('connect').onclick = async () => {
  if (browserBle) { await connectBrowser(); return; }
  const sel = $('devices');
  const addr = sel.value;
  const name = sel.selectedOptions[0]?.dataset.name || '';
  $('connect').disabled = true;
  $('statusText').textContent = 'connecting…';
  try {
    await api.connect(addr, name);
    setConnected(true, name || addr);
  } catch (err) { toast(err.message); setConnected(false); }
};

$('disconnect').onclick = async () => {
  try { await (browserBle || api).disconnect(); } catch (err) { toast(err.message); }
  setConnected(false);
};

$('print').onclick = async () => {
  if (!app.doc.elements.length) { toast('nothing to print'); return; }
  const labels = state.planLabels(app.doc, copiesValue());
  // Server-side int fields are rounded so fractional input can't 400 the print
  // (feedMM/gapMM map to float64 and stay fractional).
  const params = {
    density: Math.round(+$('density').value), feedMM: +$('feedMM').value,
    labelType: Math.round(+$('labelType').value), labelLenMM: Math.round(+$('labelLenMM').value),
    gapMM: +$('gapMM').value, headerWaitMs: Math.round(+$('headerWaitMs').value), printWaitMs: Math.round(+$('printWaitMs').value),
  };
  const settleMs = Math.max(0, Math.round(+$('settleMs').value) || 0);
  const session = app.session;
  app.printing = true;
  $('print').disabled = true;
  let i = 0;
  try {
    for (; i < labels.length; i++) {
      // Do not continue an old batch on a new connection.
      if (app.session !== session) throw new Error('the printer disconnected');
      $('statusText').textContent = `printing ${i + 1}/${labels.length}…`;
      const r = rasterize(labels[i]);
      await (browserBle || api).print({ width: r.width, height: r.height, pixels: r.pixelsBase64, ...params });
      // Let the printer re-home/settle before the next label in a batch.
      if (settleMs && i < labels.length - 1) await sleep(settleMs);
    }
    toast(`printed ${labels.length} label${labels.length > 1 ? 's' : ''} ✓`);
    if (app.connected) $('statusText').textContent = 'connected (done)';
  } catch (err) {
    toast(`print failed at ${i + 1}/${labels.length}: ${err.message}`);
    if (app.connected) $('statusText').textContent = 'connected';
  }
  app.printing = false;
  $('print').disabled = !app.connected;
};

attachCanvas(canvas, app);
// A tap next to the label clears the selection. Then a swipe can scroll it.
$('stage').addEventListener('click', (ev) => {
  if (ev.target === canvas || ev.target.closest('button, label')) return;
  app.select(null);
  app.render();
});
state.setLengthMM(app.doc, +$('lengthMM').value || 40); // the canvas must show the length in the field
new ResizeObserver(() => app.render()).observe($('canvasBox'));
loadMode();
app.render();
renderProps();
