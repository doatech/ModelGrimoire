import { h } from '../core/dom.js';
import { showScrolling } from '../ui/scrolling.js';
import { equal, pause, test } from './runner.js';

test('a pane is is-scrolling while it scrolls and a moment after, then not; stopping clears it', async () => {
  const pane = h('div', null, h('div'));
  pane.style.cssText = 'height: 50px; overflow-y: auto';
  pane.firstChild.style.height = '500px';
  document.body.append(pane);
  // A scroll event comes with the next frame, later on a busy machine: wait
  // for it, not for a time.
  const scrolled = (to) => new Promise((done) => {
    pane.addEventListener('scroll', done, { once: true });
    pane.scrollTop = to;
  });
  const stop = showScrolling(document, 40);
  try {
    await scrolled(100);
    equal(pane.classList.contains('is-scrolling'), true, 'while it scrolls');
    await scrolled(200);
    equal(pane.classList.contains('is-scrolling'), true, 'a scroll keeps it on');
    await pause(80);
    equal(pane.classList.contains('is-scrolling'), false, 'at rest');
    await scrolled(0);
    stop();
    equal(pane.classList.contains('is-scrolling'), false, 'stopped');
    await scrolled(100);
    equal(pane.classList.contains('is-scrolling'), false, 'nothing after stopping');
  } finally {
    pane.remove();
  }
});

test('a pane’s thumb is clear at rest and shows while it scrolls', () => {
  const pane = h('div', { class: 'scrolls' });
  document.body.append(pane);
  const thumb = () => getComputedStyle(pane).getPropertyValue('--thumb');
  try {
    equal(thumb(), 'rgba(0, 0, 0, 0)', 'at rest');
    pane.classList.add('is-scrolling');
    equal(thumb() !== 'rgba(0, 0, 0, 0)', true, `scrolling: ${thumb()}`);
  } finally {
    pane.remove();
  }
});
