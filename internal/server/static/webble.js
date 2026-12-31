// webble.js — prints with the Bluetooth adapter of the device that opens the
// page. The backend has the same print function as api.js.
import { header, rowPackets } from './packets.js';

const SERVICE = 0xfff0, WRITE = 0xfff1, NOTIFY = 0xfff4;
const NAME_PREFIX = '9523A_';
const realSleep = (ms) => new Promise((r) => setTimeout(r, ms));

// unsupportedReason tells why this page cannot print. It is empty if it can.
export function unsupportedReason() {
  if (!window.isSecureContext) return 'Bluetooth printing needs HTTPS or localhost.';
  if (!navigator.bluetooth) return 'This browser cannot print over Bluetooth. Use Chrome or Edge on a computer or an Android device.';
  return '';
}

// printJob runs the print sequence of internal/protocol for one label.
// link.write sends bytes. printJob sets link.onNotify to read printer status.
export async function printJob(link, payload, sleep = realSleep) {
  const st = { width: 0, lines: 0, done: false };
  link.onNotify = (b) => {
    if (b[0] === 0x01 && b.length >= 5) st.width = b[3] | (b[4] << 8);
    else if (b[0] === 0xa5 && b.length >= 5) st.lines = b[3] | (b[4] << 8);
    else if (b[0] === 0xa4 && b.length >= 3) { st.lines = b[1] | (b[2] << 8); st.done = true; }
    else if (b[0] === 0xa8) st.done = true;
  };
  await sleep(300);

  await link.write(Uint8Array.of(0x01)); // init; the reply gives the width
  await sleep(600);
  const { width, height } = payload;
  if (st.width && st.width !== width) throw new Error(`printer width ${st.width} != design width ${width}`);

  const total = height + Math.floor(payload.feedMM * 8 + 0.5); // 8 dots = 1 mm
  const packed = new Uint8Array(total * width / 8); // feed rows stay blank
  packed.set(Uint8Array.from(atob(payload.pixels), (c) => c.charCodeAt(0)));

  await link.write(Uint8Array.of(0x04)); // begin
  await sleep(200);
  await link.write(header(total, payload.labelType, payload.density, payload.labelLenMM, payload.gapMM));
  await sleep(payload.headerWaitMs); // the printer finds the gap

  for (const pkt of rowPackets(packed, width, total)) await link.write(pkt);

  for (let waited = 0; waited < payload.printWaitMs && !st.done && st.lines < total; waited += 100) await sleep(100);
  await sleep(500); // let the last data go out
}

// createBackend keeps one printer connection. onDisconnect runs when the
// connection stops for any reason.
export function createBackend({ bluetooth = navigator.bluetooth, sleep = realSleep, onDisconnect = () => {} } = {}) {
  let device = null; // the connected device
  let link = null;

  function onLost() {
    if (!device) return; // the connection was not complete
    device.removeEventListener('gattserverdisconnected', onLost);
    device = link = null;
    onDisconnect();
  }

  return {
    // connect opens the device picker. It gives null if the user closes it.
    async connect() {
      let picked;
      try {
        // Do not await before this call. The browser needs the user click.
        picked = await bluetooth.requestDevice({ filters: [{ namePrefix: NAME_PREFIX }], optionalServices: [SERVICE] });
      } catch (err) {
        // A missing adapter gives the same error name, so read the message too.
        if (err.name === 'NotFoundError' && /cancel/i.test(err.message)) return null;
        throw err;
      }
      try {
        const gatt = await picked.gatt.connect();
        const service = await gatt.getPrimaryService(SERVICE);
        const writeChar = await service.getCharacteristic(WRITE);
        const notifyChar = await service.getCharacteristic(NOTIFY);
        const next = { onNotify: null, write: (b) => writeChar.writeValueWithResponse(b) };
        notifyChar.addEventListener('characteristicvaluechanged', () => {
          const v = notifyChar.value;
          next.onNotify?.(new Uint8Array(v.buffer, v.byteOffset, v.byteLength));
        });
        await notifyChar.startNotifications();
        if (!picked.gatt.connected) throw new Error('the printer disconnected');
        picked.addEventListener('gattserverdisconnected', onLost);
        device = picked;
        link = next;
      } catch (err) {
        picked.gatt.disconnect();
        throw err;
      }
      return (picked.name || '').trim();
    },

    async disconnect() { device?.gatt.disconnect(); },

    async print(payload) {
      if (!link) throw new Error('not connected');
      const used = link;
      await printJob(used, payload, sleep);
      // The last wait has no writes, so a lost connection gives no error there.
      if (link !== used) throw new Error('the printer disconnected');
    },
  };
}
