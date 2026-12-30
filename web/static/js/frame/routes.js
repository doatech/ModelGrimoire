// Routes (docs/frontend.md, "Rendering", The frame): the address after # to
// a place, the item its sidebar shows as current and the tab its panel
// shows, and back. The route is the one way to go somewhere: the rail, a
// sidebar item, a breadcrumb, a row and Search all set it.
//
//   #/library                         All models
//   #/library/favourites, /recent     Favourites, Recently added
//   #/library/view/12                 a saved view
//   #/library/kind/lora               a kind
//   #/library/collection/5            a collection
//   #/library/folder/r1a2b3c4d        a library folder
//   #/library/folder/r1a2b3c4d/loras/SDXL   a folder in it
//   #/model/12, #/model/12/files      a model, and its tab
//   #/downloads, #/downloads/queue/needs-you, #/downloads/history, #/downloads/log
//   #/tidy, #/tidy/updates/lora, #/tidy/space/duplicate (a list and its tab)
//   #/activity, #/activity/running, #/activity/everything/downloads (tabs only under Everything)
//   #/settings, #/settings/accounts
//   #/first-run, #/first-run/accounts
//
// A route is {place, item, id, root, path, tab}: what a place doesn't take is
// "" (or 0 for id). parse answers null for an address that names nothing.

export const PLACES = ['library', 'model', 'downloads', 'tidy', 'activity', 'settings', 'first-run'];

export const MODEL_TABS = ['overview', 'pictures', 'versions', 'files', 'metadata'];
export const DOWNLOAD_TABS = ['all', 'needs-you', 'done-today'];
export const TIDY_LISTS = ['space', 'updates', 'missing', 'unidentified', 'leftovers', 'storage'];
// Each list's tabs past All: its reasons (internal/tend), Storage's
// groupings; Updates' are kinds, which the layout names, so any word.
export const TIDY_TABS = {
  space: ['duplicate', 'fp32', 'older', 'marked', 'unidentified', 'unused', 'linked'],
  missing: ['found', 'source', 'lost'],
  unidentified: ['pages', 'unchecked', 'unknown'],
  leftovers: ['partial', 'beside', 'record', 'moving'],
  storage: ['base', 'folder', 'largest'],
};
export const ACTIVITY_ITEMS = ['everything', 'running', 'needs-you'];
export const ACTIVITY_TABS = ['all', 'downloads', 'library', 'tidy'];
export const SETTINGS_SECTIONS = ['library', 'downloads', 'files', 'pictures', 'accounts', 'automatic', 'advanced', 'about'];
export const FIRST_RUN_STEPS = ['folders', 'accounts', 'scan'];

const KIND = /^[a-z][a-z0-9_]{0,39}$/; // a kind's id
const ROOT = /^r[0-9a-f]{8}$/; // a library folder's id
const WORD = /^[a-z][a-z0-9-]{0,39}$/; // a kind's tab
const ID = /^[1-9][0-9]{0,15}$/;

// route fills in what a place leaves out.
export const route = (place, rest = {}) => ({ place, item: '', id: 0, root: '', path: '', tab: '', ...rest });

// home is where the app opens with nothing kept: the Library's All models.
export const home = () => route('library', { item: 'all' });

const decode = (s) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return null;
  }
};

// A folder's path is its parts below the library folder; none is empty, a
// dot or a dot dot, none holds a slash or a backslash (the server's own rule
// for a folder in a library folder: never a way out of it).
function folderPath(parts) {
  const out = [];
  for (const p of parts) {
    const d = decode(p);
    if (d === null || d === '' || d === '.' || d === '..' || /[\\/]/.test(d)) return null;
    out.push(d);
  }
  return out.join('/');
}

