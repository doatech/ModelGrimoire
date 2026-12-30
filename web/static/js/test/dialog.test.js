import { h } from '../core/dom.js';
import { confirmDialog, dialogElement, dialogRow, openDialog } from '../ui/dialog.js';
import { openMenu } from '../ui/menu.js';
import { atEnd, equal, pause, test } from './runner.js';
import { testStage } from './stage.helpers.js';

const key = (el, k, opts = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...opts }));

function opener() {
  const el = h('button', null, 'Opener');
  document.body.append(el);
  el.focus();
  return el;
}

test('a dialog puts its action first and Cancel last, is named by its title and keeps Tab inside', () => {
  const { stage } = testStage();
  const before = opener();
  const d = openDialog({ title: 'Move 3 models', line: 'To loras / SDXL', body: [h('input', { type: 'radio', name: 'to', 'aria-label': 'styles' })], summary: '2 move, 1 stays', action: { label: 'Move 2 models', run: () => {} } });
  equal(stage.open, true);
  equal(document.getElementById(d.el.getAttribute('aria-labelledby')).textContent, 'Move 3 models');
  equal(document.getElementById(d.el.getAttribute('aria-describedby')).textContent, 'To loras / SDXL');
  const foot = [...d.el.querySelector('.dialog-foot').children].map((c) => c.textContent);
  equal(foot.join(' | '), '2 move, 1 stays | Move 2 models | Cancel', 'what happens, the action, then Cancel');
  equal(document.activeElement.type, 'radio', 'the body’s first control first');
  const cancel = d.el.querySelector('.dialog-cancel');
  cancel.focus();
  key(cancel, 'Tab');
  equal(document.activeElement.classList.contains('dialog-close'), true, 'Tab from the last goes round to the first');
  key(document.activeElement, 'Tab', { shiftKey: true });
  equal(document.activeElement, cancel, 'and Shift Tab back');
  // Keys pressed there don't reach the page's keys.
  let heard = 0;
  const listen = () => heard++;
  document.addEventListener('keydown', listen);
  key(cancel, 'Delete');
  document.removeEventListener('keydown', listen);
  equal(heard, 0);
  d.close();
  equal(stage.open, false);
  equal(document.activeElement, before, 'focus goes back where it was');
  before.remove();
});

test('Esc, the close and a click on the scrim are Cancel, and focus goes back', async () => {
  const { stage } = testStage();
  const before = opener();
  let closed = 0;
  openDialog({ title: 'Rename this view', action: { label: 'Rename' }, onClose: () => closed++ });
  key(document.activeElement, 'Escape');
  equal(stage.open, false, 'Esc');
  equal(document.activeElement, before);

  const d = openDialog({ title: 'Rename this view', action: { label: 'Rename' }, onClose: () => closed++ });
  d.el.querySelector('.dialog-close').click();
  equal(stage.open, false, 'the close');
  equal(document.activeElement, before);

  openDialog({ title: 'Rename this view', action: { label: 'Rename' }, onClose: () => closed++ });
  await pause(0);
  const at = { clientX: 2, clientY: 2, bubbles: true };
  stage.dispatchEvent(new PointerEvent('pointerdown', at));
  stage.dispatchEvent(new MouseEvent('click', at));
  equal(stage.open, false, 'a click beside it');
  equal(document.activeElement, before);
  equal(closed, 3, 'its owner hears each');

  // A click while a menu is open over it only closes the menu.
  const kept = openDialog({ title: 'Rename this view', action: { label: 'Rename' } });
  const m = openMenu([[{ label: 'Open' }]], { x: 300, y: 300 });
  stage.dispatchEvent(new PointerEvent('pointerdown', at));
  stage.dispatchEvent(new MouseEvent('click', at));
  equal(m.el.isConnected, false, 'the menu closes');
  equal(kept.el.isConnected, true, 'the dialog stays');
  kept.close();
  before.remove();
});

