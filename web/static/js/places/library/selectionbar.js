// The selection bar (docs/design.md, "Library", Selecting): 44 tall on
// --raised, 20 above the panel's foot and centred, while anything is
// selected. "3 selected" and what they weigh, with a × that clears them; a
// line; Move, Add to collection, More; a line; Delete in --danger's words.
// Its buttons run the Library's actions on the selection.

import { h, setText } from '../../core/dom.js';
import { button, iconButton } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';

// createSelectionBar({clear, move, collect, more, remove}) answers {el,
// show(count, size)}: size is the selection's bytes, or null when unknown
// (a query's every model, a range of rows not read).
export function createSelectionBar({ clear, move, collect, more, remove }) {
  const countEl = h('span', { class: 'selection-count' });
  const sizeEl = h('span', { class: 'selection-size' });
  const moreBtn = button('More', { kind: 'ghost', class: 'selection-more', 'aria-haspopup': 'menu', onclick: (ev) => more(ev.currentTarget) });
  moreBtn.append(icon('chevronDown'));
  const el = h('div', { class: 'selection-bar', role: 'toolbar', 'aria-label': 'The selection', hidden: true },
    h('span', { class: 'selection-what' }, countEl, sizeEl, iconButton('close', 'Clear the selection', { small: true, class: 'selection-clear', onclick: clear })),
    h('span', { class: 'selection-line', 'aria-hidden': 'true' }),
    button('Move', { kind: 'ghost', icon: 'folder', onclick: move }),
    button('Add to collection', { kind: 'ghost', icon: 'plus', class: 'selection-collect', onclick: (ev) => collect(ev.currentTarget) }),
    moreBtn,
    h('span', { class: 'selection-line', 'aria-hidden': 'true' }),
    button('Delete', { kind: 'ghost', class: 'selection-delete', onclick: remove }));
  return {
    el,
    show(count, size) {
      el.hidden = count === 0;
      setText(countEl, `${count.toLocaleString('en-GB')} selected`);
      setText(sizeEl, size);
      el.setAttribute('aria-label', `${count.toLocaleString('en-GB')} selected`);
    },
  };
}
