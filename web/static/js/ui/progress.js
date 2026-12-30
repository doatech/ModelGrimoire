// Progress (docs/design.md, "Components"): a 4 bar, neutral, its share in
// words beside it or in its name for a screen reader. It moves as its
// value's scaleX, over 200 ms (the motion layer), or jumps with less motion.

import { h } from '../core/dom.js';

// progress({label, value, wide}) answers {el, set(value)}; value is 0 to 1,
// and label names it ("Scanning your models").
export function progress({ label, value = 0, wide = false }) {
  const fill = h('span', { class: 'progress-value' });
  const el = h('span', { class: ['progress', wide && 'progress-wide'], role: 'progressbar', 'aria-label': label, 'aria-valuemin': 0, 'aria-valuemax': 100 }, fill);
  const set = (v) => {
    const f = Math.min(Math.max(Number(v) || 0, 0), 1);
    fill.style.transform = `scaleX(${f})`;
    el.setAttribute('aria-valuenow', String(Math.round(f * 100)));
  };
  set(value);
  return { el, set };
}
