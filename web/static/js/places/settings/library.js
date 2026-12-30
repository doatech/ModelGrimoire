// Settings › Library (docs/design.md, "Settings"; the Settings board; spec.md
// § 11, Library): the library folders, a row each with its path cut on one
// line, what it holds in two columns, Main or Make main and its More; how
// new models are filed; the folders remembered per kind and base, and those
// hidden from the library, each box only while it holds one; and ComfyUI's
// installs and model paths. The folders are the database's,
// changed through their own routes; the rest are settings.

import { ApiError } from '../../core/api.js';
import { h, setText } from '../../core/dom.js';
import { throttle } from '../../core/schedule.js';
import { button, iconButton } from '../../ui/button.js';
import { confirmDialog, openDialog } from '../../ui/dialog.js';
import { field } from '../../ui/field.js';
import { keepFocus } from '../../ui/focus.js';
import { icon } from '../../ui/icons.js';
import { openMenu } from '../../ui/menu.js';
import { facts, setFacts } from '../../ui/rows.js';
import { showSnippet } from '../../ui/snippet.js';
import { onStage } from '../../ui/stage.js';
import { tag } from '../../ui/tag.js';
import { choiceRow, folderRow, switchRow } from './fields.js';
import { addButton, group, noneRow, pathLine, row } from './rows.js';
import { foundWhat, holds, placeWords, rememberedName } from './words.js';

const enc = encodeURIComponent;
const norm = (p) => String(p ?? '').replace(/[\\/]+$/, '').toLowerCase();

export const LAYOUTS = [{ value: 'comfyui', label: 'ComfyUI' }, { value: 'forge', label: 'Forge or A1111' }];