// parse reads an address's hash ("#/library/kind/lora"), or null.
export function parse(hash) {
  const text = String(hash ?? '').replace(/^#/, '');
  if (!text.startsWith('/') || text.length > 1024) return null;
  const parts = text.slice(1).split('/');
  if (parts.at(-1) === '') parts.pop(); // a slash at the end is the same place
  const [place, a = '', b = '', ...more] = parts;
  const one = (list, word, rest = {}) => (list.includes(word) ? route(place, { ...rest, item: word }) : null);
  switch (place) {
    case 'library':
      if (!a) return parts.length === 1 ? route('library', { item: 'all' }) : null;
      if ((a === 'favourites' || a === 'recent') && !b) return route('library', { item: a });
      if ((a === 'view' || a === 'collection') && ID.test(b) && !more.length) return route('library', { item: a, id: Number(b) });
      if (a === 'kind' && KIND.test(b) && !more.length) return route('library', { item: 'kind', tab: b });
      if (a === 'folder' && ROOT.test(b)) {
        const path = folderPath(more);
        return path === null ? null : route('library', { item: 'folder', root: b, path });
      }
      return null;
    case 'model':
      if (!ID.test(a) || more.length) return null;
      if (b && !MODEL_TABS.includes(b)) return null;
      return route('model', { id: Number(a), tab: b || 'overview' });
    case 'downloads':
      if (!a) return route('downloads', { item: 'queue', tab: 'all' });
      // The queue had an Active tab; an address kept from then shows All.
      if (a === 'queue' && b === 'active' && !more.length) return route('downloads', { item: 'queue', tab: 'all' });
      if (a === 'queue' && !more.length) return DOWNLOAD_TABS.includes(b || 'all') ? route('downloads', { item: 'queue', tab: b || 'all' }) : null;
      return (a === 'history' || a === 'log') && !b ? route('downloads', { item: a }) : null;
    case 'tidy':
      if (!a) return route('tidy', { item: 'space' });
      if (!TIDY_LISTS.includes(a) || more.length || (b && !(TIDY_TABS[a]?.includes(b) ?? WORD.test(b)))) return null;
      return route('tidy', { item: a, tab: b });
    case 'activity':
      if (!a) return route('activity', { item: 'everything', tab: 'all' });
      if (!ACTIVITY_ITEMS.includes(a) || more.length || (b && !ACTIVITY_TABS.includes(b))) return null;
      // Only Everything has tabs: Running's or Needs you's tab is the item.
      return route('activity', { item: a, tab: a === 'everything' ? b || 'all' : 'all' });
    case 'settings':
      // General's address, from before its one switch went to About,
      // opens the first section.
      if (!a || a === 'general') return !b ? route('settings', { item: 'library' }) : null;
      return !b ? one(SETTINGS_SECTIONS, a) : null;
    case 'first-run':
      if (!a) return route('first-run', { item: 'folders' });
      return !b ? one(FIRST_RUN_STEPS, a) : null;
  }
  return null;
}

// format writes a route as its address's hash, the shortest that parses back
// to it.
export function format(r) {
  const enc = encodeURIComponent;
  switch (r.place) {
    case 'library':
      switch (r.item) {
        case 'favourites':
        case 'recent':
          return `#/library/${r.item}`;
        case 'view':
        case 'collection':
          return `#/library/${r.item}/${r.id}`;
        case 'kind':
          return `#/library/kind/${enc(r.tab)}`;
        case 'folder':
          return `#/library/folder/${enc(r.root)}${r.path ? '/' + r.path.split('/').map(enc).join('/') : ''}`;
      }
      return '#/library';
    case 'model':
      return r.tab && r.tab !== 'overview' ? `#/model/${r.id}/${r.tab}` : `#/model/${r.id}`;
    case 'downloads':
      if (r.item === 'history' || r.item === 'log') return `#/downloads/${r.item}`;
      return r.tab && r.tab !== 'all' ? `#/downloads/queue/${r.tab}` : '#/downloads';
    case 'tidy':
      if (!r.item || (r.item === 'space' && !r.tab)) return '#/tidy';
      return r.tab ? `#/tidy/${r.item}/${r.tab}` : `#/tidy/${r.item}`;
    case 'activity':
      if (r.tab && r.tab !== 'all') return `#/activity/${r.item || 'everything'}/${r.tab}`;
      return !r.item || r.item === 'everything' ? '#/activity' : `#/activity/${r.item}`;
    case 'settings':
      return !r.item || r.item === 'library' ? '#/settings' : `#/settings/${r.item}`;
    case 'first-run':
      return !r.item || r.item === 'folders' ? '#/first-run' : `#/first-run/${r.item}`;
  }
  return '#/library';
}

// railOf is the rail's place for a route: a model's page is the Library's.
export const railOf = (r) => (r.place === 'model' ? 'library' : r.place);

// same says whether two routes are one place: the same address.
export const same = (a, b) => Boolean(a && b) && format(a) === format(b);
