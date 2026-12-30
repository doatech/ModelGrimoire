// Export and Restore (docs/design.md, "Settings", Restore; spec.md § 10).
// Export asks where in the window's save dialog and runs as a job; its
// Activity entry says where it went. Restore reads an export chosen in the
// browser's file dialog or dropped on the window and shows what it would do
// before doing it, in a 720 dialog: a sentence, then "Changes here", a row
// for each model it changes with a tag for each change, and "Not in your library", a box each to tick
// for download, none ticked, the head's box ticking every one that can be.
// One the export says was linked manually is left out of that box and asks
// first when ticked. The main button names what applying does. While open
// it is read again as models change; a restore the library changed under is
// shown again as it is now, its ticks kept.

import { ApiError } from '../../core/api.js';
import { h, setText } from '../../core/dom.js';
import { bytes, count } from '../../core/format.js';
import { openDialog } from '../../ui/dialog.js';
import { stateShape } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { tag } from '../../ui/tag.js';
import { changeTags, missingWords, pageFileWords, restoreLabel, restoreSentence } from './words.js';

const MAX = 32 * 1024 * 1024;

let asked = 0; // files read, numbered: an earlier one's answer is dropped
let shown = null; // the Restore dialog open

// openRestore reads file (a File) and shows what restoring it would do.
export async function openRestore(app, file, { returnTo = document.activeElement } = {}) {
  const mine = ++asked;
  let text = '';
  let refused = '';
  let p = null;
  let changed = false;
  // Model events from now on read it again, so one heard while the first
  // read is on its way isn't missed.
  const offs = ['models.changed', 'models.removed'].map((n) => app.on(n, () => (changed = true)));
  try {
    if (file.size > MAX) throw new ApiError(413, 'too_large', 'The file is larger than 32 MB, the most an export can be.');
    text = await file.text();
    p = await app.api.send('POST', '/api/restore/preview', text, { raw: true });
  } catch (err) {
    refused = err instanceof ApiError ? err.message : `${file.name} couldn’t be read.`;
  } finally {
    offs.forEach((f) => f());
  }
  if (mine !== asked) return;
  shown?.close();
  shown = refused ? showRefused(app, file, refused, returnTo) : showRestore(app, { file, text, p, returnTo, again: changed });
}

function showRefused(app, file, refused, returnTo) {
  return openDialog({
    title: `Restore from ${file.name}`,
    line: `This file can’t be restored: ${refused.replace(/\.$/, '')}. Nothing was changed.`,
    width: 'restore',
    returnTo,
    cancel: 'Close',
    action: { label: 'Choose another file…', run: () => {
      pickExport(app, returnTo);
      return true;
    } },
    onClose: () => (shown = null),
  });
}

