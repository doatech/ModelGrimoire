// Empty (docs/design.md, "The frame", Empty): in the middle of the panel, a
// small drawing of what would be there, a title, what to do, then one main
// button and a ghost. A list with no match says so in one line where its
// rows would be (noneLine).

import { h } from '../core/dom.js';
import { button } from './button.js';
import { icon } from './icons.js';
import { deal } from './motion.js';

// The last drawn, to tell another from the same drawn again.
let last = null;

// empty({title, words, mark, main: {label, run}, ghost: {label, run}})
// answers its element. The drawing's last tile is dashed; mark, an icon's
// name, is what it holds: 'plus' only where adding is the answer, 'check'
// where there is nothing to do, none where neither is. Its tiles, then its
// words, are dealt as it comes (motion.js).
export function empty({ title, words = '', mark = '', main = null, ghost = null }) {
  const inner = h('div', { class: 'empty-inner' },
    h('div', { class: 'empty-tiles', 'aria-hidden': 'true' },
      h('span', { class: 'empty-tile' }), h('span', { class: 'empty-tile' }), h('span', { class: 'empty-tile empty-tile-dashed' }, mark ? icon(mark, 14) : null)),
    h('h2', { class: 'empty-title' }, title),
    words ? h('p', { class: 'empty-words' }, words) : null,
    main || ghost ? h('div', { class: 'empty-buttons' },
      main ? button(main.label, { kind: 'main', onclick: main.run }) : null,
      ghost ? button(ghost.label, { kind: 'ghost', onclick: ghost.run }) : null) : null);
  const el = h('div', { class: 'empty' }, inner);
  // Drawn again over itself, it stays still.
  if (!(last?.title === title && last.el.isConnected)) requestAnimationFrame(() => deal([...inner.firstChild.children, ...[...inner.children].slice(1)]));
  last = { title, el };
  return el;
}

// noneLine is a list's "nothing matches" where its rows would be, with what
// to do about it (Clear the filter).
export function noneLine(words, action = null) {
  return h('div', { class: 'rows-none' }, h('span', null, words), action ? button(action.label, { kind: 'ghost', small: true, onclick: action.run }) : null);
}
