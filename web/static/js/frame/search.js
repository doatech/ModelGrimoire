// Search (docs/design.md, "Search"; docs/frontend.md, "Actions and keys"):
// the rail's Search, or Ctrl+F from anywhere: one box on the stage that finds
// models, folders, collections and actions. The models, folders and
// collections are the server's (GET /api/search), asked as the text changes,
// each ask numbered and an answer to earlier text dropped; until the next
// answer comes, the last one is matched against the text as it is now. The
// actions are matched here, by the server's rules. The field keeps focus;
// the current result is its aria-activedescendant, moved by the arrows; Enter
// or a click opens it and puts it first in ui-state's recent, and an action
// counted in used. With nothing typed it lists the last five things opened,
// then the five actions used most, never a place's own Open, or else a few
// to start with. What matched in each result is marked; the foot says the
// keys.

import { h, setText } from '../core/dom.js';
import { count, counted } from '../core/format.js';
import { marked, match, rank } from '../core/match.js';
import { button } from '../ui/button.js';
import { icon } from '../ui/icons.js';
import { thumb } from '../ui/pictures.js';
import { facts } from '../ui/rows.js';
import { baseTag, tag } from '../ui/tag.js';
import { closeTop, show } from '../ui/stage.js';
import { format, parse, route } from './routes.js';

export const LIMIT = 50; // of each, as the server gives
export const RECENT = 5;
export const USED = 5; // the actions used most, listed with nothing typed
// STARTERS are the actions listed with nothing typed while none run from
// Search can be, those of them offered now: what a new library is most
// likely to want first.
export const STARTERS = ['add.link', 'library.scan', 'library.check-updates', 'library.identify-all'];
const MAX_USED = 100; // the actions ui-state counts, as the server holds it
const MAX_USES = 1_000_000;

const kindLabel = (kinds, id) => kinds.find((k) => k.kind === id)?.label ?? id;

// folderWords writes a folder in the library as people read it: spaced
// slashes, its library folder first where there are several.
export function folderWords(folder, roots = []) {
  const path = folder.path ? folder.path.split('/').join(' / ') : '';
  const root = roots.find((r) => r.id === folder.root);
  if (roots.length > 1 && root) return path ? `${root.label} › ${path}` : root.label;
  return path || root?.label || '';
}

// folderMarked is a folder's words with what text matched in its path
// marked, as marked parts: the path is what is matched, and its slashes are
// spaced as people read them.
export function folderMarked(text, folder, roots = []) {
  const words = folderWords(folder, roots);
  if (!folder.path) return [{ text: words, hit: false }];
  const parts = marked(text, folder.path).map((p) => ({ ...p, text: p.text.split('/').join(' / ') }));
  const before = words.slice(0, words.length - parts.reduce((n, p) => n + p.text.length, 0));
  return before ? [{ text: before, hit: false }, ...parts] : parts;
}

// drawMarked draws marked parts: what matched in --text, never bolder, so
// no word changes width (design.md, "Type"). A span, not a <mark>: a
// contrast theme gives a mark its own pair (MarkText) on a ground it then
// takes away, and the letters would go.
export const drawMarked = (parts) => parts.map((p) => (p.hit ? h('span', { class: 'search-hit' }, p.text) : p.text));

// The key each result is kept by in recent: its route, or an action's id.
export const keyOf = {
  model: (m) => format(route('model', { id: m.id })),
  folder: (f) => format(route('library', { item: 'folder', root: f.root, path: f.path })),
  collection: (c) => format(c.favourites ? route('library', { item: 'favourites' }) : route('library', { item: 'collection', id: c.id })),
  action: (a) => `action:${a.id}`,
};

// stillMatches keeps what an answer to earlier text holds that the text as
// it is now still matches, in the answer's order.
export function stillMatches(answer, text) {
  if (!answer) return { models: [], folders: [], collections: [] };
  const keep = (list, words) => list.filter((x) => match(text, words(x)) !== null);
  return {
    models: keep(answer.models, (m) => m.name),
    folders: keep(answer.folders, (f) => f.path),
    collections: keep(answer.collections, (c) => c.name),
  };
}

// A place's own Open action ("Open Tidy up") repeats the rail and the
// sidebar: it is listed only once something is typed.
const opensPlace = (a) => a.title.startsWith('Open ');

