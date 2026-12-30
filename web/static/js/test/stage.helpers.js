// A stage for the tests: the one <dialog> and the page's layers host, as
// index.html has them. Each test ends with it empty, closed by its own
// close, so the next one's dialog opens it again.

import { h } from '../core/dom.js';
import { closeTop, initStage, stageOpen } from '../ui/stage.js';
import { afterEach } from './runner.js';

let made = null;

export function testStage() {
  if (!made) {
    const stage = h('dialog', { class: 'stage' });
    const host = h('div', { class: 'layers' });
    document.body.append(stage, host);
    initStage(stage, host);
    made = { stage, host };
    afterEach(() => {
      // Bounded: a dialog's close may open another.
      for (let i = 0; stageOpen() && i < 20; i++) closeTop();
    });
  }
  return made;
}
