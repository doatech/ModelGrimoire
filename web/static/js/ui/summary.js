// A view's summary (docs/design.md, "Components"): what the list under it
// comes to, over its tabs: one figure, the words that say what it is of, a
// few facts at the right, and a bar of the panel's width under them where
// the figure is a share. It holds no control: what acts stays in the bar,
// the tab row and the rows.

import { h, setText } from '../core/dom.js';
import { countTo, grow } from './motion.js';

// createSummary({facts, bar}) makes one: facts are elements at its right,
// bar the element under its line, each the view's own to fill. It answers
// {el, set({figure, words})}; with no figure it isn't shown.
export function createSummary({ facts = [], bar = null } = {}) {
  const figureEl = h('span', { class: 'summary-figure' });
  const wordsEl = h('span', { class: 'summary-words' });
  const el = h('div', { class: 'summary', hidden: true },
    h('div', { class: 'summary-line' }, figureEl, wordsEl, facts.length ? h('span', { class: 'summary-facts' }, facts) : null), bar);
  let told = '';
  let stop = () => {};
  return {
    el,
    set({ figure = '', words = '' }) {
      const comes = el.hidden && Boolean(figure);
      setText(wordsEl, words);
      el.hidden = !figure;
      if (!comes && figure === told) return;
      stop();
      told = figure;
      if (!comes) return setText(figureEl, figure);
      // First shown, its figure counts up and its bar grows with it.
      stop = countTo(figureEl, figure);
      if (bar) requestAnimationFrame(() => grow(bar));
    },
  };
}
