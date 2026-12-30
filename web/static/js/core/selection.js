// What is selected in a server list (docs/frontend.md, "Rendering"): a set
// of ids, or everything the query shows except some, or the rows from one to
// another except some (docs/api.md, "Conventions"). Select all on 20,000
// rows loads none of them, and neither does Shift over rows not read yet,
// which the server resolves. indexOf(id) is where a read model's row is, or
// -1.
export function createSelection(indexOf = () => -1) {
  let all = false;
  let range = null; // [first, last] rows, read or not
  let ids = new Set(); // the selected, or with all or a range the exceptions
  const sizes = new Map(); // id → size, for ids selected one by one
  const within = (i, [a, b]) => i >= a && i <= b;
  const at = (id, i) => (i === undefined || i < 0 ? indexOf(id) : i);
  const reset = () => {
    all = false;
    range = null;
    ids = new Set();
    sizes.clear();
  };
  const sel = {
    // has says whether a model is selected; i is its row, when known.
    has: (id, i) => (all ? !ids.has(id) : range ? within(at(id, i), range) && !ids.has(id) : ids.has(id)),
    // set selects a model or not; i is its row, when known. A model next to
    // a range joins it; one further off starts a selection of its own, as a
    // range can't hold it.
    set(m, on, i) {
      if (sel.has(m.id, i) === on) return;
      const row = at(m.id, i);
      if (range && on && !within(row, range)) {
        // A row of -1 is a model not in the rows: never next to the range.
        if (row >= 0 && row === range[0] - 1) range = [row, range[1]];
        else if (row >= 0 && row === range[1] + 1) range = [range[0], row];
        else reset();
        if (range) return;
      }
      if ((all || range !== null) === on) ids.delete(m.id);
      else ids.add(m.id);
      if (on && !all && !range) sizes.set(m.id, m.size);
      else sizes.delete(m.id);
    },
    // addRange selects the rows from a to b: models are theirs when every one
    // is read, else null, and the rows are a range. As one range is all a
    // selection sends, a range of rows not read takes in the picks next to
    // it and takes the place of those apart from it, and of a range apart.
    addRange(a, b, models) {
      const r = [Math.min(a, b), Math.max(a, b)];
      if (all || (range && r[0] <= range[1] + 1 && r[1] >= range[0] - 1)) {
        for (const id of [...ids]) if (within(indexOf(id), r)) ids.delete(id);
        if (range) range = [Math.min(range[0], r[0]), Math.max(range[1], r[1])];
        return;
      }
      if (models && !range) {
        for (const m of models) sel.set(m, true);
        return;
      }
      // A pick whose model left the rows (-1) is apart from the range.
      const rows = range ? new Set() : new Set([...ids].map((id) => indexOf(id)).filter((i) => i >= 0));
      while (rows.has(r[0] - 1)) r[0]--;
      while (rows.has(r[1] + 1)) r[1]++;
      reset();
      if (models) for (const m of models) sel.set(m, true);
      else range = r;
    },
    selectAll() {
      reset();
      all = true;
    },
    clear: reset,
    get all() {
      return all;
    },
    get range() {
      return range && [...range];
    },
    // count is how many are selected out of total.
    count: (total) => {
      if (all) return Math.max(0, total - ids.size);
      if (range) return Math.max(0, Math.min(range[1], total - 1) - range[0] + 1 - ids.size);
      return ids.size;
    },
    // size is the selected models' total size, when it is known.
    size: () => (all || range ? null : [...sizes.values()].reduce((x, y) => x + y, 0)),
    // body names the selection to a batch action.
    body: (query) => (all ? { query, except: [...ids] } : range ? { query, range: [...range], except: [...ids] } : { ids: [...ids] }),
  };
  return sel;
}