test('a dialog that asks for a name starts in its field, and Enter takes the action', async () => {
  testStage();
  let ran = 0;
  const input = h('input', { class: 'field-input', 'aria-label': 'Name' });
  const d = openDialog({ title: 'Save as a view', width: 'confirm', body: [input], action: { label: 'Save', run: () => ran++ } });
  equal(document.activeElement, input, 'its field first');
  key(input, 'Enter');
  await pause(0);
  equal(ran, 1);
  equal(d.el.isConnected, false, 'it closes once the action ran');

  // An action that answers false stays open, and is sent once however
  // often it is pressed while it runs.
  let sent = 0;
  let finish;
  const slow = openDialog({ title: 'Save as a view', body: [h('input', { 'aria-label': 'Name' })], action: { label: 'Save', run: () => (sent++, new Promise((r) => (finish = r))) } });
  slow.action.click();
  slow.action.click();
  equal(sent, 1, 'a second press waits for the first');
  equal(slow.action.getAttribute('aria-busy'), 'true', 'busy while it runs');
  finish(false);
  await pause(0);
  equal(slow.el.isConnected, true, 'false keeps it open');
  equal(slow.action.getAttribute('aria-busy'), null);
  slow.close();
});

test('a dialog that deletes starts on Cancel, and Enter there presses only what has focus', async () => {
  testStage();
  let deleted = 0;
  const d = openDialog({ title: 'Delete 3 models?', deletes: true, body: [h('input', { 'aria-label': 'x' })], action: { label: 'Delete 3 models', kind: 'danger', run: () => deleted++ } });
  equal(document.activeElement, d.el.querySelector('.dialog-cancel'), 'focus on Cancel');
  key(d.el.querySelector('input'), 'Enter');
  await pause(0);
  equal(deleted, 0, 'Enter in a field doesn’t delete');
  equal(d.action.classList.contains('button-danger'), true, 'red words');
  d.close();
});

test('a key held down answers nothing: its repeat presses no button and takes no field’s Enter, and a fresh press does', async () => {
  testStage();
  let ran = 0;
  // Opened by an Enter that is still down, focus on its action.
  const d = openDialog({ title: 'Remove Portraits?', action: { label: 'Remove the collection', run: () => ran++ } });
  equal(document.activeElement, d.action, 'focus on the action');
  // The browser presses a button for a keydown whose default isn't prevented.
  equal(key(d.action, 'Enter', { repeat: true }), false, 'Enter repeating doesn’t press the action');
  equal(key(d.action, ' ', { repeat: true }), false, 'nor Space');
  equal(key(d.el.querySelector('.dialog-cancel'), 'Enter', { repeat: true }), false, 'nor Cancel');
  equal(key(d.action, 'Enter'), true, 'a fresh press does');
  d.close();

  const input = h('input', { class: 'field-input', 'aria-label': 'Name', value: 'Portraits' });
  const named = openDialog({ title: 'Rename this view', body: [input], action: { label: 'Rename', run: () => ran++ } });
  key(input, 'Enter', { repeat: true });
  await pause(0);
  equal(ran, 0, 'Enter repeating in the field doesn’t take the action');
  equal(named.el.isConnected, true, 'and the dialog stays');
  equal(key(input, ' ', { repeat: true }), true, 'Space held in a field types on');
  key(input, 'Enter');
  await pause(0);
  equal(ran, 1, 'a fresh Enter takes it');
  equal(named.el.isConnected, false);
});

test('deleting for good waits for its box, starts on Cancel and has the red edge', async () => {
  testStage();
  let deleted = 0;
  const d = openDialog({
    title: 'Delete 3 models for good?',
    line: 'Drive E: has no Recycle Bin, so these files can’t be brought back.',
    summary: '7 files · 678 MB · tick the box to go on',
    forGood: 'I understand these 7 files are deleted for good',
    action: { label: 'Delete for good', run: () => deleted++ },
  });
  equal(d.el.classList.contains('is-for-good'), true);
  equal(d.el.getAttribute('role'), 'alertdialog');
  equal(document.activeElement, d.el.querySelector('.dialog-cancel'), 'focus on Cancel');
  equal(d.action.getAttribute('aria-disabled'), 'true', 'the action waits for the box');
  d.action.click();
  await pause(0);
  equal(deleted, 0, 'pressed before the box is ticked, it does nothing');
  const box = d.el.querySelector('.dialog-tick input');
  box.click();
  equal(d.action.getAttribute('aria-disabled'), null, 'ticked, it can run');
  box.click();
  equal(d.action.getAttribute('aria-disabled'), 'true', 'unticked, it waits again');
  box.click();
  d.action.click();
  await pause(0);
  equal(deleted, 1);
  equal(d.el.isConnected, false);
});

