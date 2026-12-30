// A picture's peek (docs/design.md, "Library", Rows): the pointer resting
// on a row's 28 square for a moment shows its picture larger beside it, 160
// wide at 3:4, so a model is known by its picture without the Pictures view.
// It is the picture already fetched for the square, never another fetch,
// and nothing that acts: it goes as the pointer leaves the square, at any
// press, key or scroll, and is seen, not read (the row names the model).

import { h } from '../core/dom.js';
import { layerHost } from './stage.js';

export const PEEK_REST = 400;
const GAP = 8;
const EDGE = 8;

// createPeek(root, {selector, urlOf}) hears the pointer under root: resting
// on an element that matches selector, it shows urlOf(that element) beside
// it, where urlOf answers one ('' for none: a model with no picture, or a
// covered one). It answers {el, hide, stop}.
export function createPeek(root, { selector, urlOf }) {
  const img = h('img', { alt: '', decoding: 'async', draggable: 'false' });
  const el = h('div', { class: 'picture-peek', popover: 'manual', 'aria-hidden': 'true' }, img);
  let timer = null;
  let on = null;

  function show(target) {
    const url = urlOf(target);
    if (!url || !target.isConnected) return;
    img.src = url;
    if (el.parentElement !== layerHost()) layerHost().append(el);
    if (!el.matches(':popover-open')) el.showPopover();
    const a = target.getBoundingClientRect();
    // Its size as laid out: it is drawn smaller as it comes (motion.css).
    const r = { width: el.offsetWidth, height: el.offsetHeight };
    const top = Math.max(EDGE, Math.min(a.top + (a.height - r.height) / 2, innerHeight - EDGE - r.height));
    const left = a.right + GAP + r.width <= innerWidth - EDGE ? a.right + GAP : Math.max(EDGE, a.left - GAP - r.width);
    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
    on = target;
  }
  function hide() {
    clearTimeout(timer);
    timer = null;
    if (el.matches(':popover-open')) el.hidePopover();
    on = null;
  }
  const over = (ev) => {
    const t = ev.target.closest?.(selector) ?? null;
    if (t && t === on) return;
    hide();
    if (t && root.contains(t)) timer = setTimeout(() => show(t), PEEK_REST);
  };
  const out = (ev) => {
    const t = ev.target.closest?.(selector);
    if (t && !t.contains(ev.relatedTarget)) hide();
  };
  root.addEventListener('pointerover', over);
  root.addEventListener('pointerout', out);
  root.addEventListener('pointerdown', hide, true);
  root.addEventListener('scroll', hide, { capture: true, passive: true });
  root.addEventListener('wheel', hide, { capture: true, passive: true });
  document.addEventListener('keydown', hide, true);
  return {
    el,
    hide,
    stop() {
      hide();
      root.removeEventListener('pointerover', over);
      root.removeEventListener('pointerout', out);
      root.removeEventListener('pointerdown', hide, true);
      root.removeEventListener('scroll', hide, true);
      root.removeEventListener('wheel', hide, true);
      document.removeEventListener('keydown', hide, true);
      el.remove();
    },
  };
}
