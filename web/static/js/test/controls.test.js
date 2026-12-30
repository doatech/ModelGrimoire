import { h } from '../core/dom.js';
import { button, iconButton, setDisabled } from '../ui/button.js';
import { field } from '../ui/field.js';
import { pillTabs, toggleChip } from '../ui/pilltabs.js';
import { createPane } from '../ui/pane.js';
import { panelParts } from '../frame/panel.js';
import { togglePopover } from '../ui/popover.js';
import { segmented } from '../ui/segmented.js';
import { select } from '../ui/select.js';
import { tickBox, toggle } from '../ui/switch.js';
import { createTooltips } from '../ui/tooltip.js';
import { atEnd, equal, fakeClock, settled, test, until } from './runner.js';
import { openDialog } from '../ui/dialog.js';
import { testStage } from './stage.helpers.js';

const key = (el, k, opts = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...opts }));
const mount = (...els) => {
  const box = h('div', null, ...els);
  document.body.append(box);
  return atEnd(() => box.remove());
};

// A limit: empty for none, else a whole number of 1 or more.
const limit = (v) => (v === '' || /^[1-9]\d*$/.test(v) ? '' : 'Use 1 or more, or leave it empty for no limit.');

test('a field says nothing while it is first typed, and why on leaving it; then the reason goes as soon as the value can be used', () => {
  const saved = [];
  const f = field({ label: 'Speed limit', value: '', hint: 'MB/s', check: limit, onchange: (v) => saved.push(v) });
  const done = mount(f.el);
  const reason = f.el.querySelector('.field-reason');
  f.input.value = '0';
  f.input.dispatchEvent(new Event('input'));
  equal(reason.hidden, true, 'nothing while typing');
  equal(f.input.getAttribute('aria-invalid'), null);
  f.input.dispatchEvent(new Event('change'));
  equal(reason.hidden, false, 'said on leaving it');
  equal(reason.textContent, 'Use 1 or more, or leave it empty for no limit.');
  equal(f.input.getAttribute('aria-invalid'), 'true');
  equal(f.input.getAttribute('aria-describedby').split(' ').includes(reason.id), true, 'read with the field');
  equal(saved.length, 0, 'a value that can’t be used isn’t saved');
  f.input.value = '2';
  f.input.dispatchEvent(new Event('input'));
  equal(reason.hidden, true, 'gone as soon as it can be used');
  f.input.value = '2x';
  f.input.dispatchEvent(new Event('input'));
  equal(reason.hidden, false, 'and back while it can’t');
  f.input.value = '25';
  f.input.dispatchEvent(new Event('input'));
  f.input.dispatchEvent(new Event('change'));
  equal(saved.join(), '25');
  f.input.value = '-1';
  equal(f.validate(), false, 'checked on Save too');
  f.say('');
  f.say('The server says no.');
  equal(reason.textContent, 'The server says no.', 'the server’s reason is said the same way');
  done();
});

test('a segmented choice and pill tabs are one Tab stop each, and the arrows choose', () => {
  const chose = [];
  const seg = segmented({ label: 'Layout', options: [{ value: 'comfy', label: 'ComfyUI' }, { value: 'forge', label: 'Forge or A1111' }], value: 'comfy', onchange: (v) => chose.push(v) });
  const tabs = pillTabs({ label: 'Base models', tabs: [{ id: 'all', label: 'All', count: 162 }, { id: 'sdxl', label: 'SDXL', count: 96 }, { id: 'flux', label: 'Flux', count: 38 }], chosen: 'all', onchange: (v) => chose.push(v) });
  const done = mount(seg.el, tabs.el);
  equal(seg.el.querySelectorAll('[tabindex="0"]').length, 1);
  seg.el.querySelector('[aria-checked="true"]').focus();
  key(document.activeElement, 'ArrowRight');
  equal(seg.value, 'forge');
  equal(document.activeElement.textContent, 'Forge or A1111');
  key(document.activeElement, 'ArrowRight');
  equal(seg.value, 'comfy', 'round from the last');

  equal(tabs.el.querySelectorAll('[tabindex="0"]').length, 1);
  tabs.el.querySelector('[aria-selected="true"]').focus();
  key(document.activeElement, 'ArrowLeft');
  equal(tabs.chosen, 'flux', 'round from the first');
  key(document.activeElement, 'Home');
  equal(tabs.chosen, 'all');
  equal(chose.join(), 'forge,comfy,flux,all');
  // A count changes in place; the tab keeps its element and focus.
  const focused = document.activeElement;
  tabs.update([{ id: 'all', label: 'All', count: 163 }, { id: 'flux', label: 'Flux', count: 38 }]);
  equal(document.activeElement, focused, 'focus stays on its tab');
  equal(focused.querySelector('.pill-count').textContent, '163');
  equal(tabs.list.children.length, 2, 'a base with none left out');
  done();
});