test('a dialog opened from a dialog takes its place, and the one under it comes back with focus where it was', () => {
  const { stage } = testStage();
  const before = opener();
  const first = openDialog({ title: 'Identify from a link', body: [h('input', { 'aria-label': 'Link' }), h('button', { class: 'later' }, 'Link anyway…')] });
  const inFirst = first.el.querySelector('.later');
  inFirst.focus();
  const second = openDialog({ title: 'Link anyway?', action: { label: 'Link' } });
  equal(first.el.hidden, true, 'the first waits');
  equal(stage.contains(document.activeElement) && second.el.contains(document.activeElement), true);
  key(document.activeElement, 'Escape');
  equal(second.el.isConnected, false, 'Esc closes the top one only');
  equal(first.el.hidden, false);
  equal(stage.open, true);
  equal(document.activeElement, inFirst, 'focus where it was');
  first.close();
  equal(document.activeElement, before, 'and back to the page’s opener at the end');
  before.remove();
});

test('focus goes back to the control nearest the opener when the opener went', () => {
  testStage();
  const box = h('div', null, h('button', { class: 'gone' }, 'Paste a key…'), h('button', { class: 'stays' }, 'Remove'));
  document.body.append(box);
  box.querySelector('.gone').focus();
  const d = openDialog({ title: 'Paste a key', action: { label: 'Save' } });
  box.querySelector('.gone').hidden = true;
  d.close();
  equal(document.activeElement, box.querySelector('.stays'));
  box.remove();
});

test('focus goes to the first control still in what held the opener when the opener was drawn again without it', () => {
  testStage();
  const current = h('a', { href: '#/library', tabindex: '0' }, 'All models');
  const group = h('div', { class: 'group' }, h('a', { href: '#/library/collection/1', tabindex: '0', class: 'gone' }, 'Portraits'));
  const list = h('nav', null, current, group);
  const away = h('button', null, 'Elsewhere');
  document.body.append(away, list);
  group.querySelector('.gone').focus();
  const d = openDialog({ title: 'Remove this collection?', action: { label: 'Remove the collection' } });
  // The sidebar drawn again while the dialog is open: its group made anew.
  group.replaceWith(h('div', { class: 'group' }));
  d.close();
  equal(document.activeElement, current, 'the first control still in the list, not the page');
  list.remove();
  away.remove();
});

test('a confirm answers what the person chose', async () => {
  testStage();
  const yes = confirmDialog({ title: 'Remove “Smoke 2”?', line: 'Its models stay.', yes: 'Remove', kind: 'danger' });
  document.querySelector('.stage .dialog .dialog-action').click();
  equal(await yes, true);
  const no = confirmDialog({ title: 'Remove “Smoke 3”?', yes: 'Remove', kind: 'danger' });
  document.querySelector('.stage .dialog .dialog-cancel').click();
  equal(await no, false);
});

test('a dialog row’s name has its whole in a tooltip only where it is cut short', () => {
  const long = 'paper_cutout_style_for_interiors_'.repeat(8);
  const { el } = dialogElement({ title: 'Move 2 models', body: [dialogRow({ name: long }), dialogRow({ name: 'Detail Tweaker XL' })], cancel: null });
  el.style.width = '300px';
  document.body.append(el);
  atEnd(() => el.remove());
  const names = [...el.querySelectorAll('.dialog-row-name')];
  for (const n of names) n.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  equal(names[0].dataset.tip, long, 'cut: its whole name');
  equal(names[1].dataset.tip, undefined, 'whole already: none');
});
