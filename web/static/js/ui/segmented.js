// A segmented choice (docs/design.md, "Components"): a radio group of
// segments, one Tab stop, the chosen one's; the arrows, Home and End choose
// (docs/design.md, "Interaction").

import { h } from '../core/dom.js';
import { createGlide } from './motion.js';

// segmented({label, options: [{value, label}], value, onchange}) answers
// {el, value, set(value)}.
export function segmented({ label, options, value, onchange = () => {} }) {
  const el = h('div', { class: 'segmented', role: 'radiogroup', 'aria-label': label });
  const segs = options.map((o) => h('button', { type: 'button', class: 'segment', role: 'radio', 'data-value': o.value }, o.label));
  el.append(...segs);
  const glide = createGlide(el, '[aria-checked="true"]');
  let current = value;
  const draw = () => {
    for (const s of segs) {
      const on = s.dataset.value === String(current);
      s.setAttribute('aria-checked', String(on));
      s.tabIndex = on ? 0 : -1;
    }
    if (!segs.some((s) => s.tabIndex === 0) && segs[0]) segs[0].tabIndex = 0;
    glide();
  };
  const choose = (seg) => {
    if (!seg) return;
    seg.focus();
    const v = options[segs.indexOf(seg)].value;
    if (v === current) return;
    current = v;
    draw();
    onchange(v);
  };
  el.addEventListener('click', (ev) => choose(ev.target.closest('.segment')));
  el.addEventListener('keydown', (ev) => {
    // Alt with an arrow is Back and Forward (frame/keys.js).
    if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
    const i = segs.indexOf(document.activeElement);
    const n = segs.length;
    const to = { ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: n - 1 }[ev.key];
    if (to === undefined || i < 0) return;
    ev.preventDefault();
    choose(segs[(to + n) % n]);
  });
  draw();
  return {
    el,
    get value() {
      return current;
    },
    set(v) {
      current = v;
      draw();
    },
  };
}