test('pill tabs out of view are counted on a pill after the row, whose menu chooses one', async () => {
  const chose = [];
  const many = ['All', 'SDXL', 'SD 1.5', 'Flux.1', 'Illustrious', 'Pony', 'Qwen-Image'].map((label, i) => ({ id: String(i), label, count: 10 - i }));
  const tabs = pillTabs({ label: 'Base models', tabs: many, chosen: '0', onchange: (v) => chose.push(v) });
  const box = h('div', { class: 'panel-tabs' }, tabs.el);
  box.style.width = '300px';
  const done = mount(box);
  const more = tabs.el.querySelector('.pill-more');
  await until(() => !more.hidden, 'the pill that counts the tabs out of view');
  const n = Number(more.textContent.split(' ')[0]);
  equal(n > 0 && n < many.length, true, `some tabs counted out of view (${more.textContent})`);
  equal(tabs.list.classList.contains('is-cut-end'), true, 'the side with more fades');
  equal(tabs.list.classList.contains('is-cut-start'), false, 'the side without none doesn’t');
  more.click();
  const items = [...document.querySelectorAll('.menu .menu-item')];
  equal(items.length, n, 'the menu lists the tabs out of view');
  equal(items.at(-1).querySelector('.menu-label').textContent, 'Qwen-Image');
  items.at(-1).click();
  equal(tabs.chosen, '6', 'the one chosen in the menu is chosen');
  equal(chose.join(), '6');
  await until(() => tabs.list.classList.contains('is-cut-start'), 'the chosen tab scrolled into view');
  more.focus();
  box.style.width = '2000px';
  await until(() => more.hidden, 'the pill going once every tab fits');
  equal(document.activeElement, tabs.list.querySelector('[aria-selected="true"]'), 'its focus goes to the tab chosen');
  done();
});

test('pill tabs leave Alt with an arrow to the browser: it is Back and Forward', () => {
  const chose = [];
  const tabs = pillTabs({ label: 'Model', tabs: [{ id: 'overview', label: 'Overview' }, { id: 'pictures', label: 'Pictures' }], chosen: 'overview', onchange: (v) => chose.push(v) });
  const done = mount(tabs.el);
  tabs.el.querySelector('[aria-selected="true"]').focus();
  const ev = new KeyboardEvent('keydown', { key: 'ArrowLeft', altKey: true, bubbles: true, cancelable: true });
  document.activeElement.dispatchEvent(ev);
  equal(ev.defaultPrevented, false, 'Back isn’t held');
  equal(tabs.chosen, 'overview', 'no tab chosen');
  equal(chose.length, 0);
  done();
});

test('a tab chosen from outside takes the focus the tab row held', () => {
  const tabs = pillTabs({ label: 'Model', tabs: [{ id: 'overview', label: 'Overview' }, { id: 'pictures', label: 'Pictures' }, { id: 'versions', label: 'Versions' }], chosen: 'versions' });
  const done = mount(tabs.el);
  tabs.el.querySelector('[aria-selected="true"]').focus();
  tabs.update([{ id: 'overview', label: 'Overview' }, { id: 'pictures', label: 'Pictures' }, { id: 'versions', label: 'Versions' }], 'pictures');
  equal(document.activeElement.dataset.id, 'pictures', 'focus on the chosen tab, the row’s one Tab stop');
  key(document.activeElement, 'ArrowRight');
  equal(tabs.chosen, 'versions', '→ goes on from the chosen tab');
  const outside = h('button', null, 'More');
  document.body.append(outside);
  outside.focus();
  tabs.update([{ id: 'overview', label: 'Overview' }, { id: 'pictures', label: 'Pictures' }, { id: 'versions', label: 'Versions' }], 'overview');
  equal(document.activeElement, outside, 'focus elsewhere stays there');
  outside.remove();
  done();
});

