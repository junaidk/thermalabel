// api.js — thin fetch wrappers over the labelgui server. Each throws Error(msg)
// when the server returns an {error} body.

async function req(method, path, body) {
  const opts = { method };
  if (body !== undefined) {
    opts.headers = { 'Content-Type': 'application/json' };
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok || data.error) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

export const getConfig = () => req('GET', '/api/config');
export const getDevices = () => req('GET', '/api/devices');
export const connect = (addr, name) => req('POST', '/api/connect', { addr, name });
export const disconnect = () => req('POST', '/api/disconnect');
export const getStatus = () => req('GET', '/api/status');
export const print = (payload) => req('POST', '/api/print', payload);