// results groups what matches: the models, the folders and collections
// (the collections first when they match as well), and the actions, ranked
// here with the recent ones first among equals. Nothing typed, it is the
// recent things (as recentItems resolved them), then the actions used most
// (used counts them by id), five at most, none never used; with none of
// those to list, the STARTERS offered.
export function results({ text, answer, actions, recent = [], recentItems = [], used = {} }) {
  const typed = text.trim() !== '';
  const groups = [];
  if (!typed) {
    if (recentItems.length) groups.push({ id: 'recent', label: 'Recent', items: recentItems });
    const shown = new Set(recentItems.map((r) => r.key));
    const listable = (a) => !opensPlace(a) && !shown.has(keyOf.action(a));
    const most = actions.filter((a) => used[a.id] > 0 && listable(a))
      .sort((a, b) => used[b.id] - used[a.id] || a.title.localeCompare(b.title)).slice(0, USED);
    const listed = most.length ? most : STARTERS.map((id) => actions.find((a) => a.id === id)).filter((a) => a && listable(a));
    if (listed.length) groups.push({ id: 'actions', label: 'Actions', items: listed.map((a) => ({ type: 'action', key: keyOf.action(a), item: a })) });
    return groups;
  }
  const ranked = rank(actions, text, { text: (a) => a.title, key: keyOf.action, recent, limit: LIMIT }).map((r) => r.item);
  const a = stillMatches(answer, text);
  const models = a.models.slice(0, LIMIT).map((m) => ({ type: 'model', key: keyOf.model(m), item: m }));
  const places = [
    ...a.collections.map((c) => ({ type: 'collection', key: keyOf.collection(c), item: c, m: match(text, c.name) })),
    ...a.folders.map((f) => ({ type: 'folder', key: keyOf.folder(f), item: f, m: match(text, f.path) })),
  ].sort((x, y) => x.m.rank - y.m.rank).slice(0, LIMIT).map(({ m, ...rest }) => rest);
  if (models.length) groups.push({ id: 'models', label: 'Models', items: models });
  if (places.length) groups.push({ id: 'places', label: 'Folders and collections', items: places });
  if (ranked.length) groups.push({ id: 'actions', label: 'Actions', items: ranked.map((x) => ({ type: 'action', key: keyOf.action(x), item: x })) });
  return groups;
}