test('a select’s list is a menu under it, the chosen value current; choosing gives focus back', () => {
  testStage();
  const chose = [];
  const s = select({ label: 'Group by', options: ['Date added', 'Kind', 'Base model', 'Folder', 'None'].map((l) => ({ value: l.toLowerCase(), label: l })), value: 'kind', onchange: (v) => chose.push(v) });
  const done = mount(s.el);
  s.el.focus();
  s.el.click();
  const menu = document.querySelector('.menu');
  equal(s.el.getAttribute('aria-expanded'), 'true');
  equal(menu.querySelectorAll('.menu-item').length, 5, 'five choices in one list');
  equal(document.activeElement.textContent, 'Kind', 'the chosen one current');
  equal(document.activeElement.getAttribute('aria-checked'), 'true');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'Enter');
  equal(chose.join(), 'base model');
  equal(s.el.textContent, 'Base model');
  equal(document.activeElement, s.el, 'focus back on the select');
  equal(s.el.getAttribute('aria-expanded'), 'false');
  key(s.el, 'ArrowDown');
  key(document.activeElement, 'Escape');
  equal(chose.length, 1, 'Esc chooses nothing');
  equal(document.activeElement, s.el);
  done();
});

test('a button that can’t act now does nothing, keeps its place in Tab order and says why in its tooltip', async () => {
  const clock = fakeClock();
  let pressed = 0;
  const b = button('Delete for good', { kind: 'danger', disabled: true, why: 'Tick the box first', onclick: () => pressed++ });
  const icon = iconButton('more', 'More');
  const done = mount(b, icon);
  const tips = createTooltips(document.body);
  atEnd(() => tips.stop());
  b.click();
  equal(pressed, 0);
  equal(b.tabIndex, 0, 'still a Tab stop');
  b.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  await clock.advance(499);
  equal(tips.el.matches(':popover-open'), false, 'a tooltip waits for the pointer to rest');
  await clock.advance(1);
  equal(tips.el.textContent, 'Tick the box first');
  equal(b.getAttribute('aria-describedby'), tips.el.id, 'read with it');
  setDisabled(b, false);
  b.click();
  equal(pressed, 1);
  tips.hide();
  icon.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  await clock.advance(500);
  equal(tips.el.textContent, 'More', 'an icon button’s tooltip is its name');
  equal(icon.getAttribute('aria-describedby'), null, 'said once');
  done();
});

test('a tick box shows some, and on when pressed; a switch and a chip say they are on', () => {
  const heard = [];
  const box = tickBox({ words: 'All 3', some: true, onchange: (on) => heard.push(`box ${on}`) });
  const sw = toggle({ words: 'Link files that match', onchange: (on) => heard.push(`switch ${on}`) });
  const chip = toggleChip('Version', { onchange: (on) => heard.push(`chip ${on}`) });
  const done = mount(box.el, sw.el, chip);
  equal(box.input.indeterminate, true);
  box.el.click();
  equal(box.input.indeterminate, false);
  equal(box.input.checked, true);
  equal(sw.input.getAttribute('role'), 'switch');
  sw.el.click();
  chip.click();
  equal(chip.getAttribute('aria-pressed'), 'true');
  equal(heard.join(), 'box true,switch true,chip true');
  done();
});

test('the right pane as a sheet slides out with focus in it; Esc puts it away and gives focus back', () => {
  const pane = createPane({ label: 'Details', title: 'Moonlit Forest' });
  pane.body.append(h('button', null, 'Open its page'));
  const opener = h('button', null, 'Details');
  const frame = h('div', { class: 'is-sheet-pane' }, opener, pane.el);
  const done = mount(frame);
  opener.focus();
  pane.sheet.toggle();
  equal(pane.sheet.out, true);
  equal(document.activeElement.textContent, 'Open its page', 'focus in it');
  key(document.activeElement, 'Escape');
  equal(pane.sheet.out, false);
  equal(document.activeElement, opener, 'focus back');
  done();
});

test('a dialog or Search opened from inside a popover closes it first, and focus comes back to its pill', () => {
  testStage();
  const pill = h('button', null, 'Filter');
  const done = mount(pill);
  pill.focus();
  const p = togglePopover(pill, () => [h('input', { type: 'text', 'aria-label': 'Find' })], { label: 'Filter' });
  equal(document.activeElement, p.el.querySelector('input'), 'focus in its field');
  const d = openDialog({ title: 'Search' });
  equal(p.el.isConnected, false, 'the popover closed as the stage opened');
  d.close();
  equal(document.activeElement, pill, 'focus back on the pill, not the page');
  done();
});

