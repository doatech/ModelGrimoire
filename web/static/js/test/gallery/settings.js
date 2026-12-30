// Settings' rows as the places draw them (docs/design.md, "Settings" and
// "First run"): a library folder with its path cut in the middle and its
// figures in columns, an install found with its tag and facts, a rule with
// its figure, a key saved here with done's tick, and a Restore row's tags,
// one replacing the person's own; and a row and a box Find a setting chose,
// washed. Built from the real rows with fixed data.

import { h } from '../../core/dom.js';
import { button } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { facts, setFacts } from '../../ui/rows.js';
import { stateShape } from '../../ui/states.js';
import { toggle } from '../../ui/switch.js';
import { tag } from '../../ui/tag.js';
import { group, pathLine, row } from '../../places/settings/rows.js';
import { free, stack } from './gallery.js';

function folderRow(label, path, holds, main) {
  const p = pathLine('settings-row-hint');
  p.set(path);
  const figures = h('span', { class: 'settings-holds settings-folder-holds' });
  setFacts(figures, holds);
  const r = row({ lead: h('span', { class: 'settings-lead' }, icon('folder', 16)),
    end: [figures, h('span', { class: 'settings-main-slot' }, main ? tag('Main') : button('Make main', { small: true }))] });
  r.el.querySelector('.settings-row-words').replaceChildren(h('span', { class: 'settings-row-name' }, label), p.el);
  return r;
}

function foundRow(path, what, holds) {
  const r = row({ name: path, mono: true });
  r.hintEl.replaceChildren(tag(what), facts(holds));
  r.hintEl.classList.add('settings-found');
  r.hintEl.hidden = false;
  return r;
}

function ruleRow(name, hint, figure, on) {
  const sw = toggle({ label: name });
  sw.input.checked = on;
  return row({ name, hint, end: [h('span', { class: 'settings-holds settings-figure' }, figure), sw.el] });
}

function keyRow() {
  const r = row({ name: 'Civitai' });
  r.hintEl.replaceChildren(stateShape('done', { size: 12 }), 'Ends in 1a2b');
  r.hintEl.hidden = false;
  return r;
}

function changeRow() {
  const replaces = tag('Note', { state: 'needs-you' });
  replaces.classList.add('restore-replaces');
  return h('div', { class: 'row restore-row' },
    h('span', { class: 'restore-words' }, h('span', { class: 'row-name' }, 'moonlit_lake.safetensors'), h('span', { class: 'restore-what' }, 'ComfyUI › loras / SDXL')),
    h('span', { class: 'restore-tags' }, replaces, tag('Keep'), tag('+ Portraits')));
}

export const settingsRows = () => free('Settings rows', 'A path on one line, cut in the middle; figures in columns; a rule’s state beside its switch; a change a tag, one that replaces yours in needs-you’s edge.',
  h('div', { class: 'settings-page' },
    group('Library folders', [
      folderRow('ComfyUI', 'D:\\AI\\StabilityMatrix\\Data\\Packages\\ComfyUI_windows_portable\\ComfyUI\\models', ['198 models', '301 GB'], true),
      folderRow('Forge', 'E:\\forge\\models', ['16 models', '11 GB'], false),
    ]).el,
    group('', [
      foundRow('E:\\AI\\models', 'extra_model_paths.yaml', ['5 models', '1 GB']),
      ruleRow('Link exact duplicates', 'Duplicates on one drive share one copy.', '3 to link', false),
      ruleRow('Remove old leftovers', 'To the Recycle Bin, after each scan.', 'Ran today 10:42', true),
      keyRow(),
    ]).el,
    h('div', { class: 'dialog-restore' }, changeRow())));

// queue is Downloads' Queue box, with which marked as Find a setting marks
// what it chose: '' for none, 'row' for its first row, 'box' for the box.
// The wash runs once and fades; here it is held at its start, so it shows.
function queue(which) {
  const sw = (name, hint, on) => {
    const t = toggle({ label: name });
    t.input.checked = on;
    return row({ name, hint, end: t.el });
  };
  const g = group('Queue', [sw('Try again by itself', 'After a dropped connection or a busy server.', true),
    sw('Pause on a metered network', 'Downloads wait while Windows marks the connection as metered.', false)]);
  const mark = which === 'row' ? g.box.firstElementChild : which === 'box' ? g.box : null;
  if (mark) {
    mark.classList.add('is-found');
    requestAnimationFrame(() => mark.getAnimations({ subtree: true }).forEach((a) => a.pause()));
  }
  return h('div', { class: 'settings-page' }, g.el);
}

export const settingsFound = () => stack('A setting found', 'What Find a setting chose is washed in --hover for a moment, a row or a box whole; nothing moves, and with less motion there is no wash.', [
  { of: 'found', label: 'At rest', make: () => queue('') },
  { of: 'found', label: 'A row found', make: () => queue('row') },
  { of: 'found', label: 'A box found', make: () => queue('box') },
]);
