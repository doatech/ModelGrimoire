import { markKeyless } from '../ui/focus.js';
import { equal, test } from './runner.js';

test('the focus ring waits for the first key, not a modifier alone, and the stage’s keys count', () => {
  const doc = document.implementation.createHTMLDocument('');
  const press = (el, key) => el.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
  const keyless = () => doc.documentElement.classList.contains('is-keyless');
  // A dialog that keeps its keys from the document: heard before it.
  const stage = doc.createElement('dialog');
  stage.addEventListener('keydown', (ev) => ev.stopPropagation());
  doc.body.append(stage);
  markKeyless(doc);
  equal(keyless(), true, 'from the start');
  press(doc.body, 'Control');
  press(doc.body, 'Shift');
  equal(keyless(), true, 'Ctrl for the wheel, Shift for a click');
  press(stage, 'ArrowDown');
  equal(keyless(), false, 'the first key');
});
