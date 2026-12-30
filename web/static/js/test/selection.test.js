import { createSelection } from '../core/selection.js';
import { equal, test } from './runner.js';

const m = (id, size = 10) => ({ id, size });

test('rows are selected by id, or all of the query except some', () => {
  const sel = createSelection((id) => id - 1);
  sel.set(m(1), true);
  sel.set(m(3), true);
  equal(sel.count(100), 2);
  equal(sel.size(), 20);
  equal(JSON.stringify(sel.body('kind:lora')), '{"ids":[1,3]}');
  sel.selectAll();
  sel.set(m(2), false);
  equal(sel.count(100), 99, 'Ctrl A, then Space takes one out');
  equal(JSON.stringify(sel.body('kind:lora')), '{"query":"kind:lora","except":[2]}');
  equal(sel.size(), null, 'what they weigh isn’t known without them');
  sel.clear();
  equal(sel.count(100), 0);
});

test('Shift over rows not read yet selects them as a range the server resolves; a pick far from it starts anew', () => {
  const sel = createSelection((id) => id - 1);
  sel.set(m(1), true);
  sel.addRange(1, 14999, null); // rows not read
  equal(JSON.stringify(sel.range), '[0,14999]', 'the pick next to it joins it');
  equal(JSON.stringify(sel.body('q')), '{"query":"q","range":[0,14999],"except":[]}');
  equal(sel.has(500, 499), true);
  sel.set(m(20000), true);
  equal(sel.range, null, 'a pick far from the range is a selection of its own');
  equal(JSON.stringify(sel.body('q')), '{"ids":[20000]}');
});

test('a pick whose model left the rows is no row next to a range from the top', () => {
  const sel = createSelection((id) => (id === 7 ? -1 : id - 1));
  sel.set(m(7), true, 6);
  sel.addRange(0, 5, null);
  equal(JSON.stringify(sel.range), '[0,5]', 'the gone pick doesn’t stretch the range');
});
