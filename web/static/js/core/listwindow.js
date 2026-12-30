// A server list a query shows, read in windows of 200 and cached
// (docs/frontend.md, "Rendering"): the Library's models, Tend's items. It
// holds no elements: a list asks for the rows it shows and hears when they
// change. An answer to an earlier request never overwrites a newer one, and a
// query that can't be read keeps the rows as they were, with why.

import { throttle } from './schedule.js';

export const WINDOW = 200;
// Model events that may change which models match refetch at most this often;
// an event naming a row shown refetches at once (docs/api.md, "Models in a list").
export const SETTLE_MS = 500;

// createListWindow reads through read(query, offset, limit), which answers
// {data, seq} as api.read does. changed({reset, moved}) hears every change:
// reset when the rows are a new query's, moved the first row a window read
// again holds another model in, else -1. failed(err) hears a read that failed
// for another reason than the query.
export function createListWindow({ read, changed = () => {}, failed = () => {}, settle = SETTLE_MS, throttleOpts }) {
  let query = null; // the query the rows are for
  let asked = null; // the query last asked for
  let total = 0;
  let size = 0; // the bytes of all the models matched
  let took = 0;
  let sort = '-added';
  let groups = null; // a grouped read's groups, each {key or root and path, count, size, offset}
  let readAt = null; // the clock the last read used, in ms, sent back with a range taken from it
  let error = null; // {message, start, length, query}
  let gen = 0; // bumped when the rows start belonging to another query
  let n = 0; // numbers every request
  let lastQuery = 0;
  const windows = new Map(); // index → {items, stale}
  const reading = new Map(); // index → the request number reading it
  let range = [0, 0]; // the rows last needed
  let dead = false;
  let heard = 0; // model events: one heard while a query is read reads it again
  let asking = false; // a query's first read is on its way, to replace the rows
  let waiting = false; // a refresh waits for the throttle's period
  let idlers = []; // resolves the promises of quiet()

  const url = (q, offset) => [q, offset, WINDOW];

  // setQuery shows the models q matches, once the server has answered.
  async function setQuery(q) {
    if (q === asked) return;
    asked = q;
    const mine = (lastQuery = ++n);
    const before = heard;
    asking = true;
    try {
      const { data } = await read(...url(q, 0));
      if (dead || mine !== lastQuery) return;
      asking = false;
      query = q;
      gen++;
      windows.clear();
      reading.clear();
      windows.set(0, { items: data.items, stale: false });
      ({ total, took, sort } = data);
      size = data.size ?? 0;
      groups = data.groups ?? null;
      readAt = data.at ?? null;
      error = null;
      changed({ reset: true, moved: -1 });
      if (heard !== before) refresh(); // a model changed while it was read
    } catch (err) {
      if (dead || mine !== lastQuery) return;
      asking = false;
      if (err.at) {
        error = { message: err.message, start: err.at.start, length: err.at.length, query: q };
        changed({ reset: false, moved: -1 });
      } else {
        asked = null; // asked again next time
        failed(err);
      }
      if (heard !== before) refresh(); // the rows shown stay, as they are now
    } finally {
      check();
    }
  }

  async function fetchWindow(w) {
    const mine = ++n;
    const g = gen;
    reading.set(w, mine);
    try {
      const { data } = await read(...url(query, w * WINDOW));
      if (dead || g !== gen || reading.get(w) !== mine) return;
      reading.delete(w);
      const was = windows.get(w)?.items;
      let moved = -1;
      if (was) {
        const i = data.items.findIndex((m, j) => m.id !== was[j]?.id);
        if (i >= 0) moved = w * WINDOW + i;
        else if (was.length > data.items.length) moved = w * WINDOW + data.items.length;
      }
      windows.set(w, { items: data.items, stale: false });
      total = data.total;
      size = data.size ?? 0;
      groups = data.groups ?? null;
      readAt = data.at ?? null;
      took = data.took;
      changed({ reset: false, moved });
    } catch (err) {
      if (reading.get(w) === mine) reading.delete(w);
      if (!dead && g === gen) failed(err);
    } finally {
      check();
    }
  }

  // quiet answers a promise that settles once the rows shown are as the server
  // has them: no read on its way, none waiting for the throttle. A read
  // overtaken by a newer one doesn't count (issue #107).
  const isQuiet = () => dead || (!asking && !waiting && reading.size === 0);
  function quiet() {
    if (isQuiet()) return Promise.resolve();
    return new Promise((resolve) => idlers.push(resolve));
  }
  function check() {
    if (!isQuiet() || idlers.length === 0) return;
    const now = idlers;
    idlers = [];
    for (const resolve of now) resolve();
  }

  // need says which rows are shown, first to last; windows not read yet, or
  // read before a change, are read.
  function need(first, last) {
    range = [first, last];
    if (query === null) return;
    const to = Math.min(last, total - 1);
    for (let w = Math.floor(first / WINDOW); w <= Math.floor(to / WINDOW); w++) {
      const got = windows.get(w);
      if ((!got || got.stale) && !reading.has(w)) fetchWindow(w);
    }
  }

  // refresh reads the rows shown again, and the total with them; rows not
  // shown are read again when they are.
  function refresh() {
    if (query === null || dead || asking) return; // the query on its way reads them
    for (const win of windows.values()) win.stale = true;
    reading.clear();
    // The first window gives the total even while no row is shown.
    if (total === 0) fetchWindow(0);
    else need(...range);
    check(); // the reads overtaken may have been all that was on its way
  }
  const throttled = throttle(() => {
    waiting = false;
    refresh();
    check();
  }, settle, throttleOpts);
  const settled = () => {
    waiting = true;
    throttled(); // at once, which ends the wait, or when the period is up
  };
  settled.cancel = () => {
    throttled.cancel();
    waiting = false;
  };

  const shows = (ids) => {
    const [first, last] = range;
    for (let w = Math.floor(first / WINDOW); w <= Math.floor(last / WINDOW); w++) {
      if (windows.get(w)?.items.some((m) => ids.has(m.id))) return true;
    }
    return false;
  };

  return {
    setQuery,
    need,
    // modelsChanged hears model events: the rows shown are read again at
    // once when one of them is named, else a moment later, as any change may
    // add a model to the query or take one out. It answers quiet(), so
    // other reads can wait for the rows the person sees (issue #107).
    modelsChanged(ids) {
      heard++;
      if (shows(new Set(ids))) {
        settled.cancel();
        refresh();
      } else settled();
      return quiet();
    },
    refresh() {
      heard++;
      refresh();
      return quiet();
    },
    quiet,
    // at is row i, or undefined while it isn't read.
    at(i) {
      return windows.get(Math.floor(i / WINDOW))?.items[i % WINDOW];
    },
    // loaded is every row read, in no order.
    *loaded() {
      for (const win of windows.values()) yield* win.items;
    },
    // indexOf is where a read model is among the rows, or -1.
    indexOf(id) {
      for (const [w, win] of windows) {
        const i = win.items.findIndex((m) => m.id === id);
        if (i >= 0) return w * WINDOW + i;
      }
      return -1;
    },
    get query() {
      return query;
    },
    // asking says whether the query last asked has its answer on the way. A
    // query asked again once answered isn't read again, so nothing comes.
    get asking() {
      return asking;
    },
    get total() {
      return total;
    },
    get size() {
      return size;
    },
    get took() {
      return took;
    },
    get sort() {
      return sort;
    },
    // groups are the groups of a grouped read, as the last answer gave
    // them, so each head's place is known before its rows are read; null
    // for a read with no grouping.
    get groups() {
      return groups;
    },
    // readAt is the clock the last answer was read by (the list's at), so
    // a range taken from it names the rows it showed ("this week", "7d").
    get readAt() {
      return readAt;
    },
    get error() {
      return error;
    },
    destroy() {
      dead = true;
      settled.cancel();
      check();
    },
  };
}
