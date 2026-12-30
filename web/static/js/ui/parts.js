// The parts map (docs/design.md, "Components"): a download's parts as 9
// tall cells, 3 apart, 19 to a line: done in --text-3, on the way
// --part-on, to come --track; an image named in words. A file of more parts
// than a map holds draws each cell for a run of parts, done when all of it
// is, on the way when any of it is.

import { h } from '../core/dom.js';

export const PER_LINE = 19;
export const MAX_CELLS = PER_LINE * 8;

// cellsOf turns chunks ([{start, end, done, active}]) into the cells drawn:
// 'done', 'on' or '' (to come), at most max of them.
export function cellsOf(chunks, max = MAX_CELLS) {
  const one = (c) => (c.done >= c.end - c.start ? 'done' : c.active || c.done > 0 ? 'on' : '');
  if (chunks.length <= max) return chunks.map(one);
  const out = [];
  for (let i = 0; i < max; i++) {
    const run = chunks.slice(Math.floor((i * chunks.length) / max), Math.floor(((i + 1) * chunks.length) / max)).map(one);
    out.push(run.every((x) => x === 'done') ? 'done' : run.some((x) => x !== '') ? 'on' : '');
  }
  return out;
}

// partsCount counts the parts done and on the way.
export function partsCount(chunks) {
  let done = 0;
  let on = 0;
  for (const c of chunks) {
    if (c.done >= c.end - c.start) done++;
    else if (c.active || c.done > 0) on++;
  }
  return { all: chunks.length, done, on };
}

// partsMap() answers {el, set(chunks)}.
export function partsMap() {
  const el = h('div', { class: 'parts', role: 'img' });
  const set = (chunks) => {
    const cells = cellsOf(chunks);
    while (el.children.length > cells.length) el.lastChild.remove();
    while (el.children.length < cells.length) el.append(h('span', { class: 'parts-cell' }));
    cells.forEach((c, i) => {
      const cell = el.children[i];
      cell.classList.toggle('is-done', c === 'done');
      cell.classList.toggle('is-on', c === 'on');
    });
    const n = partsCount(chunks);
    el.setAttribute('aria-label', `${n.done} of ${n.all} parts done, ${n.on} downloading`);
  };
  return { el, set };
}