// matchWords says what matched, for a screen reader (the group heads count
// it on screen): "3 models, 2 folders or collections and 4 actions match
// “moon”".
export function matchWords(groups, text) {
  const n = (id) => groups.find((g) => g.id === id)?.items.length ?? 0;
  const counts = [[n('models'), 'model'], [n('places'), 'folder or collection', 'folders or collections'], [n('actions'), 'action']].filter(([c]) => c > 0);
  if (!counts.length) return noneWords(text);
  const parts = counts.map(([c, one, many]) => counted(c, one, many));
  const list = parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}` : parts[0];
  const one = counts.length === 1 && counts[0][0] === 1;
  return `${list} ${one ? 'matches' : 'match'} “${text.trim()}”`;
}

// noneWords is the one line where the rows would be when nothing matches.
export const noneWords = (text) => `Nothing matches “${text.trim()}”. Try fewer letters.`;

// updateWords is a model's update tag, as its Library row says it: "1.3 is
// out".
export const updateWords = (m) => (m.newer ? `${m.newer.replace(/^v(?=\d)/i, '')} is out` : 'An update is out');

// PICTURES_AT_ONCE is how many first pictures Search fetches at a time; the
// models it lists first are asked first.
const PICTURES_AT_ONCE = 4;

// remember puts key first in recent, at most five.
export const remember = (recent, key) => [key, ...recent.filter((k) => k !== key)].slice(0, RECENT);

// countUse counts one more run of the action id in used, keeping the 100
// used most (id among them).
export function countUse(used, id) {
  const next = { ...used, [id]: Math.min((used?.[id] ?? 0) + 1, MAX_USES) };
  const ids = Object.keys(next);
  if (ids.length > MAX_USED) delete next[ids.filter((k) => k !== id).sort((a, b) => next[a] - next[b])[0]];
  return next;
}

let shown = null; // the box on the stage: {input}

// openSearch shows Search, or gives its field focus again if it shows.
export function openSearch(app) {
  if (shown?.input.isConnected) {
    shown.input.focus();
    return;
  }
  const input = h('input', { class: 'search-input', type: 'text', role: 'combobox', 'aria-label': 'Search models, folders and actions',
    placeholder: 'Search models, folders and actions', 'aria-expanded': 'true', 'aria-controls': 'search-list', 'aria-autocomplete': 'list',
    autocomplete: 'off', spellcheck: 'false' });
  const list = h('div', { class: 'search-list scrolls', id: 'search-list', role: 'listbox', 'aria-label': 'Results' });
  // What matched is counted on screen by the group heads; a screen reader
  // is told it here.
  const said = h('div', { class: 'visually-hidden', 'aria-live': 'polite' });
  // A search that couldn't be asked says why, with Try again: made once and
  // kept outside the listbox (no place for a button), so a draw never takes
  // the button with focus away. A press asks again from the field, where
  // focus belongs in Search.
  const why = h('p');
  const again = button('Try again', { kind: 'ghost', small: true, onclick: () => {
    input.focus();
    ask();
  } });
  const failedBox = h('div', { class: 'search-none search-failed', role: 'status', hidden: true }, why, again);
  // The foot says the keys, as facts.
  const foot = h('div', { class: 'search-foot' }, facts(['↑↓ to move', 'Enter to open', 'Esc to close']));
  const box = h('div', { class: 'search', role: 'dialog', 'aria-label': 'Search' },
    h('label', { class: 'search-head' }, icon('search'), input), list, failedBox, foot, said);

  let answer = null;
  let failed = ''; // why the newest ask couldn't be answered, in words
  let asked = 0; // the number of the newest ask
  let groups = [];
  let flat = []; // the results in order
  let at = 0; // the current one's place in flat
  let recentItems = [];
  let recentRead = !app.stores.ui.get().recent.length; // until then, the line saying there are none waits
  // The models' first pictures, fetched as blobs (an <img> can't send the
  // token), each once while Search is open, and freed when it closes.
  const pics = new Map(); // id → object URL, '' while asked or if it can't be had
  const waiting = [];
  let fetching = 0;
  const cover = () => app.stores.settings.get()?.settings?.pictures?.coverAdult !== false;
  const pump = () => {
    while (fetching < PICTURES_AT_ONCE && waiting.length) {
      const id = waiting.shift();
      fetching++;
      app.api.blob(`/api/models/${id}/pictures/0`)
        .then((b) => {
          if (!shown) return;
          pics.set(id, URL.createObjectURL(b));
          draw();
        })
        .catch(() => {})
        .finally(() => {
          fetching--;
          pump();
        });
    }
  };
  const picOf = (m) => {
    if (!m.preview) return '';
    if (!pics.has(m.id)) {
      pics.set(m.id, '');
      waiting.push(m.id);
      pump();
    }
    return pics.get(m.id);
  };

  const ctx = () => app.context({ search: true });
  const offered = () => app.actions.offered('search', ctx());

  function draw() {
    const text = input.value;
    const ui = app.stores.ui.get();
    groups = results({ text, answer, actions: offered(), recent: ui.recent, recentItems, used: ui.used ?? {} });
    flat = groups.flatMap((g) => g.items);
    at = Math.min(at, Math.max(0, flat.length - 1));
    let i = 0;
    const kinds = app.stores.kinds.get();
    const roots = app.stores.roots.get() ?? [];
    list.replaceChildren(...groups.map((g) => {
      const label = h('div', { class: 'search-label', id: `search-g-${g.id}`, role: 'presentation' }, g.label,
        text.trim() ? h('span', { class: 'search-count' }, count(g.items.length)) : null);
      return h('div', { class: 'search-group', role: 'group', 'aria-labelledby': label.id }, label,
        ...g.items.map((r) => row(r, i++, text, kinds, roots)));
    }));
    // A search that couldn't be asked says why, never that nothing matches.
    failedBox.hidden = !(failed && text.trim());
    setText(why, failedBox.hidden ? '' : failed);
    if (failedBox.hidden && !flat.length && text.trim()) list.append(h('p', { class: 'search-none' }, noneWords(text)));
    // Nothing typed and nothing to list: one line where the rows would be.
    if (!text.trim() && recentRead && !flat.length) list.prepend(h('p', { class: 'search-none' }, 'Type to find models, folders and actions.'));
    setText(said, !text.trim() || failed ? '' : matchWords(groups, text));
    current();
  }

  // row draws a result, what text matched in its name marked: a model's
  // name, a folder's path, a collection's name, an action's words.
  function row(r, i, text, kinds, roots) {
    const id = `search-r-${i}`;
    const props = { class: ['search-row', `search-row-${r.type === 'model' ? 'model' : 'place'}`], id, role: 'option', 'data-i': String(i), 'aria-selected': 'false' };
    switch (r.type) {
      case 'model': {
        const m = r.item;
        return h('div', props, thumb({ src: picOf(m), kind: m.kind, covered: Boolean(m.adult) && cover() }), h('span', { class: 'search-name' }, drawMarked(marked(text, m.name))),
          h('span', { class: 'search-words' }, facts([kindLabel(kinds, m.kind), { words: folderWords(m.folder, roots), icon: 'folder' }])),
          m.status === 'update' ? tag(updateWords(m), { state: 'new' }) : null, m.base ? baseTag(m.base) : null);
      }
      case 'folder': {
        const f = r.item;
        return h('div', props, icon('folder'), h('span', { class: 'search-title' }, drawMarked(folderMarked(text, f, roots))),
          h('span', { class: 'search-words' }, f.count === null ? '' : counted(f.count, 'model')));
      }
      case 'collection': {
        const c = r.item;
        return h('div', props, icon(c.favourites ? 'star' : 'collection'), h('span', { class: 'search-title' }, drawMarked(marked(text, c.name))),
          h('span', { class: 'search-words' }, facts(['Collection', counted(c.count, 'model')])));
      }
      default:
        return h('div', props, icon(r.item.icon ?? 'arrowRight', r.item.icon ? 16 : 10),
          h('span', { class: 'search-title' }, drawMarked(marked(text, app.actions.words(r.item, ctx())))));
    }
  }

  // current marks the current result and keeps it in view.
  function current() {
    for (const el of list.querySelectorAll('[aria-selected="true"]')) el.setAttribute('aria-selected', 'false');
    const el = list.querySelector(`[data-i="${at}"]`);
    if (!el) return input.removeAttribute('aria-activedescendant');
    el.setAttribute('aria-selected', 'true');
    input.setAttribute('aria-activedescendant', el.id);
    el.scrollIntoView({ block: 'nearest' });
  }

  async function ask() {
    const text = input.value;
    const n = ++asked;
    if (!text.trim()) return draw();
    try {
      const a = await app.api.get(`/api/search?q=${encodeURIComponent(text)}`);
      if (n !== asked) return; // an answer to earlier text
      answer = a;
      failed = '';
      draw();
    } catch (err) {
      if (n !== asked) return;
      // The last answer stands, matched against the text as it is now, and
      // why this one couldn't be had is said.
      failed = err?.message || 'Model Grimoire isn’t responding. Check that it’s still running.';
      draw();
    }
  }

  async function open(r) {
    if (!r) return;
    app.saveUi((u) => ({ recent: remember(u.recent, r.key), ...(r.type === 'action' ? { used: countUse(u.used, r.item.id) } : {}) }));
    closeTop();
    switch (r.type) {
      case 'action':
        await app.actions.run(r.item.id, app.context());
        break;
      default:
        app.go(r.key);
    }
  }

  input.addEventListener('input', () => {
    at = 0;
    draw();
    ask();
  });
  input.addEventListener('keydown', (ev) => {
    const step = { ArrowDown: 1, ArrowUp: -1, PageDown: 5, PageUp: -5 }[ev.key];
    if (step && flat.length) {
      ev.preventDefault();
      at = (at + step + flat.length) % flat.length;
      if (Math.abs(step) > 1) at = Math.max(0, Math.min(flat.length - 1, at));
      current();
    } else if (ev.key === 'Enter') {
      ev.preventDefault();
      // Not for a key held down: the Enter that opened Search, still down,
      // would open its first result.
      if (!ev.repeat) open(flat[at]);
    }
  });
  list.addEventListener('pointermove', (ev) => {
    const el = ev.target.closest('[data-i]');
    if (el && Number(el.dataset.i) !== at) {
      at = Number(el.dataset.i);
      current();
    }
  });
  list.addEventListener('mousedown', (ev) => ev.preventDefault()); // the field keeps focus
  list.addEventListener('click', (ev) => {
    const el = ev.target.closest('[data-i]');
    if (el) open(flat[Number(el.dataset.i)]);
  });

  shown = { input };
  show(box, { focus: input, onClose: () => {
    shown = null;
    waiting.length = 0;
    for (const u of pics.values()) if (u) URL.revokeObjectURL(u);
  } });
  draw();
  resolveRecent(app).then((items) => {
    recentItems = items;
    recentRead = true;
    if (!input.value.trim()) draw();
  });
}

// resolveRecent reads what the recent keys name, leaving out a thing no
// longer there.
async function resolveRecent(app) {
  const keys = app.stores.ui.get().recent;
  let collections = null;
  const out = await Promise.all(keys.map(async (key) => {
    if (key.startsWith('action:')) {
      const a = app.actions.get(key.slice(7));
      return a && app.actions.offered('search', app.context({ search: true })).includes(a) ? { type: 'action', key, item: a } : null;
    }
    const r = parse(key);
    if (!r) return null;
    try {
      if (r.place === 'model') {
        const m = await app.api.get(`/api/models/${r.id}`);
        return { type: 'model', key, item: m };
      }
      if (r.place === 'library' && r.item === 'folder') {
        if (!(app.stores.roots.get() ?? []).some((x) => x.id === r.root)) return null;
        return { type: 'folder', key, item: { root: r.root, path: r.path, count: null } };
      }
      if (r.place === 'library' && (r.item === 'collection' || r.item === 'favourites')) {
        collections ??= app.api.get('/api/collections');
        const c = (await collections).items.find((x) => (r.item === 'favourites' ? x.favourites : x.id === r.id));
        return c ? { type: 'collection', key, item: c } : null;
      }
    } catch {
      return null;
    }
    return null;
  }));
  return out.filter(Boolean);
}
