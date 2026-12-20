'use strict';
// The page: picks files, keeps the prepared data in IndexedDB, and runs gta6save commands in the worker.
const $ = (id) => document.getElementById(id);

// --- the worker
const worker = new Worker('worker.js');
let seq = 0;
const pending = new Map();
worker.onmessage = (ev) => {
  const p = pending.get(ev.data.id);
  pending.delete(ev.data.id);
  if (p) p(ev.data.result);
};
worker.onerror = (ev) => setStatus('data-status', 'The editor could not start: ' + (ev.message || 'error'), 'bad');
function call(fn, ...args) {
  return new Promise((resolve) => {
    const id = ++seq;
    pending.set(id, resolve);
    worker.postMessage({ id, fn, args });
  });
}

// --- IndexedDB: one record, the prepared data files
const DB = 'gta6save', STORE = 'data', KEY = 'prepared';
function db() {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open(DB, 1);
    r.onupgradeneeded = () => r.result.createObjectStore(STORE);
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}
async function idb(mode, f) {
  const d = await db();
  return new Promise((resolve, reject) => {
    const t = d.transaction(STORE, mode);
    const r = f(t.objectStore(STORE));
    t.oncomplete = () => { resolve(r && r.result); d.close(); };
    t.onerror = () => { reject(t.error); d.close(); };
  });
}
const keep = (files) => idb('readwrite', (s) => s.put(files, KEY));
const kept = () => idb('readonly', (s) => s.get(KEY));
const forget = () => idb('readwrite', (s) => s.delete(KEY));

// --- state
let haveData = false, folder = '', haveSaves = false, origDownloaded = false, busy = false;

