import { h } from '../core/dom.js';
import { arrive, brighten, burst, countTo, createGlide, deal, fadePictures, flyTo, land, lean, leave, seat, setMotion, takeOff } from '../ui/motion.js';
import { createList } from '../ui/vlist.js';
import { atEnd, equal, pause, test, until } from './runner.js';

// The tests run with the script's motion still (all.js); these move it,
// whatever the machine's setting.
function moving() {
  setMotion(true);
  atEnd(() => setMotion(false));
}

// A picture drawn: a 6 by 8 canvas as a PNG, as a data URL.
function pictureURL(colour = '#3a6') {
  const c = h('canvas');
  c.width = 6;
  c.height = 8;
  const g = c.getContext('2d');
  g.fillStyle = colour;
  g.fillRect(0, 0, 6, 8);
  return c.toDataURL('image/png');
}

async function drawnPicture(src) {
  const img = h('img', { src, alt: '' });
  await img.decode();
  return img;
}

function placed(el, { left, top, width, height }) {
  Object.assign(el.style, { position: 'fixed', left: `${left}px`, top: `${top}px`, width: `${width}px`, height: `${height}px` });
  document.body.append(el);
  atEnd(() => el.remove());
  return el;
}

test('what leaves is gone from where it was at once, and with motion fades out where it was, taking nothing', async () => {
  moving();
  const host = placed(h('div'), { left: 10, top: 20, width: 200, height: 100 });
  const menu = h('div', { class: 'menu', popover: 'manual' }, h('button', null, 'Open'));
  host.append(menu);
  menu.showPopover();
  leave(menu);
  equal(host.contains(menu), false, 'gone from its place');
  const ghost = menu.closest('.ghost');
  equal(Boolean(ghost), true, 'held by a ghost');
  equal(ghost.inert, true, 'which takes no focus or press');
  equal(ghost.getAttribute('aria-hidden'), 'true', 'and isn’t read');
  equal(menu.hasAttribute('popover'), false, 'no longer a popover of its own');
  equal(document.querySelector('.menu:popover-open'), null, 'no menu is open');
  await until(() => !ghost.isConnected, 'the ghost gone once faded', 1000);
});

test('what leaves with less motion is just gone', () => {
  const host = placed(h('div'), { left: 10, top: 20, width: 200, height: 100 });
  const el = h('div', { class: 'dialog' }, 'Delete for good');
  host.append(el);
  leave(el, { scrim: 'black' });
  equal(el.isConnected, false);
  equal(document.querySelector('.ghost'), null);
});

test('a ghost keeps a list scrolled where it was', async () => {
  moving();
  const list = h('div', { class: 'menu-list' }, ...Array.from({ length: 40 }, (_, i) => h('div', null, `Item ${i}`)));
  Object.assign(list.style, { height: '60px', overflow: 'auto' });
  const menu = placed(h('div', { class: 'menu' }, list), { left: 0, top: 0, width: 120, height: 60 });
  list.scrollTop = 200;
  leave(menu);
  equal(list.scrollTop, 200);
  const ghost = menu.closest('.ghost');
  await until(() => !ghost.isConnected, 'the ghost gone once faded', 1000);
});

test('a model’s picture flies from the place left to the one shown, the picture it lands on unseen until it is there', async () => {
  moving();
  const src = pictureURL();
  const left = placed(h('div'), { left: 0, top: 0, width: 400, height: 300 });
  const square = h('span', { 'data-flight': 'model:7' }, await drawnPicture(src));
  Object.assign(square.style, { display: 'block', width: '28px', height: '28px' });
  const other = h('span', { 'data-flight': 'model:8' });
  left.append(square, other);
  const taken = takeOff(left);
  equal([...taken.keys()].join(), 'model:7', 'only a picture drawn flies');
  const img = taken.get('model:7').img;
  left.replaceChildren();

  const shown = placed(h('div'), { left: 500, top: 100, width: 400, height: 400 });
  const tile = h('button', { 'data-flight': 'model:7' });
  Object.assign(tile.style, { display: 'block', width: '120px', height: '160px' });
  shown.append(tile);
  land(shown, taken);
  await pause(50);
  equal(document.querySelector('.flight'), null, 'nothing flies before its picture is drawn');
  tile.append(await drawnPicture(src));
  await until(() => document.querySelector('.flight'), 'the flight', 1000);
  const flight = document.querySelector('.flight');
  equal(flight.contains(img), true, 'the picture left is what flies');
  equal(flight.getAttribute('aria-hidden'), 'true');
  equal(tile.classList.contains('is-landing'), true, 'what it lands on is unseen');
  await until(() => !tile.classList.contains('is-landing'), 'landed', 1000);
  await until(() => !flight.isConnected, 'the copy gone', 1000);
});

