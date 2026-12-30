// The add box's Folder on this PC (docs/design.md, "The add box"): Choose a
// folder… opens Windows' folder dialog; the well then shows the folder, what
// a first look finds in it and why it can't be added, if it can't, before
// Add as a library folder. Nothing is copied: the folder joins the library
// where it is, and its scan shows in the Library. The page names a folder
// by the pick the server gave, never by its path.

import { ApiError } from '../../core/api.js';
import { h, setChildren, setText } from '../../core/dom.js';
import { bytes, count } from '../../core/format.js';
import { route } from '../../frame/routes.js';
import { button, setBusy, setDisabled } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { facts } from '../../ui/rows.js';
import { stateShape } from '../../ui/states.js';
import { tag } from '../../ui/tag.js';

const LAYOUTS = { comfyui: 'ComfyUI', forge: 'Forge' };

// lookWords is what a first look found: {facts, layout}, "About 40 models"
// and "61 GB", and the layout it has, for a tag ("Forge").
export function lookWords(l) {
  const found = l.models === 0 ? ['No models found at a first look'] : [`About ${count(l.models)} ${l.models === 1 ? 'model' : 'models'}`, bytes(l.size)];
  return { facts: found, layout: LAYOUTS[l.layout] ?? '' };
}

// folderTab(app, {done}) answers {el}; done() hears the folder added.
export function folderTab(app, { done }) {
  let look = null; // the last look's answer
  const words = h('p', { class: 'add-hint' }, 'Adds a folder where it is. Nothing is copied or moved.');
  const path = h('p', { class: 'add-folder-path mono selectable' });
  const found = h('div', { class: 'add-folder-found' });
  const why = h('p', { class: 'add-folder-why' });
  const chooseBtn = button('Choose a folder…', { kind: 'main', onclick: () => choose() });
  const againBtn = button('Choose another folder…', { kind: 'pill', onclick: () => choose() });
  const addBtn = button('Add as a library folder', { kind: 'main', onclick: () => add() });
  const foot = h('div', { class: 'add-folder-foot' });
  const shown = h('div', { class: 'add-folder-shown' }, h('div', { class: 'add-folder-head' }, icon('folder'), path), found, why);
  const el = h('div', { class: 'add-pane add-folder-pane' });

  function draw() {
    el.classList.toggle('is-start', !look);
    if (!look) {
      setChildren(foot, [chooseBtn]);
      return setChildren(el, [words, foot]);
    }
    setText(path, look.path);
    const w = lookWords(look);
    found.replaceChildren(...(look.refused ? [] : [facts(w.facts), w.layout ? tag(w.layout) : null].filter(Boolean)));
    found.hidden = Boolean(look.refused);
    why.replaceChildren(...(look.refused ? [stateShape('needs-you'), h('span', null, look.refused.message)] : []));
    why.hidden = !look.refused;
    setDisabled(addBtn, Boolean(look.refused), 'Choose another folder');
    setChildren(foot, [h('span', { class: 'add-gap' }), againBtn, addBtn]);
    setChildren(el, [shown, foot]);
  }

  async function choose() {
    const b = look ? againBtn : chooseBtn;
    setBusy(b, true);
    try {
      const got = await app.api.send('POST', '/api/roots/look', { dialog: true });
      if (!got) return; // cancelled
      look = got;
      draw();
      (look.refused ? againBtn : addBtn).focus({ preventScroll: true });
    } catch (err) {
      app.problem(err instanceof ApiError ? err.message : 'The folder couldn’t be read.');
    } finally {
      setBusy(b, false);
    }
  }

  async function add() {
    if (!look?.pick) return;
    setBusy(addBtn, true);
    try {
      const root = await app.api.send('POST', '/api/roots', { pick: look.pick });
      look = null;
      draw();
      done();
      app.go(route('library', { item: 'folder', root: root.id, path: '' }));
    } catch (err) {
      // A pick too old, or a folder added elsewhere since: looked at again.
      app.problem(err instanceof ApiError ? err.message : 'The folder couldn’t be added.', [{ label: 'Choose it again', run: () => choose() }]);
    } finally {
      setBusy(addBtn, false);
    }
  }

  draw();
  return { el };
}
