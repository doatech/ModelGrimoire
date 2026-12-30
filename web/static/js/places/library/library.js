// The Library (docs/design.md, "Library"):
// its sidebar, and a panel of the models the sidebar's item, the filters, the
// base model's tab and Display options choose, in grouped rows or as
// pictures; selecting, the selection bar, a model's menu, Rename the file,
// Move, Delete, Add to collection and the drag onto the sidebar. The rows are
// windows of the server's list (core/listwindow.js), read as they are shown
// and again on model events; the server filters, sorts, groups and counts.

import { h, setText } from '../../core/dom.js';
import { bytes, count, counted, kindsWord, serviceName } from '../../core/format.js';
import { createLatest, createViewCounts } from '../../core/insync.js';
import { createListWindow } from '../../core/listwindow.js';
import { createSelection } from '../../core/selection.js';
import { throttle } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { format, route, same } from '../../frame/routes.js';
import { folderWords } from '../../frame/search.js';
import { button, iconButton, setBusy } from '../../ui/button.js';
import { confirmDialog } from '../../ui/dialog.js';
import { empty, noneLine } from '../../ui/empty.js';
import { focusables } from '../../ui/focus.js';
import { identifyFromLink } from '../../ui/identifylink.js';
import { icon } from '../../ui/icons.js';
import { createListFocus, typeAhead, typed } from '../../ui/listfocus.js';
import { closeMenu, openMenu } from '../../ui/menu.js';
import { thumb } from '../../ui/pictures.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { closePopover, togglePopover } from '../../ui/popover.js';
import { openPage, pageSite } from '../../ui/openpage.js';
import { createPeek } from '../../ui/peek.js';
import { bringBack, offloadable, openOffload } from '../../ui/modeldialogs.js';
import { progress } from '../../ui/progress.js';
import { drawHead, tipWhenCut } from '../../ui/rows.js';
import { layerHost } from '../../ui/stage.js';
import { fillTo, stateShape } from '../../ui/states.js';
import { createList } from '../../ui/vlist.js';
import { openCollections, openDelete, openMove, openNameDialog, renameField } from './dialogs.js';
import { displayName, displayOf, displayPopover, keep } from './display.js';
import { filterPopover, nameField } from './filter.js';
import { createPictures, firstPicture } from './pictures.js';
import { compose, fold, nameWords, pills, RECENT, removeTerm, scopeOf, withWords, wordsOf } from './querytext.js';
import { drawBlank, drawModelRow, drawTile, groupTitle, rowKey, rowsOf, showFor, starPressed, tileKey, tileLayout, twinNames } from './rows.js';
import { createSelectionBar } from './selectionbar.js';
import { allFolders, firstItems, iconOf, lib, pinnedItems, treeItems } from './sidebar.js';
import { identifying, workCount, workOf, workWords } from '../../core/work.js';

const MIME = 'application/x-modelgrimoire-models';
// LISTS_KEPT is how many lists left the Library keeps the place of.
export const LISTS_KEPT = 12;

