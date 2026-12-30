// The Library's dialogs (docs/design.md, "Library": Move, Delete, Delete for
// good, Rename the file, Add to collection; and the name dialogs of views and
// collections). Each shows exactly what will change first and runs only on
// a clear yes; a dialog answers what the person chose, and the Library sends
// it. Every dialog that deletes starts on Cancel.

import { h, setChildren } from '../../core/dom.js';
import { counted } from '../../core/format.js';
import { folderWords } from '../../frame/search.js';
import { openDialog } from '../../ui/dialog.js';
import { field } from '../../ui/field.js';
import { deleteDialog, moveDialog } from '../../ui/modeldialogs.js';
import { openPopover } from '../../ui/popover.js';
import { tickBox } from '../../ui/switch.js';

// Move or Delete is being read for its dialog: asked for again before it
// opens (the key pressed twice, a slow preview), it is asked once, so one
// dialog opens.
let asking = false;

// openMove shows Move (ui/modeldialogs.js) for the models body names
// (count of them), from the folders ranked for them (POST
// /api/models/places), and sends the move chosen. dest, when given, is
// chosen first (a drop on a folder). One model is named in the title, as
// its page names it. signal, aborted, closes it as Cancel does, or keeps it
// from opening; onClose hears it close, or not open, before a move is sent.
export async function openMove(app, { body, onClose = () => {}, ...opts }) {
  const to = await askMove(app, { body, ...opts }).finally(onClose);
  if (!to) return;
  try {
    await app.api.send('POST', '/api/models/move', { ...body, dest: to });
  } catch (err) {
    app.problem(err.message);
  }
}

// askMove answers the folder chosen in Move, or null.
async function askMove(app, { body, count, dest = null, picOf, folderWords, signal = null }) {
  if (asking) return null;
  asking = true;
  let ranked = [];
  let name;
  try {
    const one = count === 1 && body.ids?.length === 1 ? app.api.get(`/api/models/${body.ids[0]}`).then((m) => m.name, () => '') : null;
    try {
      ranked = (await app.api.send('POST', '/api/models/places', body)).folders ?? [];
    } catch (err) {
      if (signal?.aborted) return null;
      if (!dest) {
        app.problem(err.message);
        return null;
      }
    }
    name = await one;
  } finally {
    asking = false;
  }
  if (signal?.aborted) return null;
  const roots = app.stores.roots.get() ?? [];
  return moveDialog({
    title: name ? `Move ${name}` : `Move ${counted(count, 'model')}`,
    count,
    ranked,
    dest,
    place: folderWords,
    labels: roots.length > 1 ? roots.map((r) => r.label) : [],
    preview: (d) => app.api.send('POST', '/api/models/move/preview', { ...body, dest: d }),
    thumbOf: picOf,
    signal,
  });
}

// openDelete shows Delete, or Delete for good where files have no Recycle
// Bin (ui/modeldialogs.js), for the models body names, and sends the yes.
export async function openDelete(app, { body, picOf, nameOf = () => null, roots, driveOf }) {
  if (asking) return;
  asking = true;
  let p;
  try {
    p = await app.api.send('POST', '/api/models/delete/preview', body);
  } catch (err) {
    return app.problem(err.message);
  } finally {
    asking = false;
  }
  const first = p.models.find((m) => !m.stays) ?? p.models[0];
  // One model is named in the title, as its page names it.
  const name = p.models.length === 1 ? nameOf(p.models[0].id) ?? '' : '';
  const yes = await deleteDialog(p, { name, drive: first ? driveOf(first.folder.root) : '', place: (f) => folderWords(f, roots), roots, nameOf: (id) => nameOf(id) ?? '', thumbOf: picOf });
  if (!yes) return;
  try {
    await app.api.send('POST', '/api/models/delete', { ...body, confirm: p.confirm, forGood: yes.forGood });
  } catch (err) {
    app.problem(err.message);
  }
}

// openNameDialog asks for a name (a view's, a collection's): run(name)
// answers why it can't be used, or nothing once it is done.
export function openNameDialog({ title, label, value = '', action, run }) {
  const f = field({ words: label, value, check: (v) => (v.trim() ? '' : 'Type a name.') });
  const d = openDialog({
    title,
    width: 'confirm',
    body: [f.el],
    focus: f.input,
    action: { label: action, run: async () => {
      if (!f.validate()) return false;
      const why = await run(f.value.trim());
      if (why) {
        f.say(why);
        f.input.focus();
        return false;
      }
    } },
  });
  f.input.select();
  return d;
}

