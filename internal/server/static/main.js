// main.js — entry point: builds the app context, wires controls, renders, and
// drives connect/print.
import * as state from './state.js';
import { drawEditor } from './canvas.js';
import { rasterize } from './raster.js';
import { attachCanvas } from './interactions.js';
import * as api from './api.js';

const canvas = document.getElementById('editor');
const $ = (id) => document.getElementById(id);

const app = {
  doc: state.newDoc(),
  scale: 4,
  selectedId: null,
  showBitmap: false,
  connected: false,
  select(id) { app.selectedId = id; renderProps(); },
  render() { drawEditor(canvas, app.doc, app.scale, app.selectedId, app.showBitmap); },
};

function toast(msg) {
  const t = $('toast');
  t.textContent = msg;
  t.style.display = 'block';
  setTimeout(() => { t.style.display = 'none'; }, 3000);
}

function selected() { return state.find(app.doc, app.selectedId); }

function renderProps() {
  const e = selected();
  const box = $('props');
  if (!e) { box.innerHTML = '<em>nothing selected</em>'; return; }
  if (e.type === 'text') {
    box.innerHTML = `
      <label>Text<textarea id="pText" rows="2">${e.text.replace(/</g, '&lt;')}</textarea></label>
      <div class="row"><label>Font px<input type="number" id="pFont" value="${e.fontPx}"></label>
        <label>Align<select id="pAlign">
          <option ${e.align==='left'?'selected':''}>left</option>
          <option ${e.align==='center'?'selected':''}>center</option>
          <option ${e.align==='right'?'selected':''}>right</option></select></label></div>`;
    $('pText').oninput = (ev) => { e.text = ev.target.value; app.render(); };
    $('pFont').oninput = (ev) => { e.fontPx = +ev.target.value || 8; app.render(); };
    $('pAlign').onchange = (ev) => { e.align = ev.target.value; app.render(); };
  } else {
    box.innerHTML = `<div class="row">type: ${e.type} · ${e.w}×${e.h} dots · rot ${e.rot}°</div>`;
  }
}

// Toolbar.
$('addText').onclick = () => { app.select(state.addText(app.doc).id); app.render(); };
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

// Printer controls.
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
  $('statusText').textContent = on ? `connected: ${name}` : 'disconnected';
  $('status').querySelector('.dot').classList.toggle('on', on);
  $('connect').disabled = on;
  $('disconnect').disabled = !on;
  $('print').disabled = !on;
}

$('connect').onclick = async () => {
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
  try { await api.disconnect(); } catch (err) { toast(err.message); }
  setConnected(false);
};

$('print').onclick = async () => {
  const r = rasterize(app.doc);
  // Server-side int fields are rounded so fractional input can't 400 the print
  // (feedMM/gapMM map to float64 and stay fractional).
  const payload = {
    width: r.width, height: r.height, pixels: r.pixelsBase64,
    density: Math.round(+$('density').value), feedMM: +$('feedMM').value,
    labelType: Math.round(+$('labelType').value), labelLenMM: Math.round(+$('labelLenMM').value),
    gapMM: +$('gapMM').value, headerWaitMs: Math.round(+$('headerWaitMs').value), printWaitMs: Math.round(+$('printWaitMs').value),
  };
  $('print').disabled = true;
  $('statusText').textContent = 'printing…';
  try {
    await api.print(payload);
    toast('printed ✓');
    $('statusText').textContent = `connected (done)`;
  } catch (err) { toast('print failed: ' + err.message); $('statusText').textContent = 'connected'; }
  $('print').disabled = !app.connected;
};

attachCanvas(canvas, app);
app.render();
renderProps();