export function libraryPlace(app) {
  let views = [];
  let collections = [];
  let kinds = []; // [{key, count}], the kinds with models
  let total; // the models in the library, as the kinds' read counts them
  let recent; // the models Recently added holds
  let tree = [];
  const open = new Set(); // the folders open in the sidebar's tree
  const filtersOf = new Map(); // a view's address → its filters, as changed here
  const baseOf = new Map(); // a view's address → its base model's tab
  const baseLabels = new Map(); // a base model's folded spelling → its label, as the tab rows read them
  let lastRoute = lib({ item: 'all' });
  // The lists left (a model opened, another list, another place), by their
  // address: each one's scroll, focused model and selection, given back when
  // the Library shows it again, so Back through several lists finds each as
  // it was. The newest LISTS_KEPT are kept; one is taken as it shows.
  const left = new Map();
  let current = null; // the panel's controller while the Library shows
  let dragging = null; // {body, count, ids}: rows dragged from the list
  const pictures = createPictures({ fetch: firstPicture(app.api), changed: () => current?.redraw() });
  const changed = () => app.emit('sidebar.changed');
  // The models the Library asked to identify by id, by their job, until it
  // ends: their rows say they wait their turn.
  const identifyAsked = new Map();

  // A view's count heard in views.counted is kept over the one an older
  // read of the views carries (createViewCounts).
  const viewCounts = createViewCounts({ update: (fn) => (views = fn(views)) });
  const known = { views: false, collections: false }; // read once: an id not in them is gone
  // An answer read before a collections.changed heard doesn't undo it: a
  // collection added meanwhile would read as gone.
  const newer = createLatest();
  const read = {
    views: async () => {
      const { data, seq } = await app.api.read('/api/views');
      views = data.items.map((v) => viewCounts.fresh(v, seq));
      known.views = true;
    },
    collections: async () => {
      const { data, seq } = await app.api.read('/api/collections');
      if (!newer('collections', seq)) return;
      collections = data.items;
      known.collections = true;
    },
    kinds: async () => {
      const got = await app.api.get('/api/models?group=kind&limit=0');
      kinds = got.groups;
      total = got.total;
    },
    recent: async () => (recent = (await app.api.get(`/api/models?q=${encodeURIComponent(RECENT)}&limit=0`)).total),
    tree: async () => (tree = (await app.api.get('/api/tree')).items),
  };
  const reread = (...which) => Promise.all(which.map((w) => read[w]().catch(() => {}))).then(changed);
  // The collections too: a model removed leaves them with no event of
  // their own, and their counts show.
  const rereadCounts = throttle(() => reread('kinds', 'recent', 'tree', 'collections'), 1000);
  app.on('loaded', () => reread('views', 'collections', 'kinds', 'recent', 'tree'));
  app.on('collections.changed', (d, ev) => {
    if (!newer('collections', ev.id)) return;
    collections = d.items;
    known.collections = true;
    changed();
    current?.scopeChanged();
  });
  app.on('views.counted', (d, ev) => {
    viewCounts.counted(d.items, ev.id);
    changed();
  });
  app.on('roots.changed', () => reread('tree'));
  app.on('library.changed', () => rereadCounts());
  for (const ev of ['models.changed', 'models.removed']) app.on(ev, (d) => {
    if (ev === 'models.changed') for (const id of d.ids) pictures.retry(id);
    else for (const l of left.values()) if (l.sel) unselect(l.sel, d.ids);
    rereadCounts();
  });

  const kindLabel = (id) => app.stores.kinds.get().find((k) => k.kind === id)?.label ?? id;
  const roots = () => app.stores.roots.get() ?? [];
  const words = (f) => folderWords(f, roots());
  const favouritesId = () => collections.find((c) => c.favourites)?.id;

  // nameOf is what the sidebar calls the item a route shows.
  function nameOf(r) {
    switch (r.item) {
      case 'favourites':
        return 'Favourites';
      case 'recent':
        return 'Recently added';
      case 'view':
        return views.find((v) => v.id === r.id)?.name ?? 'A view';
      case 'kind':
        return kindsWord(kindLabel(r.tab));
      case 'collection':
        return collections.find((c) => c.id === r.id)?.name ?? 'A collection';
      case 'folder':
        return words({ root: r.root, path: r.path }) || 'A folder';
    }
    return 'All models';
  }

  // gone is a view, a collection or a library folder a route names that
  // isn't there (removed, or never was): its list says so, and asks for no
  // rows, where its scope would be the whole library.
  const gone = (r) => (r.item === 'view' && known.views && !views.some((v) => v.id === r.id))
    || (r.item === 'collection' && known.collections && !collections.some((c) => c.id === r.id))
    || (r.item === 'folder' && app.stores.roots.get() !== null && !roots().some((x) => x.id === r.root));

  const exists = (r) => {
    switch (r.item) {
      case 'view':
        return views.some((v) => v.id === r.id);
      case 'collection':
        return collections.some((c) => c.id === r.id);
      case 'folder':
        return roots().some((x) => x.id === r.root);
      case 'kind':
        return true;
    }
    return false;
  };

  // The sidebar's menus (design.md, "Interaction", Menus): a view's, a
  // collection's and a folder's.
  const at = (el, opts) => (opts.pointer ? { x: opts.x, y: opts.y } : { anchor: el });
  const viewMenu = (v) => (el, opts) => openMenu([
    [{ label: 'Open', icon: 'filter', run: () => app.go(lib({ item: 'view', id: v.id })) }],
    [{ label: 'Rename…', icon: 'pencil', run: () => renameView(v) }, { label: 'Remove…', icon: 'trash', danger: true, run: () => removeView(v) }],
  ], { ...at(el, opts), label: v.name });
  const collectionMenu = (c) => (el, opts) => openMenu([
    [{ label: 'Open', icon: 'collection', run: () => app.go(lib({ item: 'collection', id: c.id })) }],
    [{ label: 'Rename…', icon: 'pencil', run: () => renameCollection(c) }, { label: 'Remove…', icon: 'trash', danger: true, run: () => removeCollection(c) }],
  ], { ...at(el, opts), label: c.name });
  const folderMenu = (f) => (el, opts) => {
    const sel = current?.selectedBody();
    openMenu([
      [{ label: 'Open', icon: 'folder', run: () => app.go(lib({ item: 'folder', root: f.root, path: f.path })) },
        { label: 'Show in folder', icon: 'external', run: () => app.api.send('POST', '/api/folders/reveal', f).catch((err) => app.problem(err.message)) }],
      ...(sel ? [[{ label: 'Move the selected models here', icon: 'folder', run: () => current?.moveTo(f) }]] : []),
      ...(f.path ? [[{ label: 'Hide this folder', icon: 'eyeOff', run: () => hideFolder(f) }]] : []),
    ], { ...at(el, opts), label: words(f) });
  };

  // A drop of the rows dragged: onto a collection they join it; onto a
  // folder Move opens with it chosen (a library folder: its folder for their
  // kind, asked of the server once a drag).
  let kindFolder = null; // {root, folder or a promise}, for the drag under way
  const collectionDrop = (c) => ({
    over: () => {
      if (!dragging) return null;
      return say(`Add ${counted(dragging.count, 'model')} to ${c.name}`);
    },
    drop: () => {
      const d = dragging;
      app.api.send('POST', `/api/collections/${c.id}/add`, d.body).catch((err) => app.problem(err.message));
    },
  });
  const folderDrop = (f) => ({
    over: () => {
      if (!dragging) return null;
      if (dragging.folders && dragging.folders.every((x) => x.root === f.root && x.path === f.path)) return say(`${dragging.count === 1 ? 'It is' : 'They are'} in ${words(f)} already`, false);
      if (!f.path) {
        if (kindFolder?.root !== f.root) {
          kindFolder = { root: f.root, folder: null };
          const mine = kindFolder;
          app.api.send('POST', '/api/models/kind-folder', { ...dragging.body, root: f.root }).then((a) => (mine.folder = a.folder)).catch(() => {});
        }
        const to = kindFolder.folder ?? f;
        return say(`Move ${counted(dragging.count, 'model')} to ${words(to)}`);
      }
      return say(`Move ${counted(dragging.count, 'model')} to ${words(f)}`);
    },
    drop: () => {
      const d = dragging;
      const to = !f.path && kindFolder?.root === f.root && kindFolder.folder ? kindFolder.folder : f;
      // The list dragged from opens it, and closes it if its rows change.
      current?.move(d, to);
    },
  });

  // The drag chip at the pointer: what is carried, and over a target what a
  // drop would do, or why it can't.
  const chip = h('div', { class: 'drag-chip', popover: 'manual', 'aria-hidden': 'true' });
  const say = (text, takes = true) => {
    setText(chip, text);
    chip.classList.toggle('is-refused', !takes);
    return takes ? text : null;
  };
  addEventListener('dragover', (ev) => {
    if (!dragging) return;
    chip.style.transform = `translate(${ev.clientX + 14}px, ${ev.clientY + 14}px)`;
    if (!ev.target.closest?.('.sidebar-item')) say(counted(dragging.count, 'model'));
  });

  // The tree is folded at first, but the folder shown is the current item:
  // the folders above it open as it is shown, however it came (a reload,
  // Search), and may be folded again while it stays.
  let openedFor = '';
  const openTo = (r) => {
    if (r.item !== 'folder' || openedFor === format(r)) return;
    openedFor = format(r);
    if (!r.path) return;
    const parts = r.path.split('/');
    open.add(`${r.root}/`);
    for (let i = 1; i < parts.length; i++) open.add(`${r.root}/${parts.slice(0, i).join('/')}`);
  };

  function sidebar(r) {
    if (r.place === 'library') {
      lastRoute = r;
      openTo(r);
    }
    const ui = app.stores.ui.get();
    return {
      title: 'Library',
      current: r.place === 'library' ? r : lastRoute,
      // The Library's More: its items named as Search finds them.
      menu: () => [['library.scan', 'library.check-updates', 'library.identify-all'].map((id) => {
        const a = app.actions.get(id);
        return { label: a.title, icon: a.icon, run: () => app.run(id) };
      })],
      groups: [
        { id: 'library.first', items: [...firstItems({ all: total, favourites: collections.find((c) => c.favourites)?.count, recent }), ...pinnedItems(ui.pinned, nameOf, exists)] },
        ...(views.length ? [{ id: 'library.views', label: 'Views', items: views.map((v) => ({ route: lib({ item: 'view', id: v.id }), label: v.name, icon: 'filter',
          count: v.count === null ? null : count(v.count), menu: viewMenu(v) })) }] : []),
        ...(kinds.length ? [{ id: 'library.kinds', label: 'Kinds', items: kinds.map((k) => ({ route: lib({ item: 'kind', tab: k.key }), label: kindsWord(kindLabel(k.key)), kind: k.key, count: count(k.count) })) }] : []),
        { id: 'library.collections', label: 'Collections', add: { label: 'New collection', run: () => newCollection() },
          items: collections.filter((c) => !c.favourites).map((c) => ({ route: lib({ item: 'collection', id: c.id }), label: c.name, icon: 'collection', count: count(c.count),
            menu: collectionMenu(c), drop: collectionDrop(c) })) },
        { id: 'library.folders', label: 'Folders', add: allFolders(tree, open, changed), items: treeItems(tree, open, {
          toggle: (key) => {
            if (open.has(key)) open.delete(key);
            else open.add(key);
            changed();
          },
          item: (f) => ({ menu: folderMenu(f), drop: folderDrop(f) }),
        }) },
      ],
    };
  }

  // Views and collections: made, renamed and removed by name, through the
  // name dialog; a removal asks first.
  const refusal = (err) => (err.field === 'name' || err.field === 'query' ? err.message : (app.problem(err.message), ''));
  function saveView(query) {
    openNameDialog({ title: 'Save as a view', label: 'Name', action: 'Save the view', run: async (name) => {
      try {
        const v = await app.api.send('POST', '/api/views', { name, query });
        await reread('views');
        app.go(lib({ item: 'view', id: v.id }));
        return '';
      } catch (err) {
        return refusal(err);
      }
    } });
  }
  function renameView(v) {
    openNameDialog({ title: 'Rename this view', label: 'Name', value: v.name, action: 'Rename', run: async (name) => {
      try {
        await app.api.send('PATCH', `/api/views/${v.id}`, { name });
        await reread('views');
        return '';
      } catch (err) {
        return refusal(err);
      }
    } });
  }
  async function removeView(v) {
    if (!(await confirmDialog({ title: `Remove ${v.name}?`, line: 'The view goes; its models stay where they are.', yes: 'Remove the view' }))) return;
    try {
      await app.api.send('DELETE', `/api/views/${v.id}`);
      app.saveUi((u) => ({ pinned: u.pinned.filter((p) => p !== format(lib({ item: 'view', id: v.id }))) }));
      await reread('views');
      if (same(app.stores.route.get(), lib({ item: 'view', id: v.id }))) app.go(lib({ item: 'all' }));
    } catch (err) {
      app.problem(err.message);
    }
  }
  function newCollection(then = null) {
    openNameDialog({ title: 'New collection', label: 'Name', action: 'Make the collection', run: async (name) => {
      try {
        const c = await app.api.send('POST', '/api/collections', { name });
        await then?.(c);
        return '';
      } catch (err) {
        return refusal(err);
      }
    } });
  }
  function renameCollection(c) {
    openNameDialog({ title: 'Rename this collection', label: 'Name', value: c.name, action: 'Rename', run: async (name) => {
      try {
        await app.api.send('PATCH', `/api/collections/${c.id}`, { name });
        return '';
      } catch (err) {
        return refusal(err);
      }
    } });
  }
  async function removeCollection(c) {
    if (!(await confirmDialog({ title: `Remove ${c.name}?`, line: 'The collection goes; its models stay in the library.', yes: 'Remove the collection' }))) return;
    try {
      await app.api.send('DELETE', `/api/collections/${c.id}`);
      if (same(app.stores.route.get(), lib({ item: 'collection', id: c.id }))) app.go(lib({ item: 'all' }));
    } catch (err) {
      app.problem(err.message);
    }
  }
  // The hidden folders are read again before each PUT, Undo's too: a folder
  // hidden meanwhile stays hidden.
  const hiddenFolders = async () => (await app.api.get('/api/hidden-folders')).folders ?? [];
  async function showFolderAgain(f) {
    try {
      await app.api.send('PUT', '/api/hidden-folders', { folders: (await hiddenFolders()).filter((x) => x.root !== f.root || x.path !== f.path) });
    } catch (err) {
      app.problem(err.message);
    }
  }
  async function hideFolder(f) {
    try {
      await app.api.send('PUT', '/api/hidden-folders', { folders: [...await hiddenFolders(), f] });
      app.done(`${words(f)} is hidden. Settings › Library shows it again.`, { label: 'Undo', run: () => showFolderAgain(f) });
      if (same(app.stores.route.get(), lib({ item: 'folder', root: f.root, path: f.path }))) app.go(lib({ item: 'all' }));
    } catch (err) {
      app.problem(err.message);
    }
  }

  // The actions (docs/frontend.md, "Actions and keys"): what a model's menu,
  // the selection bar, the bar's More and Search run. Each acts on what the
  // menu was on, else the selection, else the focused row's model.
  const target = (ctx) => current?.target(ctx) ?? null;
  const one = (ctx) => target(ctx)?.one ?? null;
  const some = (ctx) => (target(ctx)?.count ?? 0) > 0;
  const n = (ctx) => target(ctx)?.count ?? 0;
  // many is an action's words counting a selection; each opens a dialog,
  // so ends in an ellipsis ("Move 3…").
  const many = (word) => (ctx) => `${n(ctx) > 1 ? `${word} ${n(ctx).toLocaleString('en-GB')}` : word}…`;
  // Search hides the rows under its scrim, so there a model's action acts
  // only on the selection, never on the row with focus, and names it:
  // "Delete the 3 selected models…".
  const chosen = (c) => (!c.search || (c.selected ?? 0) > 0) && some(c);
  const theSelected = (c) => (n(c) === 1 ? 'the selected model' : `the ${n(c).toLocaleString('en-GB')} selected models`);
  const send = (path, extra = {}) => (ctx) => {
    const t = target(ctx);
    if (t) app.api.send('POST', path, { ...t.body, ...extra }).catch((err) => app.problem(err.message));
  };
  async function identify(ctx) {
    const t = target(ctx);
    if (!t) return;
    try {
      const { job } = await app.api.send('POST', '/api/models/identify', t.body);
      if (!t.body.ids || !job) return;
      identifyAsked.set(job, t.body.ids);
      current?.redraw();
      // Its end may be heard before this answer, or by a load.
      app.jobEnded(job).then(() => {
        identifyAsked.delete(job);
        current?.redraw();
      });
    } catch (err) {
      app.problem(err.message);
    }
  }
  // openPageOf opens a model's page on its service, read as its own page
  // reads it: on the service's own site at once, else after the ask.
  async function openPageOf(id) {
    try {
      const m = await app.api.get(`/api/models/${id}`);
      if (m.service?.page) openPage(app, m.service.page, { ask: !pageSite(m) });
      else app.problem('Its page isn’t known.');
    } catch (err) {
      app.problem(err.message);
    }
  }
  const actions = [
    { id: 'model.open', title: 'Open', icon: 'file', when: (c) => Boolean(one(c)), run: (c) => app.go(route('model', { id: one(c).id })) },
    { id: 'model.favourite', title: 'Add to Favourites', icon: 'star', when: some,
      say: (c) => (one(c)?.favourite ? 'Remove from Favourites' : 'Add to Favourites'), run: (c) => current?.favourite(target(c)) },
    { id: 'model.collect', title: 'Add to collection', icon: 'plus', when: some, run: (c) => current?.collect(target(c), c.from),
      items: (c) => [[...collections.map((x) => ({ label: x.name, icon: x.favourites ? 'star' : 'collection', run: () => {
        app.api.send('POST', `/api/collections/${x.id}/add`, target(c).body).catch((err) => app.problem(err.message));
      } })), { label: 'New collection…', icon: 'plus', run: () => newCollection((nc) => app.api.send('POST', `/api/collections/${nc.id}/add`, target(c).body)) }]] },
    { id: 'model.move', title: 'Move…', icon: 'folder', when: chosen, say: (c) => (c.search ? `Move ${theSelected(c)}…` : many('Move')(c)), search: true,
      run: (c) => current?.move(target(c)) },
    { id: 'model.rename', title: 'Rename the file', icon: 'pencil', when: (c) => Boolean(one(c)) && one(c).shards === 1 && one(c).state !== 'missing', run: (c) => current?.rename(one(c)) },
    { id: 'model.update-check', title: 'Check for updates', icon: 'arrowDown', when: chosen, say: (c) => (c.search ? `Check ${theSelected(c)} for updates` : null),
      search: true, run: send('/api/models/update-check') },
    { id: 'model.identify', title: 'Identify', icon: 'search', when: (c) => some(c) && (!one(c) || (!one(c).source && !one(c).linked)), run: (c) => identify(c) },
    { id: 'model.identify-link', title: 'Identify from a link…', icon: 'link', when: (c) => Boolean(one(c)) && !one(c).source && !one(c).linked,
      run: (c) => identifyFromLink(app, { id: one(c).id, name: one(c).file }) },
    { id: 'model.page', title: 'Open its page', icon: 'external', when: (c) => Boolean(serviceName(one(c)?.source)),
      say: (c) => (serviceName(one(c)?.source) ? `Open its page on ${serviceName(one(c).source)}` : null), run: (c) => openPageOf(one(c).id) },
    { id: 'model.reveal', title: 'Show in folder', icon: 'folder', when: (c) => Boolean(one(c)), run: (c) => app.api.send('POST', `/api/models/${one(c).id}/reveal`, {}).catch((err) => app.problem(err.message)) },
    // Mark as adult, on its own where it is seen: Unmark as adult on one
    // that is, and on a selection whose every model is; it makes them adult
    // while any of them isn't, else not adult (spec.md). Then the keep and
    // remove marks, in one list.
    { id: 'model.adult', title: 'Mark as adult', icon: 'eyeOff', when: some,
      say: (c) => (target(c)?.adult ? 'Unmark as adult' : 'Mark as adult'), run: (c) => send('/api/models/adult', { adult: !target(c)?.adult })(c) },
    { id: 'model.mark', title: 'Mark', icon: 'flag', when: some, run: () => {},
      items: (c) => [
        [['Keep', 'keep'], ['Remove', 'remove'], ['Clear the mark', '']].map(([label, mark]) => ({ label, run: () => send('/api/models/mark', { mark })(c) })),
      ] },
    { id: 'model.offload', title: 'Offload…', icon: 'tray', when: (c) => chosen(c) && (!one(c) || offloadable(one(c))),
      say: (c) => (c.search ? `Offload ${theSelected(c)}…` : many('Offload')(c)), search: true,
      run: (c) => current?.offload(target(c)) },
    { id: 'model.bring-back', title: 'Bring back', icon: 'download', when: (c) => chosen(c) && (!one(c) || Boolean(one(c).offloaded)),
      say: (c) => (c.search ? `Bring back ${theSelected(c)}` : null), search: true,
      run: (c) => { const t = target(c); if (t) bringBack(app, t.body); } },
    { id: 'model.delete', title: 'Delete…', icon: 'trash', danger: true, when: chosen, say: (c) => (c.search ? `Delete ${theSelected(c)}…` : many('Delete')(c)),
      search: true, run: (c) => current?.remove(target(c)) },
    { id: 'model.undo-move', title: 'Undo the move', run: (c) => app.api.send('POST', '/api/models/move/undo', { job: c.job }).catch((err) => app.problem(err.message)) },
    { id: 'library.select-all', title: 'Select all', icon: 'check', search: true, when: (c) => c.place === 'library', run: () => current?.selectAll() },
    { id: 'library.save-view', title: 'Save as a view…', icon: 'filter', search: true, when: (c) => c.place === 'library', run: () => current?.saveView() },
    { id: 'library.identify-all', title: 'Identify unidentified models', icon: 'search', search: true,
      run: () => app.api.send('POST', '/api/models/identify', { all: true }).catch((err) => app.problem(err.message)) },
  ];
  for (const a of actions) app.actions.add(a);
  app.actions.add({ id: 'library.scan', title: 'Scan for new files', icon: 'layers', search: true,
    run: () => app.api.send('POST', '/api/library/scan', {}).catch((err) => app.problem(err.message)) });
  app.actions.add({ id: 'library.check-updates', title: 'Check all for updates', icon: 'arrowDown', search: true,
    run: () => app.api.send('POST', '/api/models/update-check', { query: '' }).catch((err) => app.problem(err.message)) });

  // A menu item from an action, in ctx; null where it isn't offered.
  const itemOf = (id, ctx) => {
    const a = app.actions.get(id);
    if (!a || (a.when && !a.when(ctx))) return null;
    const items = a.items?.(ctx);
    return { label: app.actions.words(a, ctx), icon: a.icon, action: id, danger: a.danger, items: items ?? undefined, run: () => a.run(ctx) };
  };
  // The model's menu (Menu board): groups of four or fewer. A selection's
  // leaves out what acts on one.
  const MENU = [['model.open', 'model.page'], ['model.favourite', 'model.collect', 'model.move', 'model.rename'],
    ['model.update-check', 'model.identify', 'model.identify-link', 'model.reveal'], ['model.adult', 'model.mark'], ['model.offload', 'model.bring-back', 'model.delete']];
  const menuGroups = (ctx, layout = MENU) => layout.map((g) => g.map((id) => itemOf(id, ctx)).filter(Boolean)).filter((g) => g.length);

  function mount(panel, r) {
    current = createLibraryView(app, panel, r, {
      nameOf, gone, kindLabel, words, roots, pictures, menuGroups, favouritesId, filtersOf, baseOf, baseLabels, saveView, newCollection, identifyAsked,
      collections: () => collections, views: () => views, kinds: () => kinds, tree: () => tree, rereadViews: () => reread('views'),
      drag: (d) => {
        dragging = d;
        kindFolder = null;
        if (d) {
          say(counted(d.count, 'model'));
          layerHost().append(chip);
          chip.showPopover();
        } else if (chip.isConnected) {
          chip.hidePopover();
          chip.remove();
        }
      },
      removeView, renameView, removeCollection,
      left: (hash) => {
        const l = left.get(hash) ?? null;
        left.delete(hash);
        return l;
      },
      leave: (l) => {
        if (!l) return;
        left.delete(l.hash);
        left.set(l.hash, l);
        if (left.size > LISTS_KEPT) left.delete(left.keys().next().value);
      },
    });
    const view = current;
    return {
      update: (next) => view.update(next),
      unmount: () => {
        view.destroy();
        if (current === view) current = null;
      },
      context: () => view.context(),
      home: () => view.home(),
      keys: view.keys,
    };
  }

  return { sidebar, mount };
}

