import { h } from '../core/dom.js';
import { keepSelecting } from '../ui/selecting.js';
import { equal, test } from './runner.js';

// A pointer down at one place, then the click a drag ends with at another.
function drag(el, from, to) {
  el.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: from, clientY: 10 }));
  el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, clientX: to, clientY: 10, detail: 1 }));
}

test('a drag that selects text in a .selectable row isn’t also its click; a click, and a drag over what acts, still are', () => {
  const words = h('span', null, 'a line to read');
  const row = h('div', { class: 'selectable' }, words);
  const btn = h('button', { type: 'button' }, 'Act');
  document.body.append(row, btn);
  const stop = keepSelecting(document);
  let clicks = 0;
  row.addEventListener('click', () => clicks++);
  btn.addEventListener('click', () => clicks++);
  try {
    getSelection().selectAllChildren(words);
    drag(words, 0, 40);
    equal(clicks, 0, 'a drag that selected');

    getSelection().removeAllRanges();
    drag(words, 0, 40);
    equal(clicks, 1, 'a drag that selected nothing');

    getSelection().selectAllChildren(words);
    drag(words, 5, 6);
    equal(clicks, 2, 'a click on selected text');

    drag(btn, 0, 40);
    equal(clicks, 3, 'what isn’t selectable');
  } finally {
    getSelection().removeAllRanges();
    stop();
    row.remove();
    btn.remove();
  }
});
