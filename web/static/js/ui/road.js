// The road (docs/design.md, "Components"): steps down a 1 px --line rail,
// each a 14 shape (done's tick, the working circle, a dashed ring to come),
// its title (at --weight-medium while in hand, --muted to come) over a line
// in --muted, 12 apart: a download's steps, a plan, first run's What
// happens next.

import { h, setText } from '../core/dom.js';
import { stateShape } from './states.js';

const SHAPE = { done: 'done', now: 'working', todo: 'todo' };

// road() answers {el, set(steps)}: steps are [{title, line, state, shape}],
// state 'done', 'now' or 'todo'; shape draws a step in hand that waits as
// its state (paused, needs-you, waiting), since the working circle means
// only running. A step that says what it says keeps its elements, so
// words being read or selected stay.
export function road({ label = 'Steps' } = {}) {
  const el = h('ol', { class: 'road', 'aria-label': label });
  const set = (steps) => {
    while (el.children.length > steps.length) el.lastChild.remove();
    steps.forEach((s, i) => {
      let li = el.children[i];
      if (!li) {
        li = h('li', { class: 'road-step' },
          h('span', { class: 'road-mark' }, h('span', { class: 'road-shape' }), h('span', { class: 'road-rail', 'aria-hidden': 'true' })),
          h('span', { class: 'road-words' }, h('span', { class: 'road-title' }), h('span', { class: 'road-line' }), h('span', { class: 'visually-hidden road-state' })));
        el.append(li);
      }
      const shape = s.shape ?? SHAPE[s.state];
      if (li.dataset.state !== s.state || li.dataset.shape !== shape) {
        li.dataset.state = s.state;
        li.dataset.shape = shape;
        li.className = `road-step is-${s.state}`;
        li.querySelector('.road-shape').replaceChildren(stateShape(shape, shape === 'working' ? { fraction: 0 } : {}));
      }
      setText(li.querySelector('.road-title'), s.title);
      const line = li.querySelector('.road-line');
      setText(line, s.line ?? '');
      line.hidden = !s.line;
      setText(li.querySelector('.road-state'), { paused: ', paused', 'needs-you': ', needs you', waiting: ', waiting' }[s.shape]
        ?? { done: ', done', now: ', in hand', todo: ', to come' }[s.state]);
    });
  };
  return { el, set };
}