// createLibraryView draws the Library's panel for a route and keeps it in
// step; its own state lives while it shows.
function createLibraryView(app, panel, r0, lib0) {
  const { nameOf, kindLabel, words, roots, pictures, menuGroups, favouritesId, filtersOf, baseOf, baseLabels, identifyAsked } = lib0;
  const gone = () => lib0.gone(r);
  let r = r0;
  let hash = format(r);
  let d = displayOf(app.stores.ui.get(), displayName(r, hash));
  // A list of one kind, or grouped by kind, doesn't say the kind on each row.
  const rowParts = () => (r.item === 'kind' || d.group === 'kind' ? d.show.filter((id) => id !== 'kind') : d.show);
  let rows = rowsOf(null, 0);
  let twins = new Set(); // the names more than one row read has: those rows show their folder
  let loading = true;
  let failedWith = null;
  let lastTotal = -1;
  // Move or Add to collection, open or still being read for: each {body,
  // name, close}. A body with a query names rows the server works out when
  // the action is sent (a range, or all the query matches).
  const over = new Set();
  let menuOn = 0; // the model whose menu is open
  let renaming = null; // {id, field}
  let focusedId = null; // the model of the focused row, which focus follows as rows move
  const favPending = new Map(); // id → favourite, shown before the server answers
  const heads = new Map(); // a group's key → its row's item, kept while its group is the same
  let tileAt = 0; // the Pictures view's focused tile, among the models
  let layout = null; // the Pictures view's lines
  let bases = []; // the base models' tab row: [{key, count}]
  let work = null; // the job on the library's models the bar shows (core/work.js)
  let scan = null; // work, while it is the scan
  let workTimer = 0;
  let dead = false;

  // The list as it was left, to give back once its rows are read; its
  // selection is the one it had.
  let back = lib0.left(format(r0));
  const look = back?.look ?? { indexOf: () => -1 };
  look.indexOf = (id) => lw.indexOf(id);
  const sel = back?.sel ?? createSelection((id) => look.indexOf(id));
  const cover = () => app.stores.settings.get()?.settings?.pictures?.coverAdult !== false;
  const uncovered = new Set();

  // The panel's parts.
  const pinBtn = iconButton('pin', 'Pin to the sidebar', { class: 'library-pin', 'aria-pressed': 'false', onclick: () => pin() });
  const more = iconButton('more', 'More', { class: 'library-more', 'aria-haspopup': 'menu', onclick: () => viewMore() });
  const listBtn = iconButton('list', 'List', { 'aria-pressed': 'true', class: 'library-layout', onclick: () => setDisplay({ layout: 'list' }) });
  const picsBtn = iconButton('tiles', 'Pictures', { 'aria-pressed': 'false', class: 'library-layout', onclick: () => setDisplay({ layout: 'pictures' }) });
  const tabs = pillTabs({ label: 'Base models', tabs: [{ id: '*', label: 'All', count: '' }], chosen: '*', onchange: (id) => {
    baseOf.set(hash, id === '*' ? '' : id);
    ask();
  } });
  const pillsEl = h('span', { class: 'library-pills' });
  // Filter by name: the query's words, typed in the tab row (nameWords).
  const { el: nameEl, input: nameInput } = nameField();
  const filterBtn = button('Filter', { kind: 'pill', icon: 'filter', class: 'library-filter', 'aria-haspopup': 'dialog', 'aria-expanded': 'false', onclick: () => openFilter() });
  const displayBtn = button('Display', { kind: 'pill', icon: 'sliders', class: 'library-display', 'aria-haspopup': 'dialog', 'aria-expanded': 'false', onclick: () => openDisplay() });
  const scanBar = progress({ label: '' }); // named for the work it shows
  const workCountEl = h('span', { class: 'library-work-count' });
  // The bar is neutral: the working circle beside it says the state, filling
  // as the work goes, turning with no end known, where the bar isn't.
  let workShape = stateShape('working');
  const stopBtn = button('Stop', { kind: 'pill', class: 'library-stop', onclick: () => work && app.api.send('POST', `/api/jobs/${work.id}/stop`, {}).catch((err) => app.problem(err.message)) });
  const scanBits = h('span', { class: 'library-scan', hidden: true }, workShape, scanBar.el, workCountEl, stopBtn);
  const parts = panelParts({
    crumbs: [{ label: 'Library', route: route('library', { item: 'all' }), icon: crumbIcon(r) }, { label: nameOf(r) }],
    buttons: [pinBtn, more],
    switches: [scanBits, listBtn, picsBtn],
    tabs: [h('div', { class: 'library-tabs' }, tabs.el, pillsEl), nameEl],
    tools: [filterBtn, displayBtn],
  }, app.go);
  const reading = h('div', { class: 'library-reading', hidden: true });
  const scroller = h('div', { class: 'library-list scrolls', role: 'grid', 'aria-label': 'Models', 'aria-multiselectable': 'true', tabindex: '-1' });
  const none = h('div', { class: 'library-none', hidden: true });
  const bar = createSelectionBar({
    clear: () => clearSelection(true),
    move: () => api.move(target({})),
    collect: (b) => api.collect(target({}), b),
    more: (b) => openMenu(menuGroups(app.context({}), [['model.update-check', 'model.identify'], ['model.adult', 'model.mark']]), { anchor: b, label: 'More' }),
    remove: () => api.remove(target({})),
  });
  parts.list.append(reading, scroller, none);
  panel.replaceChildren(...parts.parts, bar.el);

  // The rows: windows of the server's list.
  const lw = createListWindow({
    // The list's query is its grouping and its text: another grouping of the
    // same text is other rows.
    read: (key, offset, limit) => {
      const { group, text } = keyParts(key);
      return app.api.read(`/api/models?q=${encodeURIComponent(text)}${group ? `&group=${group}` : ''}&offset=${offset}&limit=${limit}`);
    },
    changed: rowsChanged,
    failed: (err) => {
      if (lw.query !== null) return;
      loading = false;
      failedWith = err;
      drawAll();
    },
  });

  // rowsChanged draws the rows as the list window has them, on each of its
  // answers: a new query's from the top with nothing selected, the list
  // left's where it was left.
  function rowsChanged({ reset, moved }) {
    loading = false;
    failedWith = null;
    // What is open for rows that changed closes before anything is sent: the
    // server would work them out as they are now, not as they were shown.
    const left = [...over].filter((o) => o.body.query !== undefined && (reset || lw.total !== lastTotal || (moved >= 0 && moved <= (o.body.range?.[1] ?? Infinity))));
    for (const o of left) o.close();
    let said = false;
    // Coming back to the list left: the same query keeps its place.
    const again = reset && back?.query === lw.query ? back : null;
    if (reset) back = null;
    if (again) {
      focusedId = again.focusedId;
      tileAt = again.tileAt;
      if (sel.range && lw.total !== again.total) {
        sel.clear();
        said = true;
        app.done('The list changed, so the selection was cleared.');
      }
    } else if (reset) {
      sel.clear();
      renaming = null;
      focusedId = null;
      heads.clear();
    } else if (sel.range && (lw.total !== lastTotal || (moved >= 0 && moved <= sel.range[1]))) {
      sel.clear();
      said = true;
      app.done('The list changed, so the selection was cleared.');
    }
    lastTotal = lw.total;
    rows = rowsOf(lw.groups, lw.total);
    twins = twinNames(lw.loaded());
    // A query that can't be read says why under Filter's field, the rows
    // as they were.
    filterOpen?.invalid(lw.error && lw.error.query === asking() ? lw.error.message : '');
    if (again) {
      const j = lw.indexOf(again.focusedId);
      focus?.set(j >= 0 ? rows.row(j) : again.at);
    } else if (reset) {
      scroller.scrollTop = 0;
      focus?.set(0);
      tileAt = 0;
    }
    const waited = document.activeElement === scroller;
    // Focus in the selection bar (also given back to it by what closed)
    // goes with the bar when the selection is cleared.
    const inBar = bar.el.contains(document.activeElement);
    drawAll();
    if (again) scroller.scrollTop = again.scrollTop;
    if (!reset) follow();
    if (waited || (inBar && bar.el.hidden)) home()?.focus({ preventScroll: true });
    // A selection cleared for the same change has said so.
    if (left.length && !said) app.done(`The list changed, so ${left[0].name} was closed.`);
  }

  // openOver opens Move or Add to collection for body, and keeps it while it
  // is open: open(signal, closed) closes it when signal aborts (the rows the
  // server was to work out changed, or the Library is left), and calls closed
  // once it has closed.
  function openOver(body, name, open) {
    const stop = new AbortController();
    const mine = { body, name, close: () => stop.abort() };
    over.add(mine);
    open(stop.signal, () => over.delete(mine));
  }

  // The Pictures view draws no heads, so it asks the list ungrouped: Order by
  // is the whole of its order.
  const groupBy = () => (d.layout === 'pictures' || d.group === 'none' ? '' : d.group);
  const query = () => compose({ scope: scopeOf(r, { views: lib0.views(), collections: lib0.collections(), roots: roots() }),
    filters: filters(), base: baseOf.get(hash) ?? '', order: d.order });
  const filters = () => filtersOf.get(hash) ?? (r.item === 'view' ? lib0.views().find((v) => v.id === r.id)?.query ?? '' : '');
  const scopeAndFilters = () => compose({ scope: scopeOf(r, { views: lib0.views(), collections: lib0.collections(), roots: roots() }), filters: filters() });

  // The list and its focus, made again when the layout or the row height
  // changes.
  let list = null;
  let focus = null;
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 36;
  const headItem = (g) => {
    const key = `${g.key ?? ''}|${g.root ?? ''}|${g.path ?? ''}|${g.count}`;
    if (!heads.has(key)) heads.set(key, { head: g });
    return heads.get(key);
  };
  const itemAt = (i) => {
    const g = rows.head(i);
    return g ? headItem(g) : lw.at(rows.model(i));
  };
  const shown = (m) => (m && favPending.has(m.id) ? { ...m, favourite: favPending.get(m.id) } : m);
  // A model shown by another picture than the one fetched for it has it
  // fetched again.
  const picOf = (m) => (m.preview ? pictures.url(m.id, m.lead) ?? '' : '');
  const isCovered = (m) => m.adult && cover() && !uncovered.has(m.id);
  const identifyingOf = (m) => identifying(m, app.stores.jobs.get(), identifyAsked);

  function makeList() {
    list?.destroy();
    focus?.destroy();
    scroller.replaceChildren();
    scroller.classList.toggle('is-pictures', d.layout === 'pictures');
    if (d.layout === 'pictures') return makeTiles();
    const compact = d.height === 'compact';
    const rowH = compact ? '--row-compact-h' : '--row-h';
    list = createList(scroller, {
      height: rowH,
      extra: (item) => (item?.head ? headH() - list.rowH : 0),
      make: () => h('div', { class: 'row', role: 'row' }),
      need: (first, last) => {
        const a = Math.max(0, rows.model(first) < 0 ? rows.model(first + 1) : rows.model(first));
        lw.need(a, Math.max(a, rows.model(last) < 0 ? rows.model(last - 1) : rows.model(last)));
      },
      state: (i, item) => {
        if (!item || item.head) return '';
        const m = shown(item);
        const j = rows.model(i);
        return rowKey({ show: showFor(m, rowParts(), twins), selected: sel.has(m.id, j), box: sel.count(lw.total) > 0, picture: `${picOf(m)}${isCovered(m) ? 'c' : ''}`,
          menu: menuOn === m.id, compact, renaming: renaming?.id === m.id, identifying: identifyingOf(m) });
      },
      draw: (el, item, i) => {
        el.setAttribute('aria-rowindex', String(i + 1));
        if (item?.head) {
          drawHead(el, { title: groupTitle(item.head, d.group, { kindLabel: (k) => kindsWord(kindLabel(k)), folderWords: words }), count: item.head.count.toLocaleString('en-GB') });
          el.setAttribute('role', 'row');
          el.removeAttribute('draggable');
          return;
        }
        el.setAttribute('role', 'row');
        if (!item) {
          drawBlank(el, { compact });
          el.removeAttribute('draggable');
          return;
        }
        const m = shown(item);
        const j = rows.model(i);
        const had = renaming?.id === m.id && document.activeElement === renaming.field.input;
        // The row's own button with focus (the star pressed, its More) is
        // drawn anew: focus goes to the one in its place, never to the page.
        const own = el.dataset.id === String(m.id) ? ownButtons(el).indexOf(document.activeElement) : -1;
        drawModelRow(el, m, { show: showFor(m, rowParts(), twins), selected: sel.has(m.id, j), box: sel.count(lw.total) > 0, pic: picOf(m), covered: isCovered(m),
          menu: menuOn === m.id, compact, rename: renaming?.id === m.id ? renaming.field.el : null, identifying: identifyingOf(m), ctx: { folderWords: words, kindLabel } });
        el.draggable = renaming?.id !== m.id;
        if (had) renaming.field.input.focus({ preventScroll: true });
        else if (own >= 0) focusOwn(ownButtons(el)[own]);
      },
      placed: (el, i) => focus?.placed(el, i),
    });
    focus = createListFocus(list, scroller, {
      count: () => (loading ? 0 : rows.count),
      isHead: (i) => rows.head(i) !== null,
      toggle: (i) => toggle(rows.model(i)),
      extend: (from, to) => extend(rows.model(from), rows.model(to)),
      open: (i) => openModel(lw.at(rows.model(i))),
      remove: (i) => api.remove(target({ target: lw.at(rows.model(i)) })),
      rename: (i) => api.rename(lw.at(rows.model(i))),
      moved: (i) => (focusedId = lw.at(rows.model(i))?.id ?? null),
      name: (i) => lw.at(rows.model(i))?.name ?? '',
      // Shift starts from its model, as rows come and go above it.
      id: (i) => lw.at(rows.model(i))?.id,
      where: (id) => {
        const j = lw.indexOf(id);
        return j < 0 ? -1 : rows.row(j);
      },
    });
    setSource();
  }

  // follow keeps focus on its model when rows came or went above it (#300).
  // A model that left hands focus to the one in its place, as the list does.
  function follow() {
    if (!focus || d.layout === 'pictures' || focus.at < 0) return;
    const j = focusedId === null ? -1 : lw.indexOf(focusedId);
    if (j >= 0 && rows.row(j) !== focus.at) focus.set(rows.row(j));
    focusedId = lw.at(rows.model(focus.at))?.id ?? focusedId;
  }

  function setSource() {
    if (!list) return;
    if (d.layout === 'pictures') return setLines();
    // One gone shows none of the rows read before it.
    list.set(loading ? { total: 8, at: () => undefined } : gone() ? { total: 0, at: () => undefined } : { total: rows.count, at: itemAt });
  }

  // The Pictures view: lines of as many tiles as fit, the same list and one
  // focus over the tiles.
  function makeTiles() {
    list = createList(scroller, {
      make: () => h('div', { class: 'tiles-line', role: 'row' }),
      pieces: (el) => [...el.children],
      need: (first, last) => layout && lw.need(first * layout.perLine, (last + 1) * layout.perLine - 1),
      state: (i) => {
        if (!layout) return '';
        const out = [];
        for (let j = i * layout.perLine; j < Math.min(lw.total, (i + 1) * layout.perLine); j++) {
          const m = shown(lw.at(j));
          out.push(m ? `${m.id}:${tileKey({ show: d.show, selected: sel.has(m.id, j), pic: picOf(m) + (isCovered(m) ? 'c' : ''), menu: menuOn === m.id, renaming: renaming?.id === m.id, favourite: m.favourite, identifying: identifyingOf(m) })}` : '-');
        }
        return `${out.join(',')}|${sel.count(lw.total) > 0 ? 1 : 0}|${tileAt}`;
      },
      draw: (el, _item, i) => drawLine(el, i),
      placed: () => {},
    });
    focus = null;
    fit();
  }

  function drawLine(el, i) {
    el._tiles ??= [];
    const want = [];
    const box = sel.count(lw.total) > 0;
    for (let j = i * layout.perLine; j < Math.min(lw.total, (i + 1) * layout.perLine); j++) {
      const t = el._tiles[j - i * layout.perLine] ?? (el._tiles[j - i * layout.perLine] = h('div', { class: 'tile' }));
      const m = shown(lw.at(j));
      t.dataset.j = String(j);
      t.tabIndex = j === tileAt ? 0 : -1;
      // The tile's own button with focus (the star pressed) is drawn anew:
      // focus goes to the one in its place, and from its box to the tile,
      // as a row's do; the rename field, kept, keeps it.
      const was = document.activeElement;
      const had = Boolean(m) && t.dataset.id === String(m.id) && was !== t && t.contains(was);
      const own = had ? ownButtons(t).indexOf(was) : -1;
      if (m) drawTile(t, m, { show: d.show, selected: sel.has(m.id, j), pic: picOf(m), covered: isCovered(m), menu: menuOn === m.id, box,
        rename: renaming?.id === m.id ? renaming.field.el : null, identifying: identifyingOf(m), kind: kindLabel(m.kind) });
      else {
        t.className = 'tile is-reading';
        t.replaceChildren(h('span', { class: 'tile-picture' }), h('span', { class: 'tile-words' }, h('span', { class: 'row-placeholder' })));
      }
      t.draggable = Boolean(m) && renaming?.id !== m?.id;
      if (own >= 0) focusOwn(ownButtons(t)[own]);
      else if (had && document.activeElement !== was) (t.contains(was) ? was : t).focus({ preventScroll: true });
      want.push(t);
    }
    // Only the tiles that come or go are touched: a tile taken out loses focus.
    for (const t of [...el.children]) if (!want.includes(t)) t.remove();
    want.forEach((t, k) => {
      if (el.children[k] !== t) el.insertBefore(t, el.children[k] ?? null);
    });
  }

  function fit() {
    if (d.layout !== 'pictures' || !list) return;
    const width = scroller.clientWidth - 32;
    if (width <= 0) return;
    const next = tileLayout(width);
    if (layout && next.perLine === layout.perLine && next.tileW === layout.tileW) return;
    layout = next;
    scroller.style.setProperty('--tile-w', `${layout.tileW}px`);
    scroller.style.setProperty('--tile-picture-h', `${layout.pictureH}px`);
    list.setRowHeight(layout.lineH);
    setLines();
  }
  const ro = new ResizeObserver(() => fit());
  ro.observe(scroller);

  function setLines() {
    if (!layout) return;
    list.keep(Math.floor(tileAt / layout.perLine));
    list.set({ total: loading || gone() ? 0 : Math.ceil(lw.total / layout.perLine), at: (i) => i });
  }

  // Drawing what isn't a row: the bar's words, the base models, the
  // filters' pills, the scan, the empty states and the selection bar.
  function drawAll() {
    if (dead) return;
    setText(parts.bar.querySelector('.crumbs-here'), nameOf(r));
    parts.bar.querySelector('.crumbs-icon')?.replaceChildren(icon(crumbIcon(r)));
    const total = lw.total;
    const pinned = app.stores.ui.get().pinned.includes(hash);
    pinBtn.hidden = !['view', 'kind', 'collection', 'folder'].includes(r.item);
    // A view removed from its own More hides More: focus there goes home
    // once the rest is drawn (its Empty's button), never to the page.
    const hadMore = gone() && !more.hidden && more.contains(document.activeElement);
    more.hidden = gone();
    pinBtn.classList.toggle('is-on', pinned);
    pinBtn.setAttribute('aria-pressed', String(pinned));
    pinBtn.setAttribute('aria-label', pinned ? 'Unpin from the sidebar' : 'Pin to the sidebar');
    pinBtn.dataset.tip = pinBtn.getAttribute('aria-label');
    listBtn.setAttribute('aria-pressed', String(d.layout === 'list'));
    // Work says what it is and how far; else, as the tab row's chosen tab
    // counts the models, the bar says only what they weigh, and nothing for
    // none.
    picsBtn.setAttribute('aria-pressed', String(d.layout === 'pictures'));
    if (work) {
      const p = work.progress;
      parts.setWords(workWords(work));
      setText(workCountEl, workCount(work));
      scanBar.el.setAttribute('aria-label', work.title);
      scanBar.set(p?.total ? p.done / p.total : 0);
      scanBar.el.hidden = !p?.total;
      if (p?.total) fillTo(workShape, p.done / p.total);
      else if (!workShape.classList.contains('is-turning')) {
        const turning = stateShape('working');
        workShape.replaceWith(turning);
        workShape = turning;
      }
      setBusy(stopBtn, work.stopping);
      stopBtn.setAttribute('aria-label', `Stop ${work.title}`);
    } else parts.setWords(loading || failedWith || gone() || total === 0 ? '' : bytes(lw.size));
    scanBits.hidden = !work;
    drawReading();
    drawPills();
    drawNone();
    setSource();
    const count = sel.count(total);
    bar.show(count, sel.size() === null ? '' : bytes(sel.size()));
    makeRoom(count > 0);
    panel.closest('.frame')?.classList.toggle('has-bar', count > 0);
    if (hadMore) home()?.focus({ preventScroll: true });
  }

  // The pills are the filters applied: those of the rows shown, so a query
  // that can't be read changes none of them.
  const pillFilters = () => (lw.query !== null && askedFilters.has(lw.query) ? askedFilters.get(lw.query) : filters());
  // A pill says its value as the app labels it elsewhere: a kind as the
  // sidebar does, a base model as its tab, a collection, a library folder or
  // a folder as they are named; a value none of them knows, as typed.
  const named = (v, list, ...keys) => list.find((x) => keys.some((k) => fold(x[k] ?? '') === fold(v)));
  const pillLabels = {
    kind: (v) => {
      const k = named(v, app.stores.kinds.get(), 'kind', 'label', 'folder');
      return k ? kindsWord(k.label) : null;
    },
    base: (v) => baseLabels.get(fold(v)) ?? null,
    collection: (v) => lib0.collections().find((c) => c.name.toLowerCase() === v.toLowerCase())?.name ?? null,
    root: (v) => roots().find((x) => x.label.toLowerCase() === v.toLowerCase())?.label ?? null,
    path: (v) => {
      const want = v.toLowerCase();
      const find = (fs) => {
        for (const f of fs ?? []) {
          if (f.path.toLowerCase() === want) return f.path;
          const inner = find(f.folders);
          if (inner) return inner;
        }
        return null;
      };
      for (const t of lib0.tree()) {
        const p = find(t.folders);
        if (p) return p;
      }
      return null;
    },
  };
  function drawPills() {
    const f = gone() ? '' : pillFilters();
    // The words are Filter by name's, which shows those asked for, never
    // over what is being typed.
    const words = wordsOf(gone() ? '' : filters());
    if (!nameTimer && nameWords(nameInput.value) !== words) nameInput.value = words;
    setChildrenOf(pillsEl, pills(f, pillLabels).filter((p) => !p.word).map((p) => h('span', { class: 'filter-pill' },
      p.key ? h('span', { class: 'filter-pill-key' }, p.key) : null,
      h('span', { class: 'filter-pill-value' }, p.value),
      iconButton('close', 'Remove this filter', { small: true, class: 'filter-pill-remove', 'data-i': String(p.i) }))));
    tabs.update([{ id: '*', label: 'All', count: bases.reduce((s, b) => s + b.count, 0).toLocaleString('en-GB') },
      ...bases.filter((b) => b.key).map((b) => ({ id: b.key, label: b.key, count: b.count.toLocaleString('en-GB') }))], baseOf.get(hash) || '*');
  }

  // drawReading is the file a scan has in hand, as its progress names it,
  // under "Scanning now": its path from its library folder, and blank bars
  // where its base model and size will be. The bar says how far.
  function drawReading() {
    const p = scan?.progress;
    const note = p?.note ?? '';
    reading.hidden = !scan;
    if (!scan) return;
    const file = note.split('/').slice(1).join('\\') || note;
    reading.replaceChildren(
      h('div', { class: 'group-head' }, stateShape('working', { fraction: p?.total ? p.done / p.total : undefined }), h('span', { class: 'group-title' }, 'Scanning now')),
      ...(note ? [h('div', { class: 'row library-reading-row' }, thumb({ reading: true }), h('span', { class: 'library-reading-file' }, file),
        h('span', { class: 'row-placeholder row-placeholder-short' }), h('span', { class: 'row-placeholder' }))] : []));
  }

  // drawNone says what an empty list is: nothing in the view, nothing
  // matching the filters, the library with no models, or the rows that
  // couldn't be read.
  function drawNone() {
    const isGone = gone();
    const nothing = isGone || (!loading && (failedWith || lw.total === 0));
    const filtered = !isGone && Boolean(filtersOf.get(hash)?.trim() || baseOf.get(hash));
    none.hidden = !nothing;
    scroller.hidden = Boolean(nothing);
    // An empty view has nothing to choose among: no tab row.
    const bare = Boolean(nothing) && !filtered && !scan;
    if (parts.tabRow) parts.tabRow.hidden = bare;
    // Nor a way to show it otherwise, or to add it to the first group.
    listBtn.hidden = bare;
    picsBtn.hidden = bare;
    if (bare) pinBtn.hidden = true;
    if (!nothing) return none.replaceChildren();
    const name = nameOf(r);
    let el;
    if (isGone) {
      el = empty({ title: `This ${r.item} isn’t in the library any more`, words: r.item === 'folder' ? 'It was removed from Settings › Library.' : 'It was removed; its models stay in the library.',
        main: { label: 'Open the library', run: () => app.go(route('library', { item: 'all' })) } });
    } else if (failedWith) {
      el = empty({ title: 'The models couldn’t be read', words: `${failedWith.message} They are read again when you try.`, main: { label: 'Try again', run: () => {
        failedWith = null;
        loading = true;
        drawAll();
        ask();
      } } });
    } else if (filtered) {
      el = noneLine('No models match these filters.', { label: 'Clear the filter', run: () => clearFilters() });
    } else if (r.item === 'all') {
      el = empty({ title: 'No models yet', words: 'Add a model from a link, or add the folder your models are in.', mark: 'plus',
        main: { label: 'Add a model', run: () => app.run('add.open', {}) },
        ghost: { label: 'Add a library folder', run: () => app.api.send('POST', '/api/roots', { dialog: true }).catch((err) => app.problem(err.message)) } });
    } else if (r.item === 'collection') {
      const c = lib0.collections().find((x) => x.id === r.id);
      el = empty({ title: `Nothing in ${name} yet`, words: 'Drag models here from the library, or select some and choose Add to collection.', mark: 'plus',
        main: { label: 'Open the library', run: () => app.go(route('library', { item: 'all' })) },
        ghost: c ? { label: 'Remove this collection', run: () => lib0.removeCollection(c) } : null });
    } else {
      el = empty({ title: `Nothing in ${name} yet`, words: r.item === 'view' ? 'No model matches this view’s filters now.' : r.item === 'folder' ? 'This folder holds no models.' : '',
        main: { label: 'Open the library', run: () => app.go(route('library', { item: 'all' })) } });
    }
    const had = none.contains(document.activeElement);
    none.replaceChildren(el);
    if (had) focusables(none)[0]?.focus();
  }

  // Asking: the list for the query, and the base models' counts beside it.
  // The list window asks only for a query it hasn't, so asking again is free.
  const asking = () => `${groupBy()}|${query()}`;
  const askedFilters = new Map(); // a query asked → its filters
  // A view or a collection not read yet is asked for once it is: its
  // query is its own, never the whole library's.
  const unread = () => (r.item === 'view' && !lib0.views().some((v) => v.id === r.id))
    || (r.item === 'collection' && !lib0.collections().some((c) => c.id === r.id))
    || (r.item === 'folder' && !roots().some((x) => x.id === r.root));
  const ask = () => {
    if (unread()) {
      if (gone()) loading = false;
      return;
    }
    const key = asking();
    for (const k of askedFilters.keys()) if (k !== lw.query) askedFilters.delete(k);
    askedFilters.set(key, filters());
    lw.setQuery(key);
    // A query already answered isn't read again (another item of the same
    // query, Clear with no filter): rows that wait for it would wait for
    // good, so what its answer drew is drawn again, its rows or why it
    // can't be read.
    if (loading && !lw.asking) rowsChanged({ reset: lw.query === key, moved: -1 });
    readBases();
  };
  let basesAsked = 0;
  const readBases = throttle(async () => {
    const n = ++basesAsked;
    try {
      const a = await app.api.get(`/api/models?q=${encodeURIComponent(scopeAndFilters())}&group=base&limit=0`);
      if (n !== basesAsked || dead) return;
      bases = a.groups;
      for (const b of bases) if (b.key) baseLabels.set(fold(b.key), b.key);
      drawPills();
    } catch {
      // A filter that can't be read says so in Filter; the tabs stay.
    }
  }, 500);

  // Selecting.
  function toggle(j) {
    const m = lw.at(j);
    if (!m) return;
    sel.set(m, !sel.has(m.id, j), j);
    drawAll();
  }
  function extend(a, b) {
    if (a < 0) a = 0;
    if (b < 0) return;
    const lo = Math.min(a, b);
    const hi = Math.max(a, b);
    const models = [];
    for (let j = lo; j <= hi; j++) {
      const m = lw.at(j);
      if (!m) {
        models.length = 0;
        break;
      }
      models.push(m);
    }
    sel.addRange(a, b, models.length === hi - lo + 1 ? models : null);
    drawAll();
  }
  function clearSelection(refocus) {
    if (sel.count(lw.total) === 0) return false;
    const had = bar.el.contains(document.activeElement);
    sel.clear();
    drawAll();
    if (refocus || had) home()?.focus({ preventScroll: true });
    return true;
  }
  // The list's end has room for the selection bar while it shows, so the
  // last rows scroll clear of it. Taken away in view, the room would pull
  // the rows down: it goes with the bar once it is out of view.
  function makeRoom(on) {
    if (on === scroller.classList.contains('has-room')) return;
    if (!on && scroller.scrollTop > scroller.scrollHeight - scroller.clientHeight - parseFloat(getComputedStyle(scroller).paddingBottom)) return;
    scroller.classList.toggle('has-room', on);
  }
  scroller.addEventListener('scroll', () => makeRoom(sel.count(lw.total) > 0), { passive: true });
  const selectedBody = () => {
    if (sel.count(lw.total) === 0) return null;
    const b = sel.body(lw.query === null ? query() : keyParts(lw.query).text);
    if (b.range && groupBy()) b.group = groupBy();
    if (b.range && lw.readAt) b.at = lw.readAt;
    return b;
  };

  // target is what an action acts on: what the menu was on (the selection
  // when it is in it), else the selection, else the focused row's model.
  function target(ctx) {
    if (gone()) return null;
    const m = ctx.target;
    const selCount = sel.count(lw.total);
    if (m && !(selCount > 0 && sel.has(m.id))) return { body: { ids: [m.id] }, count: 1, one: shown(m), adult: Boolean(m.adult) };
    if (selCount > 0) {
      const b = selectedBody();
      const ids = b.ids ?? [];
      return { body: b, count: selCount, one: selCount === 1 && ids.length === 1 ? shown(lw.at(lw.indexOf(ids[0]))) ?? null : null, adult: selectedAdult(b) };
    }
    const f = focusedModel();
    return f ? { body: { ids: [f.id] }, count: 1, one: shown(f), adult: Boolean(f.adult) } : null;
  }
  // selectedAdult says whether every selected model is adult, as far as the
  // rows read know: one not read counts as not.
  function selectedAdult(b) {
    if (b.ids) return b.ids.every((id) => lw.at(lw.indexOf(id))?.adult === true);
    const [first, last] = b.range ?? [0, lw.total - 1];
    for (let j = first; j <= Math.min(last, lw.total - 1); j++) {
      const m = lw.at(j);
      if (!m) return false;
      if (sel.has(m.id, j) && !m.adult) return false;
    }
    return true;
  }
  const focusedModel = () => {
    if (d.layout === 'pictures') return lw.at(tileAt) ?? null;
    const i = focus?.at ?? -1;
    return i >= 0 ? lw.at(rows.model(i)) ?? null : null;
  };

  const openModel = (m) => {
    if (m) app.go(route('model', { id: m.id }));
  };

  // The model's menu: at the pointer, under a button, or at the row.
  function menuFor(m, opts) {
    // The menu open closes first: its onClose draws the list again, which
    // would take away the More this one is about to open under (its More
    // pressed again), leaving it in the window's corner.
    closeMenu();
    menuOn = m.id;
    list?.redraw();
    // The row is drawn again as its menu opens: the More pressed is the one
    // in its place now, to open under and to give focus back to.
    if (opts.anchor && !opts.anchor.isConnected) {
      const b = rowEl(m.id)?.querySelector(`[data-act="${opts.anchor.dataset.act}"]`);
      opts = { ...opts, anchor: b ?? null, returnTo: b ?? home() };
    }
    const ctx = app.context({ target: m, from: opts.anchor ?? null });
    const groups = menuGroups(ctx);
    openMenu(groups, { ...opts, label: m.name, onClose: () => {
      menuOn = 0;
      list?.redraw();
    } });
  }

  const api = {
    favourite(t) {
      if (!t) return;
      const id = favouritesId();
      if (!id) return;
      const add = t.one ? !t.one.favourite : true;
      if (t.one) {
        favPending.set(t.one.id, add);
        list?.redraw();
      }
      app.api.send('POST', `/api/collections/${id}/${add ? 'add' : 'remove'}`, t.body)
        .catch((err) => app.problem(err.message))
        .finally(() => {
          if (t.one) setTimeout(() => {
            favPending.delete(t.one.id);
            list?.redraw();
          }, 1500);
        });
    },
    collect(t, from) {
      if (!t) return;
      const anchor = from ?? (t.one ? rowEl(t.one.id)?.querySelector('[data-act="plus"]') ?? rowEl(t.one.id) : null) ?? bar.el.querySelector('.selection-collect');
      // A row's + is drawn anew as a box ticked changes the row: focus
      // comes back to the + in its place.
      const id = !from || scroller.contains(from) ? t.one?.id : null;
      const back = () => {
        const b = id && document.activeElement === document.body ? rowEl(id)?.querySelector('[data-act="plus"]') : null;
        if (b) focusOwn(b);
      };
      openOver(t.body, 'Add to collection', (signal, closed) => {
        const p = openCollections(app, { anchor, body: t.body, favourite: Boolean(t.one?.favourite), collections: lib0.collections(), onClose: () => {
          back();
          closed();
        } });
        signal.addEventListener('abort', () => p.close(), { once: true });
      });
    },
    // move opens Move for t, dest chosen first when given (a drop on a
    // folder, Move the selected models here).
    move(t, dest = null) {
      if (t) openOver(t.body, 'Move', (signal, onClose) => openMove(app, { body: t.body, count: t.count, dest, picOf: (id) => api.picOf(id), folderWords: words, signal, onClose }));
    },
    moveTo(f) {
      api.move(target({}), f);
    },
    remove(t) {
      if (t) openDelete(app, { body: t.body, picOf: (id) => api.picOf(id), nameOf: (id) => lw.at(lw.indexOf(id))?.name ?? null, roots: roots(), driveOf: (root) => app.stores.space.get().find((s) => s.root === root)?.drive ?? '' });
    },
    offload(t) {
      if (t) openOffload(app, { body: t.body, place: words, nameOf: (id) => lw.at(lw.indexOf(id))?.name ?? null });
    },
    rename(m) {
      if (!m || m.shards > 1 || m.state === 'missing') return;
      const field = renameField(app, m, { done: (renamed) => {
        renaming = null;
        list?.redraw();
        home()?.focus({ preventScroll: true });
      } });
      renaming = { id: m.id, field };
      const j = lw.indexOf(m.id);
      if (d.layout === 'pictures') tileAt = j;
      else if (focus && j >= 0) focus.set(rows.row(j));
      list.redraw();
      if (d.layout !== 'pictures' && j >= 0) list.scrollTo(rows.row(j));
      field.focus();
    },
    picOf(id) {
      const j = lw.indexOf(id);
      const m = j >= 0 ? lw.at(j) : null;
      return thumb({ src: m ? picOf(m) : '', kind: m?.kind ?? '', covered: m ? isCovered(m) : false });
    },
    selectAll() {
      if (gone()) return;
      sel.selectAll();
      drawAll();
    },
    saveView() {
      lib0.saveView(filters());
    },
  };
  const rowEl = (id) => scroller.querySelector(`[data-id="${CSS.escape(String(id))}"]`);

  // Clicks in the list: a row's own buttons, the picture square (selects),
  // a tile.
  scroller.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-act]');
    const rowElt = ev.target.closest('.row[data-id], .tile[data-id]');
    if (!rowElt) return;
    const j = rowElt.classList.contains('tile') ? Number(rowElt.dataset.j) : rows.model(rowElt._row);
    const m = lw.at(j);
    if (!m) return;
    if (b) {
      ev.stopPropagation();
      const act = { star: 'favourite', starOn: 'favourite', plus: 'collect', more: 'menu' }[b.dataset.act];
      if (act === 'favourite') {
        starPressed(m.id);
        api.favourite(target({ target: m }));
      }
      else if (act === 'collect') api.collect(target({ target: m }), b);
      else if (act === 'menu') menuFor(m, { anchor: b });
      return;
    }
    if (ev.target.closest('.rename')) return ev.stopPropagation();
    if (rowElt.classList.contains('tile')) {
      ev.stopPropagation();
      const from = tileStart();
      tileAt = j;
      if (ev.shiftKey) return extend(from, j);
      anchorTile(j);
      if (ev.ctrlKey || ev.target.closest('.tile-box')) return toggle(j);
      if (isCovered(m) && ev.target.closest('.tile-picture')) {
        uncovered.add(m.id);
        return list.redraw();
      }
      return openModel(m);
    }
    if (ev.target.closest('.picture') && !ev.ctrlKey && !ev.shiftKey) {
      ev.stopPropagation();
      focus?.set(rowElt._row);
      toggle(j);
      rowElt.focus({ preventScroll: true });
    }
  }, true);
  scroller.addEventListener('contextmenu', (ev) => {
    const rowElt = ev.target.closest('.row[data-id], .tile[data-id]');
    if (!rowElt || ev.target.closest('.rename')) return;
    const j = rowElt.classList.contains('tile') ? Number(rowElt.dataset.j) : rows.model(rowElt._row);
    const m = lw.at(j);
    if (!m) return;
    ev.preventDefault();
    menuFor(m, { x: ev.clientX, y: ev.clientY, returnTo: document.activeElement === document.body ? home() : document.activeElement });
  });
  // A name cut short is shown whole in its tooltip (design.md,
  // "Interaction"): whether it is cut is known only as drawn, so it is asked
  // as the pointer comes to the name or focus to its row or tile.
  scroller.addEventListener('pointerover', (ev) => {
    const name = ev.target.closest?.('.row-name, .tile-name');
    if (!name) return;
    if (name.scrollWidth > name.clientWidth) name.dataset.tip = name.textContent;
    else delete name.dataset.tip;
  });
  tipWhenCut(scroller, '.row[data-id], .tile[data-id]', '.row-name, .tile-name');
  // A row's picture, the pointer resting on its square, larger beside it:
  // the one fetched for the square, not covered.
  const peek = createPeek(scroller, { selector: '.library-row[data-id] > .picture', urlOf: (sq) => {
    const m = lw.at(lw.indexOf(Number(sq.parentElement.dataset.id)));
    return m && !isCovered(m) ? picOf(m) : '';
  } });
  // A right press takes no focus: focus goes back where it was (#275).
  scroller.addEventListener('mousedown', (ev) => {
    if (ev.button === 2) ev.preventDefault();
  });

  // The Pictures view's keys: the arrows across and down the tiles, and
  // letters typed to the next tile whose name starts with them, as a list's
  // (ui/listfocus.js), among the tiles read. Keys pressed in a tile's own
  // buttons and box are theirs, as in a row's.
  let tileAnchor = 0;
  let tileAnchorId; // its model, which Shift starts from wherever tiles that came or went have put it
  function anchorTile(j) {
    tileAnchor = j;
    tileAnchorId = lw.at(j)?.id;
  }
  // tileStart is the tile Shift starts from: its model's now, the focused
  // one when that model left the list (ui/listfocus.js, start).
  function tileStart() {
    if (tileAnchorId !== undefined) {
      const j = lw.indexOf(tileAnchorId);
      anchorTile(j >= 0 ? j : tileAt);
    }
    return tileAnchor;
  }
  const findTile = typeAhead();
  const goTile = (k, shift) => {
    const from = tileStart();
    tileAt = k;
    if (shift) extend(from, k);
    else anchorTile(k);
    list.keep(Math.floor(k / layout.perLine));
    list.scrollTo(Math.floor(k / layout.perLine));
    scroller.querySelector(`.tile[data-j="${k}"]`)?.focus({ preventScroll: true });
  };
  scroller.addEventListener('keydown', (ev) => {
    if (d.layout !== 'pictures' || !layout) return;
    const t = ev.target.closest('.tile[data-j]');
    if (!t || ev.target !== t || ev.altKey) return;
    const j = Number(t.dataset.j);
    const per = layout.perLine;
    const to = { ArrowRight: j + 1, ArrowLeft: j - 1, ArrowDown: j + per, ArrowUp: j - per, Home: 0, End: lw.total - 1,
      PageDown: j + per * 3, PageUp: j - per * 3 }[ev.key];
    if (to !== undefined) {
      ev.preventDefault();
      goTile(Math.max(0, Math.min(lw.total - 1, to)), ev.shiftKey);
      return;
    }
    if (typed(ev)) {
      ev.preventDefault();
      const k = findTile(ev.key, j, lw.total, (x) => lw.at(x)?.name ?? '');
      if (k >= 0) goTile(k, false);
      return;
    }
    const m = lw.at(j);
    if (!m) return;
    // Space and Enter act once for a key held down, as a row's do.
    if (ev.key === ' ') {
      ev.preventDefault();
      if (ev.repeat) return;
      anchorTile(j);
      toggle(j);
    } else if (ev.key === 'Enter') {
      ev.preventDefault();
      if (!ev.repeat) openModel(m);
    } else if (ev.key === 'Delete') {
      ev.preventDefault();
      api.remove(target({ target: m }));
    } else if (ev.key === 'F2') {
      ev.preventDefault();
      api.rename(m);
    }
  });
  scroller.addEventListener('focusin', (ev) => {
    const t = ev.target.closest?.('.tile[data-j]');
    if (t && Number(t.dataset.j) !== tileAt) {
      // A press gives its tile focus before its click comes: Shift's start
      // is found while the focused tile is still the one that had focus.
      tileStart();
      tileAt = Number(t.dataset.j);
      for (const x of scroller.querySelectorAll('.tile[tabindex="0"]')) if (x !== t) x.tabIndex = -1;
      t.tabIndex = 0;
    }
  });

  // Dragging rows: the selection's, when the row dragged is in it.
  scroller.addEventListener('dragstart', (ev) => {
    const rowElt = ev.target.closest?.('.row[data-id], .tile[data-id]');
    const id = Number(rowElt?.dataset.id);
    const j = lw.indexOf(id);
    const m = j >= 0 ? lw.at(j) : null;
    if (!m) return ev.preventDefault();
    const t = target({ target: m });
    const ids = t.body.ids;
    const folders = ids ? ids.map((x) => lw.at(lw.indexOf(x))?.folder).filter(Boolean) : null;
    ev.dataTransfer.setData(MIME, '1');
    ev.dataTransfer.effectAllowed = 'copyMove';
    ev.dataTransfer.setDragImage(h('span'), 0, 0);
    lib0.drag({ body: t.body, count: t.count, folders: folders?.length === ids?.length ? folders : null });
  });
  scroller.addEventListener('dragend', () => lib0.drag(null));

  // The filters' pills: × takes one out.
  pillsEl.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-i]');
    if (!b) return;
    setFilters(removeTerm(pillFilters(), Number(b.dataset.i)));
    filterBtn.focus();
  });

  function setFilters(text) {
    filtersOf.set(hash, text);
    ask();
    drawPills();
  }

  // Filter by name writes its words into the filters a moment after typing
  // stops (at once on Enter), so the base models' tabs, the bar's size and
  // Save as a view follow, kept per view as the filters are. Esc clears
  // the words, then, with none, leaves the field as the frame has it.
  let nameTimer = 0;
  const typedFilters = () => withWords(filters(), nameWords(nameInput.value));
  function applyName() {
    clearTimeout(nameTimer);
    nameTimer = 0;
    if (typedFilters() !== filters()) setFilters(typedFilters());
  }
  // What is typed but not asked yet stays with its view as the view goes.
  function keepName() {
    if (!nameTimer) return;
    clearTimeout(nameTimer);
    nameTimer = 0;
    filtersOf.set(hash, typedFilters());
  }
  nameInput.addEventListener('input', () => {
    clearTimeout(nameTimer);
    nameTimer = setTimeout(applyName, 150);
  });
  nameInput.addEventListener('keydown', (ev) => {
    if (ev.isComposing) return;
    if (ev.key === 'Enter') applyName();
    else if (ev.key === 'Escape' && nameInput.value) {
      ev.preventDefault();
      nameInput.value = '';
      applyName();
    }
  });
  function clearFilters() {
    const had = panel.contains(document.activeElement);
    clearTimeout(nameTimer);
    nameTimer = 0;
    filtersOf.set(hash, '');
    baseOf.set(hash, '');
    // The rows to come take focus once read: the list holds it till then.
    loading = true;
    ask();
    drawAll();
    if (had || document.activeElement === document.body) scroller.focus({ preventScroll: true });
  }

  let filterOpen = null;
  function openFilter() {
    filterOpen = null;
    const tree = lib0.tree();
    const folders = [];
    const walk = (root, fs) => fs.forEach((f) => {
      folders.push({ label: words({ root, path: f.path }), path: f.path });
      walk(root, f.folders ?? []);
    });
    tree.forEach((t) => walk(t.id, t.folders ?? []));
    const fp = filterPopover(filters(), {
      choices: { kinds: lib0.kinds().map((k) => ({ key: k.key, label: kindsWord(kindLabel(k.key)) })), bases: bases.map((b) => b.key).filter(Boolean),
        folders, collections: lib0.collections() },
      set: (text) => setFilters(text),
      // The dialog gives focus back to what opened it: the button goes with
      // the popover, so Filter, in its place.
      save: () => {
        closePopover();
        filterBtn.focus({ preventScroll: true });
        api.saveView();
      },
      clear: () => clearFilters(),
    });
    filterOpen = fp;
    const p = togglePopover(filterBtn, () => fp.el, { label: 'Filter', width: 300, focus: fp.focus, onClose: () => (filterOpen = null) });
    if (!p) filterOpen = null;
    else if (lw.error && lw.error.query === asking()) fp.invalid(lw.error.message);
  }

  function openDisplay() {
    togglePopover(displayBtn, () => displayPopover(d, (change) => setDisplay(change)), { label: 'Display options', width: 320 });
  }

  function setDisplay(change) {
    const was = d;
    const grouped = groupBy();
    keep(app, displayName(r, hash), change);
    d = { ...d, ...change };
    if (groupBy() !== grouped || d.order !== was.order) {
      if (groupBy() !== grouped) loading = true;
      ask();
    }
    if (d.layout !== was.layout || d.height !== was.height) {
      layout = null;
      makeList();
    }
    drawAll();
  }

  // The bar's pin and More.
  function pin() {
    app.saveUi((u) => ({ pinned: u.pinned.includes(hash) ? u.pinned.filter((p) => p !== hash) : [...u.pinned, hash].slice(-50) }));
    app.emit('sidebar.changed');
    drawAll();
  }
  function viewMore() {
    const v = r.item === 'view' ? lib0.views().find((x) => x.id === r.id) : null;
    openMenu([
      ...(v ? [[{ label: 'Rename this view…', icon: 'pencil', run: () => lib0.renameView(v) }, { label: 'Remove this view…', icon: 'trash', danger: true, run: () => lib0.removeView(v) }]] : []),
      // Scanning is the sidebar's More: one menu of the Library's own.
      // Select all has no icon, as a tick would read as an option ticked.
      gone() ? [] : [{ label: 'Select all', action: 'library.select-all', run: () => api.selectAll() }],
    ], { anchor: more, label: `${nameOf(r)} menu` });
  }

  // The work on the models (core/work.js): while it runs, the bar says what it
  // is and how far; a row being identified says so. Work shows once it has
  // run 400 ms, so a quick one doesn't flash.
  let identifyKey = '';
  const hearJobs = () => {
    const jobs = app.stores.jobs.get();
    const was = work;
    const next = workOf(jobs);
    work = next.job;
    scan = work?.kind === 'scan' ? work : null;
    clearTimeout(workTimer);
    if (next.soon) workTimer = setTimeout(hearJobs, next.soon - Date.now());
    if (was || work) drawAll();
    // The rows a running identify names, drawn again when it moves on.
    const key = jobs.filter((j) => /^identify/.test(j.kind) && (j.state === 'running' || j.state === 'queued')).map((j) => `${j.id}:${j.state}:${j.progress?.note ?? ''}`).join();
    if (key !== identifyKey) {
      identifyKey = key;
      list?.redraw();
    }
  };

  // Events: the rows shown read again on model events; the base models'
  // counts with them.
  const offs = [
    app.on('models.changed', (data) => {
      lw.modelsChanged(data.ids);
      readBases();
    }),
    app.on('models.removed', (data) => {
      // The models that left the library leave the selection too: picked
      // by id, they are no rows of it any more.
      const had = bar.el.contains(document.activeElement);
      if (unselect(sel, data.ids)) {
        drawAll();
        if ((had || document.activeElement === document.body) && sel.count(lw.total) === 0) home()?.focus({ preventScroll: true });
      }
      lw.modelsChanged(data.ids);
      readBases();
    }),
    app.on('loaded', () => {
      lw.refresh();
      readBases();
    }),
    app.on('sidebar.changed', () => {
      setText(parts.bar.querySelector('.crumbs-here'), nameOf(r));
      ask();
      if (gone()) drawAll();
    }),
    app.stores.jobs.subscribe(hearJobs),
    app.stores.settings.subscribe(() => list?.redraw()),
  ];

  function update(next) {
    // The item shown, chosen again (its sidebar item, the crumb on All
    // models), changes nothing: the list keeps its place and its selection.
    if (same(next, r)) return;
    closePopover();
    closeMenu();
    keepName();
    // The list left is kept as the Library's own are, its selection aside:
    // the one selection goes on to the next list, cleared.
    lib0.leave(leaving({ sel: null, look: null }));
    r = next;
    hash = format(r);
    d = displayOf(app.stores.ui.get(), displayName(r, hash));
    app.stores.driveRoot.set(r.item === 'folder' ? r.root : '');
    back = lib0.left(hash);
    sel.clear();
    renaming = null;
    loading = true;
    layout = null;
    makeList();
    ask();
    drawAll();
  }

  // leaving is what is given back if the Library shows this list again;
  // one not read yet leaves what it was to give back.
  function leaving(keep) {
    if (loading || lw.query === null) return back;
    return { hash, query: lw.query, total: lw.total, scrollTop: scroller.scrollTop, at: focus?.at ?? 0, focusedId, tileAt, ...keep };
  }

  const home = () => {
    if (loading) return scroller;
    if (!scroller.hidden) {
      if (d.layout === 'pictures') return scroller.querySelector('.tile[tabindex="0"]') ?? scroller.querySelector('.tile') ?? scroller;
      focus?.focus({ scroll: false });
      return document.activeElement && scroller.contains(document.activeElement) ? document.activeElement : focusables(scroller)[0] ?? filterBtn;
    }
    return focusables(none)[0] ?? filterBtn;
  };

  app.stores.driveRoot.set(r.item === 'folder' ? r.root : '');
  makeList();
  hearJobs();
  ask();
  drawAll();

  return {
    update,
    redraw: () => list?.redraw(),
    scopeChanged: () => ask(),
    picOf: (id) => api.picOf(id),
    target,
    selectedBody,
    favourite: api.favourite,
    collect: api.collect,
    move: api.move,
    moveTo: api.moveTo,
    remove: api.remove,
    rename: api.rename,
    selectAll: api.selectAll,
    saveView: api.saveView,
    context: () => ({ place: 'library', selected: sel.count(lw.total) }),
    home,
    keys: {
      escape: () => clearSelection(false),
      // Ctrl A, as Select all in the bar's More: every model of the list.
      selectAll: () => {
        if (gone()) return false;
        api.selectAll();
        return true;
      },
      delete: () => {
        const t = target({});
        if (!t) return false;
        api.remove(t);
        return true;
      },
      rename: () => {
        const m = focusedModel();
        if (!m) return false;
        api.rename(m);
        return true;
      },
      menu: () => {
        const m = focusedModel();
        if (!m) return false;
        const el = rowEl(m.id);
        if (el) {
          const b = el.getBoundingClientRect();
          menuFor(m, { x: b.left + 48, y: b.bottom });
        }
        return true;
      },
    },
    destroy() {
      lib0.leave(leaving({ sel, look }));
      keepName();
      dead = true;
      for (const o of [...over]) o.close();
      lw.destroy();
      peek.stop();
      list?.destroy();
      focus?.destroy();
      ro.disconnect();
      readBases.cancel?.();
      clearTimeout(workTimer);
      for (const off of offs) off();
      panel.closest('.frame')?.classList.remove('has-bar');
    },
  };
}