// librarySection builds the section; it answers {groups, update, read,
// destroy}.
export function librarySection(app) {
  const offs = [];
  const roots = () => app.stores.roots.get() ?? [];
  let tree = new Map(); // root id → {count, size}

  // ── Library folders ──────────────────────────────────────────────
  const folderRows = new Map(); // root id → its row
  const add = addButton('Add a folder', () => addFolder());
  const foldersGroup = group('Library folders', [], { foot: add });
  const addLine = row({ cls: 'settings-row-line' }); // a refused folder says why here
  async function addFolder() {
    addLine.say('');
    try {
      const r = await app.api.send('POST', '/api/roots', { dialog: true });
      if (r) app.stores.roots.update((list) => (list ?? []).some((x) => x.id === r.id) ? list : [...(list ?? []), r]);
    } catch (err) {
      addLine.say(err.message);
      drawFolders();
    }
  }

  function rootRow(root) {
    const label = h('span', { class: 'settings-row-name' });
    const path = pathLine('settings-row-hint');
    const holdsEl = h('span', { class: 'settings-holds settings-folder-holds' });
    const main = tag('Main');
    const makeMain = button('Make main', { small: true, onclick: () => patch(root.id, { main: true }, x) });
    const more = iconButton('more', `More: rename, move, remove ${root.label}`, { 'aria-haspopup': 'menu', onclick: () => folderMenu(x, more) });
    // Main and Make main share a slot as wide as the wider, so every
    // folder's figures stand in the same columns.
    const r = row({ lead: h('span', { class: 'settings-lead' }, icon('folder', 16)), end: [holdsEl, h('span', { class: 'settings-main-slot' }, main, makeMain), more] });
    r.el.querySelector('.settings-row-words').replaceChildren(label, path.el);
    const x = { root, r, label, path, holdsEl, main, makeMain, more };
    return x;
  }
  function drawFolders() {
    const list = roots();
    for (const id of [...folderRows.keys()]) if (!list.some((r) => r.id === id)) folderRows.delete(id);
    list.forEach((root) => {
      if (!folderRows.has(root.id)) folderRows.set(root.id, rootRow(root));
      const x = folderRows.get(root.id);
      x.root = root;
      setText(x.label, root.label);
      x.path.set(root.path);
      const t = tree.get(root.id);
      setFacts(x.holdsEl, t ? holds(t.count, t.size) : []);
      x.main.hidden = !root.main;
      // Make main once it is main hands focus to its More (frontend.md).
      if (root.main && document.activeElement === x.makeMain) x.more.focus();
      x.makeMain.hidden = root.main;
      x.more.setAttribute('aria-label', `More: rename, move, remove ${root.label}`);
      x.more.dataset.tip = 'More';
    });
    const rows = list.map((r) => folderRows.get(r.id).r);
    foldersGroup.set(list.length ? [...rows, ...(addLine.reason.hidden ? [] : [addLine])] : [noneRow('No library folders yet. Add the folder your models are in.'), ...(addLine.reason.hidden ? [] : [addLine])]);
  }

  async function patch(id, body, x) {
    x?.r.say('');
    try {
      await app.api.send('PATCH', `/api/roots/${enc(id)}`, body);
    } catch (err) {
      if (x) x.r.say(err.message);
      else app.problem(err.message);
    }
  }

  function folderMenu(x, anchor) {
    const list = roots();
    const i = list.findIndex((r) => r.id === x.root.id);
    openMenu([
      [{ label: 'Rename…', run: () => renameFolder(x) }],
      [
        { label: 'Move up', disabled: i <= 0, why: 'It is first already.', run: () => patch(x.root.id, { position: i - 1 }, x) },
        { label: 'Move down', disabled: i >= list.length - 1, why: 'It is last already.', run: () => patch(x.root.id, { position: i + 1 }, x) },
      ],
      [{ label: 'Remove…', danger: true, run: () => removeFolder(x) }],
    ], { anchor, label: `${x.root.label} menu` });
  }

  function renameFolder(x) {
    const f = field({ words: 'Name', value: x.root.label, check: (v) => (v.trim() ? '' : 'Type a name.') });
    const dlg = openDialog({
      title: `Rename ${x.root.label}`,
      line: 'The name the app shows for this folder. Its folder on disk keeps its own.',
      body: [f.el],
      width: 'form',
      returnTo: x.more,
      action: { label: 'Rename', run: async () => {
        if (!f.validate()) return false;
        try {
          await app.api.send('PATCH', `/api/roots/${enc(x.root.id)}`, { label: f.value.trim() });
          return true;
        } catch (err) {
          f.say(err.message);
          return false;
        }
      } },
    });
    return dlg;
  }

  async function removeFolder(x) {
    const t = tree.get(x.root.id);
    const yes = await confirmDialog({
      title: `Remove ${x.root.label} from the library?`,
      line: `Its files stay where they are${t?.count ? `: its ${holds(t.count, t.size).join(', ')} leave the library` : ''}, and downloads aimed there need a folder again.`,
      yes: 'Remove',
      returnTo: x.more,
    });
    if (!yes) return;
    const list = roots();
    const at = list.findIndex((r) => r.id === x.root.id);
    try {
      await app.api.send('DELETE', `/api/roots/${enc(x.root.id)}`);
      app.stores.roots.set(list.filter((r) => r.id !== x.root.id));
      // Focus goes to the folder in its place, else Add a folder.
      const next = roots()[Math.min(at, roots().length - 1)];
      (next ? folderRows.get(next.id)?.more : add)?.focus();
    } catch (err) {
      x.r.say(err.message);
    }
  }

  // ── Filing new models ────────────────────────────────────────────
  const layout = choiceRow(app, { group: 'library', key: 'layout', name: 'Folder layout', hint: 'Which folder each kind of model goes in.', options: LAYOUTS });
  const bases = switchRow(app, { group: 'library', key: 'baseSubfolders', name: 'A folder for each base model', hint: 'New downloads go into SDXL, Flux, Pony and so on, inside their kind’s folder.' });
  const workflows = folderRow(app, { group: 'pictures', key: 'workflowsFolder', name: 'Workflows folder', hint: 'Where a workflow is saved after pointing it at your files.' });
  const filing = group('Filing new models', [layout.row, bases.row, workflows.row]);

  // ── Remembered and hidden folders ────────────────────────────────
  let remembered = null; // GET /api/destinations' items
  let hidden = null; // GET /api/hidden-folders' folders
  const rememberedGroup = group('Remembered folders', []);
  const hiddenGroup = group('Hidden folders', []);
  rememberedGroup.el.hidden = true;
  hiddenGroup.el.hidden = true;
  const labelOf = (id) => roots().find((r) => r.id === id)?.label ?? id;
  const keyOf = (d) => `${d.kind}\u0000${d.base}`;
  const rememberedRows = new Map();
  const hiddenRows = new Map();
  function drawRemembered() {
    if (!remembered) return;
    const rows = remembered.map((d) => {
      const k = keyOf(d);
      if (!rememberedRows.has(k)) {
        const where = h('span', { class: 'settings-place mono' });
        const forget = button('Forget', { kind: 'ghost', small: true, onclick: () => forgetFolder(d, forget) });
        rememberedRows.set(k, { r: row({ end: [where, forget], cls: 'settings-row-short' }), where, forget });
      }
      const x = rememberedRows.get(k);
      setText(x.r.nameEl, rememberedName(d, app.stores.kinds.get()));
      x.r.nameEl.classList.add('is-plain');
      setText(x.where, placeWords(labelOf(d.folder.root), d.folder.path));
      x.forget.setAttribute('aria-label', `Forget where ${x.r.nameEl.textContent} go`);
      return x.r;
    });
    rememberedGroup.el.hidden = !rows.length;
    rememberedGroup.set(rows);
  }
  function drawHidden() {
    if (!hidden) return;
    const rows = hidden.map((f) => {
      const k = `${f.root}/${f.path}`;
      if (!hiddenRows.has(k)) {
        const again = button('Show again', { kind: 'ghost', small: true, onclick: () => showAgain(f, again) });
        const r = row({ end: again, mono: true, cls: 'settings-row-short' });
        hiddenRows.set(k, { r, again });
      }
      const x = hiddenRows.get(k);
      setText(x.r.nameEl, placeWords(labelOf(f.root), f.path));
      x.again.setAttribute('aria-label', `Show ${x.r.nameEl.textContent} again`);
      return x.r;
    });
    hiddenGroup.el.hidden = !rows.length;
    hiddenGroup.set(rows);
  }
  // A list the page holds is read again before it is sent back whole.
  async function forgetFolder(d, btn) {
    try {
      const now = (await app.api.get('/api/destinations')).items ?? [];
      const got = await app.api.send('PUT', '/api/destinations', { items: now.filter((x) => keyOf(x) !== keyOf(d)) });
      remembered = got.items ?? [];
      rememberedRows.delete(keyOf(d));
      handOn(rememberedGroup, () => drawRemembered());
    } catch (err) {
      rememberedRows.get(keyOf(d))?.r.say(err.message);
      btn.focus();
    }
  }
  async function showAgain(f, btn) {
    const k = (x) => `${x.root}/${x.path}`;
    try {
      const now = (await app.api.get('/api/hidden-folders')).folders ?? [];
      const got = await app.api.send('PUT', '/api/hidden-folders', { folders: now.filter((x) => k(x) !== k(f)) });
      hidden = got.folders ?? [];
      hiddenRows.delete(k(f));
      handOn(hiddenGroup, () => drawHidden());
    } catch (err) {
      hiddenRows.get(k(f))?.r.say(err.message);
      btn.focus();
    }
  }
  // handOn draws group g's list again with a row gone: focus goes to the
  // button of the row now in its place, else the one before; with none
  // left the box goes, and focus to the control in its place on the page.
  function handOn(g, draw) {
    const at = [...g.box.querySelectorAll('button')].indexOf(document.activeElement);
    keepFocus(foldersGroup.el.parentElement ?? foldersGroup.el, draw, add);
    const left = [...g.box.querySelectorAll('button')];
    if (at >= 0 && left.length) left[Math.min(at, left.length - 1)].focus();
  }

  // ── ComfyUI (not drawn) ──────────────────────────────────────────
  let installs = null; // GET /api/comfy/installs' items
  let snippets = null; // GET /api/comfy/snippets
  const comfyGroup = group('ComfyUI', [], { hint: 'Installs found on this PC, and the library folders ComfyUI doesn’t read.' });
  const installRows = new Map();
  const snippetRows = new Map();
  function drawComfy() {
    const list = roots();
    const found = (installs ?? []).filter((i) => !list.some((r) => norm(r.path) === norm(i.path)));
    const rows = found.map((i) => {
      if (!installRows.has(i.id)) {
        const addIt = button('Add', { small: true, 'aria-label': `Add ${i.path} as a library folder`, onclick: async () => {
          x.r.say('');
          try {
            const r = await app.api.send('POST', '/api/roots', { install: i.id });
            app.stores.roots.update((l) => ((l ?? []).some((y) => y.id === r.id) ? l : [...(l ?? []), r]));
            // Its row goes: focus goes to the library folder it became.
            if ([addIt, document.body].includes(document.activeElement)) folderRows.get(r.id)?.more.focus();
          } catch (err) {
            x.r.say(err instanceof ApiError ? err.message : 'It couldn’t be added.');
          }
        } });
        const x = { r: row({ name: i.path, end: addIt, mono: true }) };
        // What it is, as a tag, then what it holds.
        x.r.hintEl.replaceChildren(tag(foundWhat({ install: i })), facts(holds(i.models, i.size)));
        x.r.hintEl.classList.add('settings-found');
        x.r.hintEl.hidden = false;
        installRows.set(i.id, x);
      }
      return installRows.get(i.id).r;
    });
    // Folders ComfyUI doesn't read, only where there is a ComfyUI to tell.
    const unread = snippets && (snippets.files?.length || snippets.items?.some((s) => s.reads)) ? snippets.items.filter((s) => !s.reads) : [];
    for (const s of unread) {
      if (!snippetRows.has(s.root)) {
        const show = button('Show the snippet', { small: true, onclick: () => showSnippet(app, s.root, { returnTo: show }) });
        snippetRows.set(s.root, { r: row({ end: show, hint: 'Not in ComfyUI’s model paths' }), show });
      }
      const x = snippetRows.get(s.root);
      setText(x.r.nameEl, labelOf(s.root));
      x.show.setAttribute('aria-label', `Show the snippet for ${labelOf(s.root)}`);
      rows.push(x.r);
    }
    comfyGroup.el.hidden = rows.length === 0;
    comfyGroup.set(rows);
  }

  // ── Reads ────────────────────────────────────────────────────────
  async function readTree() {
    try {
      tree = new Map(((await app.api.get('/api/tree')).items ?? []).map((r) => [r.id, r]));
    } catch {
      // The counts say nothing they can't read.
    }
    drawFolders();
  }
  async function readLists() {
    const [d, f] = await Promise.allSettled([app.api.get('/api/destinations'), app.api.get('/api/hidden-folders')]);
    if (d.status === 'fulfilled') remembered = d.value.items ?? [];
    if (f.status === 'fulfilled') hidden = f.value.folders ?? [];
    drawRemembered();
    drawHidden();
  }
  async function readComfy() {
    const [i, s] = await Promise.allSettled([app.api.get('/api/comfy/installs'), app.api.get('/api/comfy/snippets')]);
    if (i.status === 'fulfilled') installs = i.value.items ?? [];
    if (s.status === 'fulfilled') snippets = s.value;
    drawComfy();
  }
  const treeLater = throttle(readTree, 1000);
  const comfyLater = throttle(readComfy, 1000);
  for (const name of ['library.changed', 'models.changed', 'models.removed']) offs.push(app.on(name, () => treeLater()));
  offs.push(app.on('loaded', () => {
    readTree();
    readLists();
    readComfy();
  }));
  offs.push(app.stores.roots.subscribe(() => {
    drawFolders();
    treeLater();
    readLists();
    comfyLater();
  }));
  offs.push(app.stores.kinds.subscribe(drawRemembered));
  // The snippet's dialog may have been pasted from: read again once it closes.
  offs.push(onStage((open) => !open && snippets && comfyLater()));

  drawFolders();
  comfyGroup.el.hidden = true;
  return {
    groups: [foldersGroup.el, filing.el, rememberedGroup.el, hiddenGroup.el, comfyGroup.el],
    hears: ['settings'],
    update() {
      layout.update();
      bases.update();
      workflows.update();
      // The layout names the folders: ComfyUI's paths may read others now.
      comfyLater();
    },
    read() {
      readTree();
      readLists();
      readComfy();
    },
    destroy: () => offs.forEach((f) => f()),
  };
}