test('a picture out of view, or with less motion, doesn’t fly', async () => {
  const left = placed(h('div'), { left: 0, top: 0, width: 400, height: 300 });
  const square = h('span', { 'data-flight': 'model:7' }, await drawnPicture(pictureURL()));
  Object.assign(square.style, { display: 'block', width: '28px', height: '28px' });
  left.append(square);
  equal(takeOff(left), null, 'less motion');
  moving();
  square.style.marginTop = `${innerHeight + 100}px`;
  equal(takeOff(left), null, 'out of view');
});

test('a picture fades in the first time it is drawn, and at once after', async () => {
  moving();
  const root = placed(h('div'), { left: 0, top: 0, width: 100, height: 100 });
  fadePictures(root);
  const src = pictureURL('#a36');
  const first = h('img', { src, alt: '' });
  root.append(first);
  await until(() => first.complete, 'drawn');
  await pause(0);
  equal(first.getAnimations().length, 1, 'the first fades in');
  const again = h('img', { src, alt: '' });
  root.append(again);
  await until(() => again.complete, 'drawn again');
  await pause(0);
  equal(again.getAnimations().length, 0, 'the same picture again shows at once');
});

test('a place arriving fades in, its parts and not what holds them', () => {
  const host = placed(h('div'), { left: 0, top: 0, width: 100, height: 100 });
  const bar = h('div');
  host.append(bar);
  arrive(bar);
  equal(bar.getAnimations().length, 0, 'still');
  moving();
  arrive(...host.children);
  equal(bar.getAnimations().length, 1);
  equal(host.getAnimations().length, 0);
});

test('what is dealt comes one after another, and is there at once with less motion', () => {
  const host = placed(h('div', null, h('p', null, 'a'), h('p', null, 'b'), h('p', null, 'c')), { left: 0, top: 0, width: 100, height: 100 });
  deal(host.children);
  equal(host.getAnimations({ subtree: true }).length, 0, 'still');
  moving();
  deal(host.children);
  const delays = [...host.children].map((el) => el.getAnimations()[0].effect.getTiming().delay);
  equal(delays[0], 0);
  equal(delays[1] > 0 && delays[2] === 2 * delays[1], true, `each a step after the last: ${delays}`);
});

test('a list’s rows brighten together where they are; a gallery’s tiles are dealt', () => {
  const list = (opts) => {
    const host = placed(h('div'), { left: 0, top: 0, width: 200, height: 100 });
    host.style.overflow = 'auto';
    createList(host, { draw: (el, item) => el.replaceChildren(h('b', null, item), h('b', null, item)), ...opts }).set(['a', 'b', 'c']);
    return host.getAnimations({ subtree: true }).map((a) => ({ delay: a.effect.getTiming().delay, moves: a.effect.getKeyframes().some((k) => k.transform && k.transform !== 'none') }));
  };
  equal(list({}).length, 0, 'still');
  moving();
  const rows = list({});
  equal(rows.length, 3, 'each row');
  equal(rows.some((r) => r.moves || r.delay), false, 'no row moves or waits');
  const tiles = list({ pieces: (el) => [...el.children] });
  equal(tiles.length, 6, 'each tile');
  equal(tiles.every((x) => x.moves), true, 'the tiles rise');
  brighten([h('p')]); // one not in the page is left alone
});