function showRestore(app, { file, text, p, returnTo, again }) {
  let preview = p;
  const ticks = new Set(); // the n of each model ticked for download
  let readNo = 0;
  const changedLine = h('p', { class: 'restore-changed', role: 'status', hidden: true });
  const all = tickBox({ words: '', label: 'Tick every model that can be downloaded' });
  all.el.classList.add('restore-all');
  const changesHead = h('div', { class: 'group-head restore-head' }, h('span', { class: 'group-title' }, 'Changes here'), h('span', { class: 'group-count' }));
  const missingHead = h('div', { class: 'group-head restore-head' }, all.el, h('span', { class: 'group-title' }, 'Not in your library'), h('span', { class: 'group-count' }));
  const changesList = h('div', { class: 'restore-rows', role: 'list', 'aria-label': 'Changes here' });
  const missingList = h('div', { class: 'restore-rows', role: 'list', 'aria-label': 'Not in your library' });
  const changesPart = h('div', { class: 'restore-part' }, changesHead, changesList);
  const missingPart = h('div', { class: 'restore-part' }, missingHead, missingList);
  const made = new Map(); // a missing model's n → its row, kept so a box keeps focus

  const canTick = () => (preview.missing ?? []).filter((m) => m.to);
  // The box for all leaves out those linked manually: each is asked about.
  const canAll = () => canTick().filter((m) => !m.linked);
  const nothing = () => !(preview.changes?.length || preview.collections?.length || preview.missing?.length);

  const dlg = openDialog({
    title: `Restore from ${file.name}`,
    line: restoreSentence(preview),
    body: [changedLine, changesPart, missingPart],
    summary: 'Restore only adds: nothing here is cleared, and no model leaves a collection.',
    width: 'restore',
    returnTo,
    action: { label: restoreLabel(preview, 0), run: apply },
    onClose: () => {
      offs.forEach((f) => f());
      if (shown === dlg) shown = null;
    },
  });
  const line = dlg.el.querySelector('.dialog-line');

  // A change's row: its file's name over its folder, and at the right a tag
  // for each change, one that replaces the person's own note or mark with
  // needs-you's shape and edge.
  function changeRow(c) {
    const tags = changeTags(c).map((t) => {
      const el = tag(t.words, { state: t.replaces ? 'needs-you' : '' });
      if (t.replaces) {
        el.classList.add('restore-replaces');
        el.dataset.tip = 'Replaces yours';
        el.append(h('span', { class: 'visually-hidden' }, ', replaces yours'));
      }
      return el;
    });
    return h('div', { class: 'row restore-row', role: 'listitem' },
      h('span', { class: 'restore-words' }, h('span', { class: 'row-name' }, c.name), h('span', { class: 'restore-what' }, c.place.replace('/', ' › ').replaceAll('/', ' / '))),
      h('span', { class: 'restore-tags' }, ...tags));
  }
  function missingRow(m) {
    if (!made.has(m.n)) {
      const box = tickBox({ label: `Download ${m.title || m.file}` });
      box.input.dataset.n = String(m.n);
      box.input.classList.add('restore-tick');
      const el = h('div', { class: 'row restore-row', role: 'listitem' }, box.el,
        h('span', { class: 'restore-words' }, h('span', { class: 'row-name' }), h('span', { class: 'restore-what' })),
        h('span', { class: 'row-size' }));
      made.set(m.n, { el, box });
    }
    const x = made.get(m.n);
    x.box.input.checked = ticks.has(m.n);
    x.box.input.disabled = !m.to;
    x.el.classList.toggle('is-dimmed', !m.to);
    setText(x.el.querySelector('.row-name'), m.title || m.file);
    const what = x.el.querySelector('.restore-what');
    what.replaceChildren(...(!m.to || m.linked ? [stateShape('needs-you', { size: 12 })] : []), missingWords(m));
    what.classList.toggle('is-why', !m.to || Boolean(m.linked));
    setText(x.el.querySelector('.row-size'), m.to && !m.linked ? bytes(m.size) : '');
    return x.el;
  }

  function draw() {
    setText(line, restoreSentence(preview));
    const changes = preview.changes ?? [];
    const missing = preview.missing ?? [];
    for (const n of [...ticks]) if (!canTick().some((m) => m.n === n)) ticks.delete(n);
    for (const n of [...made.keys()]) if (!missing.some((m) => m.n === n)) made.delete(n);
    changesPart.hidden = !changes.length;
    setText(changesHead.querySelector('.group-count'), count(changes.length));
    changesList.replaceChildren(...changes.map(changeRow));
    missingPart.hidden = !missing.length;
    setText(missingHead.querySelector('.group-count'), count(missing.length));
    // Kept rows in order, so a box keeps its focus.
    const rows = missing.map(missingRow);
    rows.forEach((el, i) => {
      if (missingList.children[i] !== el) missingList.insertBefore(el, missingList.children[i] ?? null);
    });
    while (missingList.children.length > rows.length) missingList.lastChild.remove();
    const can = canAll();
    all.input.disabled = can.length === 0;
    all.input.checked = can.length > 0 && can.every((m) => ticks.has(m.n));
    all.input.indeterminate = !all.input.checked && can.some((m) => ticks.has(m.n));
    dlg.setAction(restoreLabel(preview, ticks.size), nothing(), 'This export holds nothing to change here.');
    const cancel = dlg.el.querySelector('.dialog-cancel');
    setText(cancel, nothing() ? 'Close' : 'Cancel');
  }

  missingList.addEventListener('change', async (ev) => {
    const box = ev.target.closest('.restore-tick');
    if (!box) return;
    const n = Number(box.dataset.n);
    const m = (preview.missing ?? []).find((x) => x.n === n);
    let on = box.checked;
    if (on && m?.linked) {
      // Not ticked until the person says yes to the other file.
      box.checked = false;
      on = await askPageFile(m, box);
      if (!on) return;
    }
    if (on) ticks.add(n);
    else ticks.delete(n);
    draw();
  });
  all.input.addEventListener('change', () => {
    for (const m of canAll()) {
      if (all.input.checked) ticks.add(m.n);
      else ticks.delete(m.n);
    }
    draw();
  });

  // readAgain asks for the preview again: after models changed, or a
  // restore refused as stale, which says what changed.
  async function readAgain(stale = false) {
    const no = ++readNo;
    try {
      const next = await app.api.send('POST', '/api/restore/preview', text, { raw: true });
      if (no !== readNo || !dlg.el.isConnected) return;
      preview = next;
      if (stale) {
        setText(changedLine, 'Your library changed since this was shown, so nothing was restored. This is what Restore would do now; your ticks are kept.');
        changedLine.hidden = false;
      }
      const focused = document.activeElement;
      draw();
      // A box whose model went hands focus to the one in its place.
      if (focused && !focused.isConnected) (missingList.querySelector('.restore-tick:not(:disabled)') ?? dlg.el.querySelector('.dialog-cancel'))?.focus();
    } catch {
      // It stays as it was shown.
    }
  }
  let timer = 0;
  const later = () => {
    clearTimeout(timer);
    timer = setTimeout(() => readAgain(), 500);
  };
  const offs = ['models.changed', 'models.removed'].map((n) => app.on(n, later));
  offs.push(() => clearTimeout(timer));

  async function apply() {
    if (nothing()) return true;
    const download = [...ticks].sort((a, b) => a - b);
    // Those linked manually were each said yes to as they were ticked.
    const other = download.filter((n) => (preview.missing ?? []).some((m) => m.n === n && m.linked));
    try {
      await app.api.send('POST', '/api/restore', { confirm: preview.confirm, download, other });
      return true;
    } catch (err) {
      if (err instanceof ApiError && err.code === 'stale') {
        await readAgain(true);
        return false;
      }
      setText(changedLine, err.message);
      changedLine.hidden = false;
      return false;
    }
  }

  draw();
  // The main button has focus: what applying does, said on it.
  (nothing() ? dlg.el.querySelector('.dialog-cancel') : dlg.action)?.focus();
  if (again) readAgain();
  return dlg;
}

