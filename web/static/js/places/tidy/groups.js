// A Tidy up list as its rows (docs/design.md, "Tidy up"): a group head for
// each reason, then that reason's items, each group a server list read in
// windows of its own (core/listwindow.js), so where every row sits is known
// from the counts before a row is read. No elements here.

import { createListWindow } from '../../core/listwindow.js';

// createGroups({read, changed, failed}): read(kind, reason, offset, limit)
// answers {data, seq} as api.read does; changed() hears that rows or their
// places changed; failed(err) a read that failed, after error says whether
// it was a group's first. set(kind, groups) shows [{reason, count}], each
// group's count standing until its list answers.
export function createGroups({ read, changed = () => {}, failed = () => {} }) {
  let groups = []; // [{reason, count, list}]
  let kind = '';
  let rows = []; // row → {head: group} or {group, at}
  let dead = false;

  const make = (reason) => {
    const g = { reason, count: 0, error: null };
    g.list = createListWindow({
      read: (q, offset, limit) => read(kind, reason, offset, limit),
      changed: () => {
        g.error = null;
        layout();
        changed();
      },
      failed: (err) => {
        // A first read that failed leaves the group with no rows to show:
        // nothing reads it again until it is asked to (refresh).
        g.error = g.list.query === null ? err : null;
        failed(err);
      },
    });
    return g;
  };

  // A group's size: its list's total once read, else the count it came
  // with. A group with none has no head.
  const sizeOf = (g) => (g.list.query !== null ? g.list.total : g.count);

  function layout() {
    rows = [];
    for (const g of groups) {
      const n = sizeOf(g);
      if (!n) continue;
      g.first = rows.length + 1;
      rows.push({ head: g });
      for (let i = 0; i < n; i++) rows.push({ group: g, at: i });
    }
  }

  return {
    // set shows kind's groups; a group of the same reason keeps its rows.
    set(k, next) {
      if (dead) return;
      const same = k === kind;
      kind = k;
      const had = new Map(same ? groups.map((g) => [g.reason, g]) : []);
      for (const g of groups) if (!same || !next.some((x) => x.reason === g.reason)) g.list.destroy();
      groups = next.map((x) => {
        const g = had.get(x.reason) ?? make(x.reason);
        g.count = x.count;
        g.list.setQuery(`${kind}/${x.reason}`);
        return g;
      });
      layout();
      changed();
    },
    get kind() {
      return kind;
    },
    get total() {
      return rows.length;
    },
    // read says whether every group has answered at least once.
    get read() {
      return groups.every((g) => g.list.query !== null);
    },
    // error is why a group's first read failed, or null.
    get error() {
      return groups.find((g) => g.error && g.list.query === null)?.error ?? null;
    },
    // at is row i: {head: {reason, count}}, or the item (undefined while it
    // isn't read).
    at(i) {
      const r = rows[i];
      if (!r) return undefined;
      if (r.head) return { head: true, reason: r.head.reason, count: sizeOf(r.head) };
      return r.group.list.at(r.at);
    },
    isHead: (i) => Boolean(rows[i]?.head),
    // groupOf is row i's group's reason, and its place in it.
    placeOf: (i) => (rows[i] && !rows[i].head ? { reason: rows[i].group.reason, at: rows[i].at } : null),
    // need reads the rows shown, first to last, group by group.
    need(first, last) {
      for (const g of groups) {
        if (g.first === undefined) continue;
        const n = sizeOf(g);
        const a = Math.max(first - g.first, 0);
        const b = Math.min(last - g.first, n - 1);
        if (a <= b) g.list.need(a, b);
      }
    },
    // indexOf is the first row of a read item, by id, or -1.
    indexOf(id) {
      for (const g of groups) {
        const j = g.list.indexOf(id);
        if (j >= 0 && g.first !== undefined) return g.first + j;
      }
      return -1;
    },
    // items are every item read, each once.
    items() {
      const seen = new Map();
      for (let i = 0; i < rows.length; i++) {
        const it = this.at(i);
        if (it && !it.head && !seen.has(it.id)) seen.set(it.id, it);
      }
      return [...seen.values()];
    },
    // refresh reads the rows shown again; a group whose first read failed
    // is asked for again.
    refresh: () => Promise.all(groups.map((g) => (g.list.query === null ? g.list.setQuery(`${kind}/${g.reason}`) : g.list.refresh()))),
    modelsChanged: (ids) => Promise.all(groups.map((g) => g.list.modelsChanged(ids))),
    quiet: () => Promise.all(groups.map((g) => g.list.quiet())),
    destroy() {
      dead = true;
      for (const g of groups) g.list.destroy();
      groups = [];
    },
  };
}
