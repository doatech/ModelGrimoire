import { createStore } from '../core/store.js';
import { deepEqual, equal, test } from './runner.js';

test('stores tell subscribers about new values only', () => {
  const s = createStore({ n: 1 });
  const seen = [];
  const stop = s.subscribe((v) => seen.push(v.n));
  s.update((v) => ({ n: v.n + 1 }));
  s.set(s.get()); // the same value: no notice
  stop();
  s.set({ n: 9 });
  deepEqual(seen, [2]);
  equal(s.get().n, 9);
});
