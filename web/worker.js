// Runs the editor (Go compiled to WebAssembly) off the page's thread. It loads only this site's own two files.
importScripts('wasm_exec.js');
const go = new Go();
const ready = WebAssembly.instantiateStreaming(fetch('gta6save.wasm'), go.importObject).then((r) => {
  go.run(r.instance);
  if (!self.gta6save) throw new Error('the editor did not start');
});
self.onmessage = async (ev) => {
  const { id, fn, args } = ev.data;
  try {
    await ready;
    const result = self.gta6save[fn](...args);
    const transfer = [];
    const walk = (v) => {
      if (v instanceof Uint8Array) transfer.push(v.buffer);
      else if (v && typeof v === 'object') Object.values(v).forEach(walk);
    };
    walk(result);
    self.postMessage({ id, result }, transfer);
  } catch (e) {
    self.postMessage({ id, result: { error: String(e && e.message || e) } });
  }
};
