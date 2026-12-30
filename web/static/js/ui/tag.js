// Tags (docs/design.md, "Components"): 22 tall pills. A state's tag starts
// with its shape ("1.3 is out"); a base model's is plain, with no dot, as
// colour is only ever a state.

import { h } from '../core/dom.js';
import { icon } from './icons.js';
import { stateShape } from './states.js';

// tag(words, {state}): state is one of states.js's, drawn small before the
// words.
export function tag(words, { state = '' } = {}) {
  return h('span', { class: 'tag' }, state ? tagShape(state) : null, words);
}

// Done in a tag is its tick alone, at 12 in done's colour ("Matches
// Civitai", as the Files board draws it): a 10 disc's cut-out tick is too
// small to read.
function tagShape(state) {
  if (state !== 'done') return stateShape(state, { size: 10 });
  const el = icon('check', 12);
  el.classList.add('state', 'state-done');
  return el;
}

// baseTag is a base model's tag ("SDXL").
export function baseTag(base) {
  return h('span', { class: 'tag tag-base' }, base);
}