// crumbIcon is the breadcrumb's icon: the view's own (a kind's shape, a
// view's filter), else the Library's.
function crumbIcon(r) {
  const i = iconOf(r);
  if (i.kind) return ['checkpoint', 'lora', 'vae', 'controlnet', 'embedding', 'upscaler'].includes(i.kind) ? i.kind : 'kind';
  return r.item === 'all' ? 'tiles' : i.icon;
}

// keyParts reads the list window's query back: its grouping and its text.
function keyParts(key) {
  const at = key.indexOf('|');
  return { group: key.slice(0, at), text: key.slice(at + 1) };
}

// unselect takes the models gone out of a selection made by id (a query's
// or a range's leaves them with its rows), and says whether it did.
function unselect(sel, ids) {
  if (sel.all || sel.range) return false;
  const gone = ids.filter((id) => sel.has(id));
  for (const id of gone) sel.set({ id }, false);
  return gone.length > 0;
}

// ownButtons are a row's or a tile's own buttons, in their order.
const ownButtons = (row) => [...row.querySelectorAll('.row-buttons button, .tile-buttons button')];

// focusOwn gives focus to a row's or a tile's own button drawn anew. The
// buttons show only with focus in the row, which went with the button drawn
// over, so they are shown for the moment focus takes.
function focusOwn(b) {
  if (!b) return;
  const line = b.closest('.row-buttons, .tile-buttons');
  line.style.visibility = 'visible';
  b.focus({ preventScroll: true });
  line.style.visibility = '';
}

function setChildrenOf(parent, nodes) {
  const had = parent.contains(document.activeElement);
  parent.replaceChildren(...nodes);
  if (had) parent.parentElement?.querySelector('.library-filter')?.focus();
}
