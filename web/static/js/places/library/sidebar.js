// The Library's sidebar (docs/design.md, "Library", Sidebar): All models,
// Favourites and Recently added, each with its count, with the items the
// bar's star added to them; Views, each with its count; Kinds with models,
// each its shape and count; Collections, each with its count, and a + that
// makes one; Folders, a tree for each library
// folder, folded at first, each with its count, and a button in its head
// that unfolds every folder or folds them all. The current item is the view
// shown.

import { count } from '../../core/format.js';
import { parse, route } from '../../frame/routes.js';

const lib = (rest) => route('library', rest);

// The first group's own three.
export const FIRST = [
  { route: lib({ item: 'all' }), label: 'All models', icon: 'layers' },
  { route: lib({ item: 'favourites' }), label: 'Favourites', icon: 'star' },
  { route: lib({ item: 'recent' }), label: 'Recently added', icon: 'clock' },
];

// firstItems are the first group's own three, each with how many models it
// holds at the right, as a kind or a folder has; a count not read yet
// (undefined) shows none.
export function firstItems(counts = {}) {
  return FIRST.map((x) => {
    const n = counts[x.route.item];
    return Number.isFinite(n) ? { ...x, count: count(n) } : x;
  });
}

// iconOf is the icon a route's item has in the sidebar.
export function iconOf(r) {
  switch (r.item) {
    case 'favourites':
      return { icon: 'star' };
    case 'recent':
      return { icon: 'clock' };
    case 'view':
      return { icon: 'filter' };
    case 'kind':
      return { kind: r.tab };
    case 'collection':
      return { icon: 'collection' };
    case 'folder':
      return { icon: 'folder' };
  }
  return { icon: 'layers' };
}

// treeItems flattens the folders' tree into the sidebar's items: a library
// folder at level 0, each folder inside below it while its parent is open.
// open is the set of keys ("root/path") of the folders open, toggle(key)
// opens or closes one, and item({root, path}) adds to each item (its menu,
// its drop).
export function treeItems(tree, open, { toggle = () => {}, item = () => ({}) } = {}) {
  const out = [];
  const walk = (root, folders, level) => {
    for (const f of folders) {
      const key = `${root}/${f.path}`;
      out.push({ route: lib({ item: 'folder', root, path: f.path }), label: f.name, icon: 'folder', count: count(f.count), level,
        open: open.has(key), key, ...(f.folders?.length ? { toggle: () => toggle(key) } : {}), ...item({ root, path: f.path }) });
      if (f.folders?.length && open.has(key)) walk(root, f.folders, level + 1);
    }
  };
  for (const r of tree) {
    const key = `${r.id}/`;
    out.push({ route: lib({ item: 'folder', root: r.id, path: '' }), label: r.label, icon: 'folder', count: count(r.count), level: 0,
      open: open.has(key), key, ...(r.folders?.length ? { toggle: () => toggle(key) } : {}), ...item({ root: r.id, path: '' }) });
    if (r.folders?.length && open.has(key)) walk(r.id, r.folders, 1);
  }
  return out;
}

// openable is the keys of the folders in the tree that have folders inside,
// the ones a caret opens.
export function openable(tree) {
  const out = [];
  const walk = (root, folders) => {
    for (const f of folders) {
      if (!f.folders?.length) continue;
      out.push(`${root}/${f.path}`);
      walk(root, f.folders);
    }
  };
  for (const r of tree) {
    if (!r.folders?.length) continue;
    out.push(`${r.id}/`);
    walk(r.id, r.folders);
  }
  return out;
}

// allFolders is the Folders head's button: it opens every folder in the tree,
// or folds them all once every one is open; null where none has folders
// inside. It acts on open, the set treeItems reads.
export function allFolders(tree, open, changed) {
  const keys = openable(tree);
  if (!keys.length) return null;
  const all = keys.every((k) => open.has(k));
  return {
    label: all ? 'Fold every folder' : 'Unfold every folder',
    icon: all ? 'foldAll' : 'unfoldAll',
    run: () => {
      if (all) open.clear();
      else for (const k of keys) open.add(k);
      changed();
    },
  };
}

// pinnedItems are the items the bar's star added to the first group, by
// their address; one whose item is gone is left out.
export function pinnedItems(pinned, nameOf, exists) {
  const out = [];
  for (const hash of pinned) {
    const r = parse(hash);
    if (!r || r.place !== 'library' || !exists(r)) continue;
    out.push({ route: r, label: nameOf(r), ...iconOf(r) });
  }
  return out;
}

export { lib };
