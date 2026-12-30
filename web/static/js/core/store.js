// A small observable value. Values are treated as immutable: change one by
// setting a new value, not by editing it.

export function createStore(initial) {
  let value = initial;
  const subscribers = new Set();

  const set = (next) => {
    if (Object.is(next, value)) return;
    value = next;
    for (const fn of [...subscribers]) fn(value);
  };

  return {
    get: () => value,
    set,
    update: (fn) => set(fn(value)),
    // subscribe calls fn with each new value; it returns a function that stops.
    subscribe(fn) {
      subscribers.add(fn);
      return () => subscribers.delete(fn);
    },
  };
}