function setStatus(id, text, cls) {
  const el = $(id);
  el.textContent = text;
  el.className = 'status' + (cls ? ' ' + cls : '');
}
function out(text, cls) {
  const el = $('out');
  el.textContent = text;
  el.className = cls || '';
}
function stamp() {
  const d = new Date(), p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}`;
}
function download(bytes, name, type) {
  const url = URL.createObjectURL(new Blob([bytes], { type }));
  const a = document.createElement('a');
  a.href = url; a.download = name;
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}
const readFile = (f) => f.arrayBuffer().then((b) => new Uint8Array(b));

async function withBusy(label, f) {
  if (busy) return;
  busy = true;
  document.body.classList.add('busy');
  out(label + '…', 'dim');
  try { await f(); } catch (e) { out(String(e && e.message || e), 'bad'); }
  finally { busy = false; document.body.classList.remove('busy'); }
}

// gta6save <cmd> <folder> ...rest, with the common flags
async function run(cmd, rest, opts = {}) {
  const args = [cmd, folder, ...rest];
  const slot = $('slot').value;
  if (slot && !opts.noSlot) args.push('--slot', slot);
  if (opts.write) {
    if ($('force').checked) args.push('--force');
    if (!opts.apply) args.push('--dry-run');
  }
  if (opts.json) args.push('--json');
  const r = await call('run', args);
  if (r.error) throw new Error(r.error);
  return r;
}
function show(r, apply) {
  let text = (r.out || '') + (r.err ? (r.out ? '\n' : '') + r.err : '');
  if (r.code === 0 && apply === false) text += '\n(Preview: nothing applied.)';
  out(text.trim() || '(no output)', r.code === 0 ? '' : 'bad');
}
async function afterWrite() {
  const ch = await call('changed');
  const n = ch.length;
  $('changed').textContent = n ? `${n} file(s) edited: ${ch.join(', ')}` : 'No edits yet.';
  $('dl-edit').disabled = !n || !origDownloaded;
  $('reset').disabled = !n;
  if (n && !origDownloaded) $('changed').textContent += '. Download the original first.';
  await refreshInfo();
}

// --- step 1: data
async function useData(files, fresh) {
  const r = await call('setData', files);
  if (r.error) { setStatus('data-status', r.error, 'bad'); haveData = false; return false; }
  haveData = true;
  setStatus('data-status', `Data ready for build ${r.build}${fresh ? ', kept in this browser for next time' : ', kept in this browser'} (page sha256 ${r.sha256.slice(0, 16)}…).`, 'ok');
  $('forget').hidden = false;
  return true;
}
$('page').addEventListener('change', (ev) => withBusy('Reading the page', async () => {
  const f = ev.target.files[0];
  if (!f) return;
  setStatus('data-status', 'Reading the page and checking its signer…');
  const r = await call('prepare', await readFile(f), f.name);
  ev.target.value = '';
  if (r.error) { setStatus('data-status', r.error, 'bad'); out(r.error, 'bad'); return; }
  try { await keep(r.files); } catch (e) { /* storage refused: the data still works for this visit */ }
  if (await useData(r.files, true)) out('The data is ready. Now pick your saves.');
}));
$('forget').addEventListener('click', async () => {
  await forget();
  haveData = false;
  $('forget').hidden = true;
  setStatus('data-status', 'Forgotten. Pick the upstream editor page to use the editor again.');
});

// --- step 2: saves
async function loadSaves(name, paths, contents, zip) {
  if (!haveData) { setStatus('saves-status', 'Pick the upstream editor page first (step 1).', 'bad'); return; }
  const r = zip ? await call('load', name, zip) : await call('load', name, paths, contents);
  if (r.error) { setStatus('saves-status', r.error, 'bad'); haveSaves = false; return; }
  folder = name; haveSaves = true; origDownloaded = false;
  setStatus('saves-status', `${r.files} file(s), ${r.containers} container(s) read from ${name}.`, 'ok');
  $('dl-orig').disabled = false;
  await afterWrite();
  out('Saves read. Pick an edit below.');
}
$('dir').addEventListener('change', (ev) => withBusy('Reading the folder', async () => {
  const fs = [...ev.target.files];
  if (!fs.length) return;
  const paths = fs.map((f) => f.webkitRelativePath || f.name);
  const contents = await Promise.all(fs.map(readFile));
  await loadSaves(paths[0].split('/')[0] || 'saves', paths, contents);
  ev.target.value = '';
}));
$('zip').addEventListener('change', (ev) => withBusy('Reading the zip', async () => {
  const f = ev.target.files[0];
  if (!f) return;
  await loadSaves(f.name.replace(/\.zip$/i, ''), null, null, await readFile(f));
  ev.target.value = '';
}));

const el = (tag, props, ...kids) => {
  const e = document.createElement(tag);
  Object.assign(e, props || {});
  for (const k of kids) e.append(k);
  return e;
};
async function refreshInfo() {
  if (!haveSaves) return;
  const r = await run('info', [], { json: true, noSlot: true });
  if (r.code !== 0) { $('containers').textContent = r.err; return; }
  const info = JSON.parse(r.out);
  const sel = $('slot'), was = sel.value;
  sel.length = 1;
  const t = el('table', { className: 'list' });
  t.append(el('tr', {}, ...['', 'Container', 'Kind', 'Label', 'Saved', 'Where'].map((h) => el('th', { textContent: h }))));
  for (const c of info.containers || []) {
    const short = c.name.split('~')[0];
    sel.append(el('option', { value: short, textContent: `${short} (${c.kind}) ${c.label || ''}` }));
    const when = new Date(c.time * 1000).toISOString().replace('T', ' ').slice(0, 19) + ' UTC';
    let where = c.where || '';
    if (c.kind === 'story') where = `${c.completion.toFixed(2)}% · ${where}`;
    t.append(el('tr', { className: c.gameOpens ? 'opens' : '' },
      el('td', { textContent: c.gameOpens ? '▶' : '', title: c.gameOpens ? 'the game opens this one' : '' }),
      el('td', { textContent: short }), el('td', { textContent: c.kind }), el('td', { textContent: c.label || '' }),
      el('td', { textContent: when }), el('td', { textContent: where })));
  }
  sel.value = [...sel.options].some((o) => o.value === was) ? was : '';
  const box = $('containers');
  box.replaceChildren(t);
  if (info.buildWarnings && info.buildWarnings.length) {
    box.append(el('p', { className: 'status bad', textContent: 'This does not look like a save build 1.0.2.1 wrote (an edit may not load): ' + info.buildWarnings.join('; ') }));
  }
  box.append(el('p', { className: 'dim', textContent: '▶ marks the story save the game opens (the newest header time). Edits go there unless you pick another container.' }));
}

// --- tabs
document.querySelectorAll('.tabs button').forEach((b) => b.addEventListener('click', () => {
  document.querySelectorAll('.tabs button').forEach((x) => x.classList.toggle('on', x === b));
  document.querySelectorAll('.tab').forEach((t) => { t.hidden = t.id !== 't-' + b.dataset.tab; });
}));
const need = () => {
  if (!haveData) throw new Error('Pick the upstream editor page first (step 1).');
  if (!haveSaves) throw new Error('Pick your saves first (step 2).');
};

// --- missions
const STATE = { done: 'done', 'on offer': 'on offer', 'not yet': 'not yet', 'cut off': 'cut off' };
$('list-missions').addEventListener('click', () => withBusy('Listing the missions', async () => {
  need();
  const r = await run('missions', [], { json: true });
  if (r.code !== 0) { show(r); return; }
  const ms = JSON.parse(r.out);
  const dl = $('targets');
  dl.replaceChildren(...['chapter 2', 'chapter 3', 'chapter 4', 'chapter 5', 'end'].map((v) => el('option', { value: v })));
  const box = $('missions');
  box.replaceChildren();
  let ch = -1, t;
  for (const m of ms) {
    if (m.chapter !== ch) {
      ch = m.chapter;
      box.append(el('h3', { textContent: `Chapter ${ch}` }));
      t = el('table', { className: 'list' });
      box.append(t);
    }
    const title = m.title || `(unnamed ${m.kind})`;
    if (m.id) dl.append(el('option', { value: m.id, label: title }));
    const acts = el('td', { className: 'acts' });
    if (m.state === 'on offer') acts.append(el('button', { type: 'button', textContent: 'Complete', onclick: () => pick('complete', m.id || m.node) }));
    if (m.state !== 'done') acts.append(el('button', { type: 'button', textContent: 'Skip here', onclick: () => pick('skip', m.id || m.node) }));
    const notes = [];
    if (m.aheadRecord) notes.push('record only');
    if (m.state === 'not yet' && m.waits && m.waits.length) notes.push('waits for ' + m.waits.join(', '));
    t.append(el('tr', { className: 'st-' + m.state.replace(' ', '-') },
      el('td', { textContent: STATE[m.state] || m.state }), el('td', { textContent: title }),
      el('td', { className: 'mono', textContent: m.id }), el('td', { className: 'mono', textContent: m.node }),
      el('td', { className: 'dim', textContent: notes.join('; ') }), acts));
  }
  out(`${ms.length} missions listed.`);
}));
function pick(op, target) {
  $('op').value = op;
  $('target').value = target;
  storyOp();
  document.querySelector('.tabs button[data-tab="story"]').click();
  $('target').focus();
}

// --- story
function storyOp() {
  const op = $('op').value;
  document.querySelectorAll('.for-skip').forEach((e) => { e.hidden = op !== 'skip'; });
  document.querySelectorAll('.for-complete').forEach((e) => { e.hidden = op !== 'complete'; });
}
$('op').addEventListener('change', storyOp);
storyOp();
function story(apply) {
  return withBusy(apply ? 'Applying' : 'Working out the change', async () => {
    need();
    const op = $('op').value, target = $('target').value.trim();
    if (!target) throw new Error('Give a target: a mission id, title or node, "chapter N" or "end".');
    const a = [target, '--ending', $('ending').value, '--give', $('give').value];
    if ($('keep-ahead').checked) a.push('--keep-ahead');
    if (op === 'skip') {
      if ($('pass-target').checked) a.push('--pass-target');
      if ($('no-epilogue').checked) a.push('--no-epilogue');
      if ($('no-place').checked) a.push('--no-place');
    }
    if (op === 'complete' && $('code').value !== '') a.push('--code', $('code').value);
    const r = await run(op, a, { write: true, apply });
    show(r, apply);
    if (apply && r.code === 0) await afterWrite();
  });
}
$('story-preview').addEventListener('click', () => story(false));
$('story-apply').addEventListener('click', () => story(true));

// --- money
$('money-show').addEventListener('click', () => withBusy('Reading the money', async () => { need(); show(await run('money', [])); }));
function whoChanged() { $('add-stacks-row').hidden = $('who').value !== 'checking'; }
$('who').addEventListener('change', whoChanged);
whoChanged();
function money(rest, apply) {
  return withBusy(apply ? 'Applying' : 'Working out the change', async () => {
    need();
    const r = await run('money', rest, { write: true, apply });
    show(r, apply);
    if (apply && r.code === 0) await afterWrite();
  });
}
function setArgs() {
  const amount = $('amount').value.trim();
  if (!amount) throw new Error('Give an amount.');
  const a = ['set', $('who').value, amount];
  if ($('who').value === 'checking' && $('add-stacks').checked) a.push('--add-stacks');
  return a;
}
$('set-preview').addEventListener('click', () => { try { money(setArgs(), false); } catch (e) { out(e.message, 'bad'); } });
$('set-apply').addEventListener('click', () => { try { money(setArgs(), true); } catch (e) { out(e.message, 'bad'); } });
document.querySelectorAll('[data-money]').forEach((b) => b.addEventListener('click', () => {
  if (confirm(`${b.textContent}: apply to the copy in this tab? (Use Show money first to see the amounts.)`)) money(b.dataset.money.split(' '), true);
}));

// --- export / import
$('export').addEventListener('click', () => withBusy('Exporting', async () => {
  need();
  const r = await run('export', []);
  if (r.code !== 0) { show(r); return; }
  const name = ($('slot').value || 'story') + '.json';
  download(new TextEncoder().encode(r.out), name, 'application/json');
  out(`Exported to ${name} (downloaded).`);
}));
function importFile(apply) {
  return withBusy(apply ? 'Importing' : 'Comparing', async () => {
    need();
    const f = $('import-file').files[0];
    if (!f) throw new Error('Pick the edited JSON file.');
    await call('attach', 'import.json', await readFile(f));
    const r = await run('import', ['import.json'], { write: true, apply });
    show(r, apply);
    if (apply && r.code === 0) await afterWrite();
  });
}
$('import-preview').addEventListener('click', () => importFile(false));
$('import-apply').addEventListener('click', () => importFile(true));

// --- step 4
$('dl-orig').addEventListener('click', async () => {
  const r = await call('zip', 'original');
  if (r.error) { out(r.error, 'bad'); return; }
  download(r.zip, `${folder} ORIGINAL backup ${stamp()}.zip`, 'application/zip');
  origDownloaded = true;
  await afterWrite();
});
$('dl-edit').addEventListener('click', async () => {
  const r = await call('zip', 'edited');
  if (r.error) { out(r.error, 'bad'); return; }
  download(r.zip, `${folder} edited ${stamp()}.zip`, 'application/zip');
  out('Downloaded the edited folder. Close the game, then put the files over the folder you picked (or import the zip in VIctory).');
});
$('reset').addEventListener('click', async () => {
  if (!confirm('Drop every edit made in this tab?')) return;
  await call('reset');
  out('Edits dropped: the copy is the folder as you picked it.');
  await afterWrite();
});

// --- start: the data kept from a previous visit
(async () => {
  let files;
  try { files = await kept(); } catch (e) { /* no storage */ }
  if (files) {
    setStatus('data-status', 'Loading the data kept in this browser…');
    await useData(files, false);
  } else {
    setStatus('data-status', 'No data yet: pick the upstream editor page.');
  }
})();
