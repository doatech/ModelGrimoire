// Tidy up's picks (docs/design.md, "Tidy up"): the items picked, each
// with the fix chosen for it, and reading a list whole for Pick the safe
// ones. The picks are the page's; the plan is the server's.

export const READ_ALL = 1000; // a page of a list read whole
export const MAX_PICKS = 10000; // the most items a plan takes (internal/tend/plan.go)

// createPicks holds the picks, by item id: {fix, reason, frees, fixes, name}.
// An item listed under two reasons (Free up space's All) is one pick, of the
// reason of the row it was made on: the plan is asked for under that reason,
// also once the list, worked out again, shows the item under another.
export function createPicks() {
  let picked = new Map();
  const chosen = new Map(); // id → a fix chosen by hand, kept if the pick goes and comes back
  // remembered is the fix chosen by hand for an item, where its row offers
  // it: an item under two reasons has a row for each, with fixes of its own,
  // and a fix chosen on one isn't the other's to take.
  const remembered = (it) => (it.fixes.includes(chosen.get(it.id)) ? chosen.get(it.id) : undefined);
  return {
    has: (id) => picked.has(id),
    fix: (id) => picked.get(id)?.fix,
    // fixOf is the fix a row shows or takes when picked: chosen by hand,
    // else the one suggested.
    fixOf: (it) => picked.get(it.id)?.fix ?? remembered(it) ?? it.fixes[0],
    // pick picks it, with fix (chosen by hand) or the one it would take.
    pick(it, fix = null) {
      if (fix) chosen.set(it.id, fix);
      const f = fix ?? remembered(it) ?? it.fixes[0];
      picked.set(it.id, { fix: f, reason: it.reason, frees: it.frees, fixes: it.fixes, name: it.model?.name || it.name });
    },
    drop(id) {
      picked.delete(id);
    },
    toggle(it) {
      if (picked.has(it.id)) picked.delete(it.id);
      else this.pick(it);
    },
    clear() {
      picked = new Map();
    },
    // forget drops what was chosen by hand too: the item is gone.
    forget(id) {
      picked.delete(id);
      chosen.delete(id);
    },
    get count() {
      return picked.size;
    },
    ids: () => [...picked.keys()],
    name: (id) => picked.get(id)?.name ?? '',
    // items are the plan's request: [{kind, id, fix, reason}].
    items: (kind) => [...picked].map(([id, p]) => ({ kind, id, fix: p.fix, ...(p.reason ? { reason: p.reason } : {}) })),
  };
}

// readAll reads a list (of a reason, or all) whole from first to last, in
// pages, up to what a plan takes: Pick the safe ones and Shift over rows
// not read pick from every item, read or not.
export async function readAll(api, kind, reason, first = 0, last = Infinity) {
  const out = [];
  const end = Math.min(last + 1, first + MAX_PICKS);
  for (let offset = first; offset < end; offset += READ_ALL) {
    const limit = Math.min(READ_ALL, end - offset);
    const w = await api.get(`/api/tend/${kind}?reason=${encodeURIComponent(reason)}&offset=${offset}&limit=${limit}`);
    out.push(...w.items);
    if (w.items.length < limit || offset + limit >= w.total) break;
  }
  return out.slice(0, MAX_PICKS);
}
