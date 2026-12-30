import { h } from '../core/dom.js';
import { createAnnouncer } from '../ui/announce.js';
import { equal, test } from './runner.js';

test('the same words twice are announced twice; old lines go', () => {
  const region = h('div', { 'aria-live': 'polite' });
  const say = createAnnouncer(region);
  say('Moved 3 models.');
  say('Moved 3 models.');
  equal(region.childElementCount, 2, 'a new line each time, so it is read again');
  say('');
  equal(region.childElementCount, 2, 'nothing to say adds nothing');
  for (let i = 0; i < 5; i++) say(`line ${i}`);
  equal(region.childElementCount, 3, 'lines read go');
  equal(region.lastElementChild.textContent, 'line 4');
});