test('a popover takes focus under its pill and gives it back on Esc; a select’s list from it keeps it open; a press outside closes it', () => {
  testStage();
  const pill = h('button', null, 'Display');
  const done = mount(pill);
  pill.focus();
  const make = () => [select({ label: 'Group by', small: true, options: [{ value: 'added', label: 'Date added' }, { value: 'kind', label: 'Kind' }], value: 'added' }).el];
  let p = togglePopover(pill, make, { label: 'Display options' });
  equal(pill.getAttribute('aria-expanded'), 'true');
  const inner = p.el.querySelector('button');
  equal(document.activeElement, inner, 'focus in it');
  inner.click();
  equal(document.querySelector('.menu') !== null, true, 'its select’s list opens over it');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'Enter');
  equal(p.el.isConnected, true, 'choosing in the list keeps the popover');
  equal(document.activeElement, inner);
  key(inner, 'Escape');
  equal(p.el.isConnected, false, 'Esc closes it');
  equal(document.activeElement, pill, 'focus back on its pill');
  equal(pill.getAttribute('aria-expanded'), 'false');
  p = togglePopover(pill, make, { label: 'Display options' });
  togglePopover(pill, make, { label: 'Display options' });
  equal(p.el.isConnected, false, 'its pill pressed again closes it');
  p = togglePopover(pill, make, { label: 'Display options' });
  document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
  equal(p.el.isConnected, false, 'a press outside closes it');
  done();
});

test('Tab past a popover’s last control closes it, focus on its pill, the field left (so saved) first', () => {
  testStage();
  const pill = h('button', null, 'Speed');
  const done = mount(pill);
  pill.focus();
  const left = [];
  const input = h('input', { type: 'text' });
  input.addEventListener('blur', () => left.push(input.isConnected));
  let closed = 0;
  const p = togglePopover(pill, () => [h('button', null, 'Off'), input], { label: 'Speed limit', onClose: () => closed++ });
  input.focus();
  const tab = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
  input.dispatchEvent(tab);
  equal(tab.defaultPrevented, true, 'the browser doesn’t move focus to the page');
  equal(p.el.isConnected, false, 'closed');
  equal(closed, 1);
  equal(document.activeElement, pill, 'focus on its pill, not the page');
  equal(left.join(), 'true', 'the field was left while still in the popover, where its change is heard');
  done();
});

test('a popover follows its pill when the window changes size', () => {
  testStage();
  const pill = h('button', null, 'Display');
  pill.style.position = 'fixed';
  pill.style.top = '20px';
  pill.style.left = '600px';
  const done = mount(pill);
  pill.focus();
  const p = togglePopover(pill, () => [h('button', null, 'Rows')], { label: 'Display options', width: 320 });
  const rightOf = (el) => Math.round(el.getBoundingClientRect().right);
  equal(rightOf(p.el), rightOf(pill), 'its right edge at the pill’s');
  pill.style.left = '400px';
  window.dispatchEvent(new Event('resize'));
  equal(rightOf(p.el), rightOf(pill), 'still at the pill’s once it moved');
  p.close();
  window.dispatchEvent(new Event('resize'));
  done();
});

test('a click outside a popover on what takes no focus gives focus back to its pill', async () => {
  testStage();
  const pill = h('button', null, 'Add to collection');
  const done = mount(pill);
  pill.focus();
  const p = togglePopover(pill, () => [h('button', null, 'Favourites')], { label: 'Add to collection' });
  document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
  equal(p.el.isConnected, false, 'closed');
  await settled();
  equal(document.activeElement, pill, 'focus on its pill, not the page');
  done();
});

test('the bar’s words are one fact or several, never joined by a dot', () => {
  const p = panelParts({ crumbs: [{ label: 'All models' }], words: ['55 models', '6.28 MB'] }, () => {});
  const words = p.bar.querySelector('.panel-bar-words');
  equal([...words.querySelectorAll('.row-fact')].map((f) => f.textContent).join('|'), '55 models|6.28 MB', 'each fact its own');
  equal(words.textContent.includes('·'), false, 'no dot');
  p.setWords('Scanning 3 of 9');
  equal(words.querySelector('.row-fact'), null, 'one string is plain words');
  equal(words.textContent, 'Scanning 3 of 9');
  p.setWords(['6.28 MB', '']);
  equal(words.textContent, '6.28 MB', 'an empty fact is left out');
  p.setWords(['1 model', '2 MB']);
  equal(words.querySelectorAll('.row-fact').length, 2, 'facts again');
  p.setWords('');
  equal(words.textContent, '', 'nothing');
});