test('the fill of what is chosen glides from the one before, goes on when drawn anew, and leaves nothing behind', async () => {
  const make = (on) => ['one', 'two'].map((k) => h('button', { 'data-key': k, 'aria-pressed': String(k === on) }, k));
  const host = placed(h('div', null, make('one')), { left: 0, top: 0, width: 300, height: 40 });
  const glide = createGlide(host, '[aria-pressed="true"]');
  moving();
  glide();
  equal(host.querySelector('.glide'), null, 'the first chosen is just there');
  host.replaceChildren(...make('two'));
  glide();
  const copy = host.querySelector('.glide');
  equal(Boolean(copy), true, 'gliding');
  equal(host.querySelector('.has-glide').dataset.key, 'two');
  host.replaceChildren(...make('two'));
  glide();
  equal(host.contains(copy), true, 'drawn anew, the same goes on');
  equal(host.querySelector('.has-glide').dataset.key, 'two', 'to the new element');
  await until(() => !host.querySelector('.glide'), 'there', 1000);
  equal(host.querySelector('.has-glide'), null);
  host.replaceChildren(...make('one'));
  glide(true);
  equal(host.querySelector('.glide'), null, 'among other things to choose from, the chosen one is just there');
  equal(host.classList.contains('is-gliding'), false);
});

test('a figure counts up to its own words, at its whole width from the start; words with no number are just said', async () => {
  const el = placed(h('span'), { left: 0, top: 0, width: 200, height: 20 });
  countTo(el, '1,204 models');
  equal(el.textContent, '1,204 models', 'at once with less motion');
  moving();
  countTo(el, 'Paused');
  equal(el.textContent, 'Paused');
  const said = [];
  new MutationObserver(() => said.push(el.textContent)).observe(el, { childList: true, characterData: true, subtree: true });
  countTo(el, '25.8 MB');
  await until(() => said.length > 3 && el.textContent === '25.8 MB' && !el.style.minWidth, 'counted', 2000);
  equal(said.every((w) => /^\d+\.\d MB$/.test(w)), true, said.slice(0, 5).join());
  const stop = countTo(el, '9 left');
  stop();
  el.textContent = '3 left';
  await pause(60);
  equal(el.textContent, '3 left', 'stopped, it writes no more');
});

test('sparks are over everything, take nothing and go', async () => {
  const el = placed(h('span'), { left: 50, top: 50, width: 20, height: 20 });
  burst(el);
  await pause(40);
  equal(document.querySelector('.burst'), null, 'none with less motion');
  moving();
  burst(el);
  await until(() => document.querySelector('.burst'), 'thrown', 1000);
  equal(document.querySelector('.burst').getAttribute('aria-hidden'), 'true');
  await until(() => !document.querySelector('.burst'), 'gone', 2000);
});

test('a picture leans to the pointer by what holds it, and is let go when it is drawn anew', async () => {
  moving();
  const root = placed(h('div'), { left: 0, top: 0, width: 200, height: 200 });
  const picture = () => h('span', { 'data-lean': '' });
  const holder = h('div', null, picture());
  root.append(holder);
  const size = () => Object.assign(holder.firstChild.style, { display: 'block', width: '100px', height: '100px' });
  size();
  lean(root);
  const at = (x, y, target) => target.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: x, clientY: y }));
  at(100, 50, holder.firstChild);
  await until(() => holder.style.getPropertyValue('--lean-y'), 'leaning', 1000);
  equal(holder.style.getPropertyValue('--lean-y'), '5.00deg', 'at its right edge');
  equal(parseFloat(holder.style.getPropertyValue('--lean-x')), 0, 'level at its middle');
  const old = holder.firstChild;
  at(20, 20, old);
  holder.replaceChildren(picture()); // drawn anew before the frame
  await pause(50);
  equal(holder.style.getPropertyValue('--lean-y'), '', 'let go');
});

test('the picture of the model opened is held where it was while its page is read; one opened large flies as a copy, its tile kept', async () => {
  moving();
  const src = pictureURL();
  const left = placed(h('div'), { left: 0, top: 0, width: 400, height: 300 });
  const square = h('span', { 'data-flight': 'model:7' }, await drawnPicture(src));
  Object.assign(square.style, { display: 'block', width: '28px', height: '28px' });
  left.append(square);
  const seated = seat(square);
  const shown = placed(h('div'), { left: 500, top: 100, width: 400, height: 400 });
  land(shown, takeOff(left), 'model:7');
  equal(document.querySelectorAll('.flight').length, 1, 'held from the start');
  await until(() => !document.querySelector('.flight'), 'let go when nothing comes', 2000);

  const large = await drawnPicture(src);
  shown.append(large);
  flyTo(seated, large);
  equal(document.querySelectorAll('.flight').length, 1);
  equal(document.querySelector('.flight').contains(seated.img), true);
  await until(() => !document.querySelector('.flight'), 'landed', 1000);
  equal(large.classList.contains('is-landing'), false);
});