// openCollections is Add to collection: a 320 popover of the collections,
// each ticked where the models are in it already (known only of
// Favourites), then a field that makes one by the name typed. A choice
// answers in the control, with no message. onClose hears it close.
export function openCollections(app, { anchor, body, favourite = false, collections, onClose }) {
  const list = h('div', { class: 'collect-list scrolls', role: 'group', 'aria-label': 'Collections' });
  const said = h('p', { class: 'field-reason collect-reason selectable', hidden: true });
  const draw = (items) => setChildren(list, items.map((c) => {
    const b = tickBox({ words: c.name, checked: c.favourites && favourite, onchange: (on) => {
      app.api.send('POST', `/api/collections/${c.id}/${on ? 'add' : 'remove'}`, body).catch((err) => {
        b.input.checked = !on;
        said.hidden = false;
        said.textContent = err.message;
      });
    } });
    b.el.classList.add('collect-item');
    return b.el;
  }));
  draw(collections);
  const name = h('input', { class: 'field-input collect-new', type: 'text', placeholder: 'New collection', 'aria-label': 'New collection', autocomplete: 'off' });
  name.addEventListener('keydown', async (ev) => {
    if (ev.key !== 'Enter' || ev.isComposing || !name.value.trim()) return;
    ev.preventDefault();
    try {
      const c = await app.api.send('POST', '/api/collections', { name: name.value.trim() });
      await app.api.send('POST', `/api/collections/${c.id}/add`, body);
      name.value = '';
      said.hidden = true;
      draw([...collections.filter((x) => x.id !== c.id), c]);
      list.lastChild?.querySelector('input')?.setAttribute('checked', '');
      if (list.lastChild) list.lastChild.querySelector('input').checked = true;
    } catch (err) {
      said.hidden = false;
      said.textContent = err.message;
    }
  });
  return openPopover(h('div', { class: 'collect' }, list, h('div', { class: 'collect-foot' }, name, said)), { anchor, label: 'Add to collection', width: 320, onClose });
}

const RENAME_TIP = 'Renames the file on disk';

// renameField is Rename the file: a field in mono drawn where the name is,
// the stem selected, the extension after it in --muted, "Renames the file on
// disk" in its tooltip. Enter renames, Esc puts it back, and it closes when
// focus leaves it; a name that can't be used says why under it.
export function renameField(app, m, { done }) {
  const dot = m.file.lastIndexOf('.');
  const stem = dot > 0 ? m.file.slice(0, dot) : m.file;
  const ext = dot > 0 ? m.file.slice(dot) : '';
  const input = h('input', { class: 'rename-input', type: 'text', value: stem, 'aria-label': `New name for ${m.file}`, 'data-tip': RENAME_TIP,
    spellcheck: 'false', autocomplete: 'off' });
  const reason = h('span', { class: 'rename-reason selectable', role: 'alert', hidden: true });
  const el = h('span', { class: 'rename' }, input, h('span', { class: 'rename-ext' }, ext), reason);
  let sending = false;
  let closed = false;
  const close = (renamed) => {
    if (closed) return;
    closed = true;
    done(renamed);
  };
  input.addEventListener('keydown', async (ev) => {
    ev.stopPropagation();
    if (ev.key === 'Escape') {
      ev.preventDefault();
      close(false);
    } else if (ev.key === 'Enter' && !ev.isComposing) {
      ev.preventDefault();
      if (sending) return;
      const name = input.value.trim();
      if (!name || name === stem) return close(false);
      sending = true;
      try {
        await app.api.send('POST', `/api/models/${m.id}/rename`, { name: name + ext });
        close(true);
      } catch (err) {
        input.setAttribute('aria-invalid', 'true');
        reason.textContent = err.message;
        reason.hidden = false;
        // The reason takes the tooltip's place under the field, which would
        // cover it.
        delete input.dataset.tip;
      } finally {
        sending = false;
      }
    }
  });
  input.addEventListener('input', () => {
    input.removeAttribute('aria-invalid');
    reason.hidden = true;
    input.dataset.tip = RENAME_TIP;
  });
  input.addEventListener('blur', () => {
    // Drawn again on another element, the field goes in again and takes
    // focus back: a blur only while it is still in the page closes it.
    setTimeout(() => {
      if (!sending && input.isConnected && document.activeElement !== input && document.hasFocus()) close(false);
    });
  });
  return { el, input, focus: () => {
    input.focus({ preventScroll: true });
    input.setSelectionRange(0, input.value.length);
  } };
}