// askPageFile asks the second question of a model linked manually: a 520
// dialog naming both files, Download that file, then Cancel, which has
// focus.
function askPageFile(m, returnTo) {
  return new Promise((resolve) => {
    let yes = false;
    openDialog({
      title: 'Download the file from its page?',
      line: `${pageFileWords(m)} It downloads under its own name and replaces no file here.`,
      deletes: true,
      action: { label: 'Download that file', run: () => (yes = true) },
      returnTo,
      onClose: () => resolve(yes),
    });
  });
}

// pickExport asks for an export in the browser's file dialog: the page
// reads the file and sends its bytes, never its path.
export function pickExport(app, returnTo) {
  const input = h('input', { type: 'file', accept: '.json,application/json', class: 'restore-file' });
  input.hidden = true;
  input.addEventListener('change', () => {
    const f = input.files?.[0];
    input.remove();
    if (f) openRestore(app, f, { returnTo });
  });
  input.addEventListener('cancel', () => input.remove());
  document.body.append(input);
  input.click();
}

// exportLibrary asks where in the save dialog; it runs as a job whose
// Activity entry says where it went. A second press waits for the first.
let exporting = null;
export function exportLibrary(app, r) {
  if (exporting) return exporting;
  r?.say('');
  exporting = (async () => {
    try {
      await app.api.send('POST', '/api/export', { dialog: true });
    } catch (err) {
      if (r) r.say(err.message);
      else app.problem(err.message);
    } finally {
      exporting = null;
    }
  })();
  return exporting;
}
