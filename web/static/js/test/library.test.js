import { ApiError } from '../core/api.js';
import { h } from '../core/dom.js';
import { createApp } from '../frame/app.js';
import { renameField } from '../places/library/dialogs.js';
import { displayName, displayOf, displayPopover, LIBRARY } from '../places/library/display.js';
import { filterPopover } from '../places/library/filter.js';
import { createPictures, firstPicture, KEPT } from '../places/library/pictures.js';
import { compose, fold, nameWords, pills, removeTerm, scopeOf, setFilter, terms, toggleTerm, withWords, wordsOf } from '../places/library/querytext.js';
import { addedWords, colsOf, drawModelRow, drawTile, groupTitle, lineOf, rowsOf, showFor, starPressed, tagsOf, tileLayout, twinNames } from '../places/library/rows.js';
import { libraryPlace } from '../places/library/library.js';
import { allFolders, firstItems, openable, pinnedItems, treeItems } from '../places/library/sidebar.js';
import { identifying, SHOW_AFTER, workCount, workOf, workWords } from '../core/work.js';
import { route } from '../frame/routes.js';
import { closeMenu } from '../ui/menu.js';
import { fakeApi, refuse, settled } from './fakeapi.js';
import { model } from './listwindow.test.js';
import { atEnd, deepEqual, equal, test, until } from './runner.js';
import { stageOpen } from '../ui/stage.js';
import { testStage } from './stage.helpers.js';

test('the list’s query is the sidebar’s item, the filters, the base model and the order', () => {
  const roots = [{ id: 'r1', label: 'ComfyUI' }, { id: 'r2', label: 'Forge' }];
  equal(scopeOf(route('library', { item: 'all' })), '');
  equal(scopeOf(route('library', { item: 'favourites' })), 'is:favourite');
  equal(scopeOf(route('library', { item: 'kind', tab: 'lora' })), 'kind:lora');
  equal(scopeOf(route('library', { item: 'collection', id: 3 }), { collections: [{ id: 3, name: 'Night scenes' }] }), 'collection:"Night scenes"');
  equal(scopeOf(route('library', { item: 'collection', id: 9 }), { collections: [] }), '', 'a collection gone names nothing');
  equal(scopeOf(route('library', { item: 'folder', root: 'r2', path: 'loras/SDXL' }), { roots }), 'root:Forge path:loras/SDXL',
    'a folder names its library folder when there are several');
  equal(scopeOf(route('library', { item: 'folder', root: 'r1', path: 'loras' }), { roots: roots.slice(0, 1) }), 'path:loras');
  equal(scopeOf(route('library', { item: 'folder', root: 'r1', path: '' }), { roots: roots.slice(0, 1) }), 'root:ComfyUI');
  equal(compose({ scope: 'kind:lora', filters: 'unused:90d', base: 'SD 1.5', order: 'name' }), 'kind:lora unused:90d base:"SD 1.5" sort:name');
  equal(compose({ scope: '', filters: 'moon', order: 'newest' }), 'moon', 'newest first is the server’s own order');
  equal(compose({ filters: 'sort:size', order: 'name' }), 'sort:size', 'a sort typed wins over Order by');
  equal(compose({ order: 'used' }), 'sort:-lastused');
});

test('a filter is edited in place, the rest of the query as it was', () => {
  equal(setFilter('kind:lora moon unused:90d', 'unused', '30d'), 'kind:lora moon unused:30d');
  equal(setFilter('moon', 'base', 'SD 1.5'), 'base:"SD 1.5" moon');
  equal(setFilter('kind:lora unused:90d', 'unused', null), 'kind:lora');
  equal(removeTerm('kind:lora "night sky" -moon', 1), 'kind:lora -moon');
  equal(toggleTerm('moon', 'state', 'update'), 'moon state:update');
  equal(toggleTerm('moon state:update', 'state', 'update'), 'moon');
  equal(terms('collection:"portrait set" a|b').length, 2);
});

test('what is typed in Filter by name is the query’s words, never a filter or a query that can’t be read', () => {
  equal(nameWords(''), '');
  equal(nameWords('   '), '');
  equal(nameWords(' moonlit  lake '), 'moonlit lake', 'each word as typed');
  equal(nameWords('"night sky" moon'), '"night sky" moon', 'a phrase in quotes');
  equal(nameWords('"night sk'), '"night sk"', 'a quote left open is closed at the end');
  equal(nameWords('a"b c'), 'a "b c"', 'a quote inside a word starts a phrase');
  equal(nameWords('"" " "'), '', 'an empty phrase says nothing');
  equal(nameWords('-moon -"night sky"'), '-moon -"night sky"', 'a leading minus excludes, as the query has it');
  equal(nameWords('- moon'), '- moon', 'a minus on its own is a word');
  equal(nameWords('kind:lora -base:sdxl size:>4gb'), '"kind:lora" -"base:sdxl" "size:>4gb"', 'what reads as a filter is a name');
  equal(nameWords('C:\\models 12:30'), 'C:\\models 12:30', 'what doesn’t read as one stays as typed');
  for (const typed of ['kind:lora', '"open', 'a"b"c', '-kind:', 'x:"y z"']) {
    equal(terms(nameWords(typed)).every((t) => !t.key), true, `${typed}: words alone`);
    equal(nameWords(nameWords(typed)), nameWords(typed), `${typed}: read back the same`);
  }
});

test('Filter by name’s words take the place of the query’s, its filters as they were', () => {
  equal(wordsOf('kind:lora moon -"night sky" unused:90d'), 'moon -"night sky"');
  equal(wordsOf('kind:lora'), '');
  equal(withWords('kind:lora moon unused:90d', 'lake'), 'kind:lora unused:90d lake');
  equal(withWords('kind:lora moon', ''), 'kind:lora');
  equal(withWords('', 'lake'), 'lake');
});

test('the filters’ pills say each one in words', () => {
  const p = pills('kind:lora unused:90d state:update -moon added:<7d added:>1y', { kind: (k) => (k === 'lora' ? 'LoRAs' : null) });
  equal(p.map((x) => `${x.key}=${x.value}`).join(' | '), 'Kind=LoRAs | Last used=over 90 days ago | =Has an update | Not=moon | Added=in the last 7 days | Added=over a year ago');
  equal(p[3].i, 3, 'each pill knows its term, to take it out');
});

test('a pill says its value as the app labels it elsewhere, else as typed', () => {
  const bases = { sdxl: 'SDXL', sd15: 'SD 1.5' };
  const labels = {
    kind: (v) => (fold(v) === 'lora' || fold(v) === 'loras' ? 'LoRAs' : null),
    base: (v) => bases[fold(v)] ?? null,
    collection: (v) => (v.toLowerCase() === 'portrait set' ? 'Portrait set' : null),
    root: (v) => (v.toLowerCase() === 'comfyui' ? 'ComfyUI' : null),
    path: (v) => (v.toLowerCase() === 'loras/sdxl' ? 'loras/SDXL' : null),
  };
  const said = (q) => pills(q, labels).map((x) => `${x.key}=${x.value}`).join(' | ');
  equal(said('base:sdxl base:sd15|sdxl'), 'Base model=SDXL | Base model=SD 1.5 or SDXL', 'as the base models’ tabs');
  equal(said('kind:LORAS -base:sd15'), 'Kind=LoRAs | Not base model=SD 1.5');
  equal(said('collection:"portrait set" root:comfyui'), 'Collection=Portrait set | Library folder=ComfyUI', 'as they are named');
  equal(said('path:loras\\sdxl/ path:other/place'), 'Folder=loras / SDXL | Folder=other / place', 'a folder as the tree spells it, else as typed');
  equal(said('base:pony kind:unet'), 'Base model=pony | Kind=unet', 'one none of them knows, as typed');
  equal(fold('SD 1.5'), fold('sd15'));
});

test('a grouped list’s rows are its heads and its models, known before they are read', () => {
  const rows = rowsOf([{ key: 'week', count: 3, offset: 0 }, { key: '2026-11', count: 2, offset: 3 }, { key: 'earlier', count: 4, offset: 5 }], 9);
  equal(rows.count, 12);
  equal(rows.head(0).key, 'week');
  equal(rows.model(0), -1);
  equal(rows.model(1), 0);
  equal(rows.model(3), 2);
  equal(rows.head(4).key, '2026-11');
  equal(rows.model(5), 3);
  equal(rows.head(7).key, 'earlier');
  equal(rows.model(11), 8);
  equal([0, 2, 3, 5, 8].map((j) => rows.row(j)).join(), '1,3,5,8,11', 'a model’s row is past the heads above it');
  const flat = rowsOf(null, 5);
  equal(flat.count, 5);
  equal(flat.head(0), null);
  equal(flat.model(4), 4);
  equal(flat.row(4), 4);
});

test('group heads and a row’s words', () => {
  const now = new Date(2026, 11, 12, 12).getTime();
  equal(groupTitle({ key: 'week' }, 'added', { now }), 'This week');
  equal(groupTitle({ key: '2026-11' }, 'added', { now }), 'November');
  equal(groupTitle({ key: '2025-12' }, 'added', { now }), 'December 2025');
  equal(groupTitle({ key: 'earlier' }, 'added', { now }), 'Earlier');
  equal(groupTitle({ key: '' }, 'base'), 'No base model');
  equal(groupTitle({ root: 'r1', path: 'loras/SDXL' }, 'folder', { folderWords: (f) => f.path.split('/').join(' / ') }), 'loras / SDXL');
  equal(addedWords(new Date(2026, 11, 12, 1), now), 'Today');
  equal(addedWords(new Date(2026, 11, 11, 23), now), 'Yesterday');
  equal(addedWords(new Date(2026, 11, 8), now), 'Tue', 'the weekday within the week');
  equal(addedWords(new Date(2026, 10, 28), now), '28 Nov');
  equal(addedWords(new Date(2025, 9, 3), now), '3 Oct 2025');
  const m = model(1, { version: '1.2', precision: 'fp16', dim: 32, used: 3, sha256: '', folder: { root: 'r1', path: 'loras' } });
  const ctx = { folderWords: (f) => f.path };
  deepEqual(lineOf(m, ['version'], ctx), [{ id: 'version', words: 'v1.2' }]);
  deepEqual(lineOf(m, ['folder', 'version', 'precision', 'dim'], ctx), [{ id: 'version', words: 'v1.2' }, { id: 'folder', words: 'loras' }],
    'each part of the line on its own, none joined; the precision and dim aren’t in it');
  deepEqual(lineOf({ ...m, version: '' }, ['version'], ctx), [], 'a part the model hasn’t isn’t drawn');
  deepEqual(colsOf({ ...m, source: '' }, ['used', 'dim', 'source'], ctx).map((c) => [c.id, c.words]), [['dim', 'dim 32'], ['source', ''], ['used', 'used 3 times']],
    'a column is kept where the model has none, so the columns line up');
});

test('the kind, the base model and the precision are columns, and words on a tile; an update and a file missing always show', () => {
  const words = (els) => els.map((e) => e.textContent);
  const show = ['kind', 'base', 'precision'];
  const ctx = { kindLabel: (k) => (k === 'lora' ? 'LoRA' : k) };
  const cols = (m, parts = show) => colsOf(model(1, { kind: 'lora', ...m }), parts, ctx).map((c) => c.words);
  deepEqual(cols({ base: 'SDXL', precision: 'fp16' }), ['LoRA', 'SDXL', 'fp16']);
  deepEqual(cols({ base: '', precision: '' }), ['LoRA', '', ''], 'none known: the columns stay');
  deepEqual(cols({ base: 'SDXL', precision: 'fp16' }, ['base']), ['SDXL'], 'as Display options choose');
  deepEqual(colsOf(model(1, { precision: 'int8 + bf16' }), ['precision'], ctx), [{ id: 'precision', words: 'int8+', tip: 'int8 + bf16' }], 'a mixed file’s first type and a plus, the whole of it in its tooltip');
  equal(tagsOf(model(1, { status: 'update', base: 'SDXL' })).length, 1);
  deepEqual(words(tagsOf(model(1, { state: 'missing' }))), ['File missing']);
  deepEqual(words(tagsOf(model(1, { state: 'missing', offloaded: true }))), ['Offloaded'], 'offloaded, not missing: nothing to fix');
  const tile = h('div');
  drawTile(tile, model(1, { base: 'SDXL', precision: 'fp16', size: 1024 }), { show: ['base', 'precision', 'size'] });
  deepEqual([...tile.querySelectorAll('.tile-tags .tag')].map((t) => t.textContent), ['SDXL', 'fp16']);
  equal(tile.querySelector('.tile-size').textContent, '1 KB');
  equal(tile.querySelector('.tile-line').textContent.includes('·'), false, 'no dot between them');
});

test('a tile carries a row’s box and buttons, the box marked while selecting', () => {
  const tile = h('div');
  drawTile(tile, model(1, { favourite: true }), { show: [] });
  deepEqual([...tile.querySelectorAll('.tile-buttons [data-act]')].map((b) => b.dataset.act), ['starOn', 'plus', 'more'], 'the row’s three, for the list’s handler');
  equal(tile.querySelector('.tile-buttons [data-act="starOn"]').getAttribute('aria-pressed'), 'true');
  equal(tile.querySelectorAll('.tile-box .box').length, 1, 'the box is there to click, shown under the pointer');
  equal(tile.classList.contains('is-selecting'), false);
  drawTile(tile, model(1), { show: [], box: true, selected: true });
  equal(tile.className, 'tile is-selected is-selecting');
  equal(tile.querySelector('.tile-box .box').checked, true);
});

test('a star pressed pops as its tile or row is next drawn in Favourites, and only then', () => {
  const tile = h('div');
  const row = h('div');
  drawTile(tile, model(1, { favourite: true }), { show: [] });
  equal(tile.querySelector('.is-popping'), null, 'a favourite drawn stays still');
  starPressed(2);
  drawTile(tile, model(1, { favourite: true }), { show: [] });
  equal(tile.querySelector('.is-popping'), null, 'another model’s star was pressed');
  starPressed(1);
  drawTile(tile, model(1), { show: [] });
  equal(tile.querySelector('.is-popping'), null, 'not in Favourites yet');
  drawTile(tile, model(1, { favourite: true }), { show: [] });
  equal(Boolean(tile.querySelector('.tile-buttons .icon-starOn.is-popping')), true, 'in Favourites: it pops');
  drawTile(tile, model(1, { favourite: true }), { show: [], menu: true });
  equal(tile.querySelector('.is-popping'), null, 'drawn again for its menu, it stays still');
  starPressed(1);
  drawModelRow(row, model(1, { favourite: true }), { show: [], ctx: {} });
  equal(Boolean(row.querySelector('.row-buttons .icon-starOn.is-popping')), true, 'a row’s the same');
});

test('the Pictures view fills its lines with tiles of 168 at least', () => {
  const a = tileLayout(1116);
  equal(a.perLine, 6);
  equal(a.tileW, 172);
  equal(a.pictureH, 229);
  equal(tileLayout(100).perLine, 1, 'a narrow list still holds one');
  equal(tileLayout(352).perLine, 2);
});

test('Display options are the Library’s, a saved view’s its own, the defaults where none are or one is out of range', () => {
  const d = displayOf({ display: {} }, displayName(route('library', { item: 'kind', tab: 'lora' }), '#/library/kind/lora'));
  equal(JSON.stringify(d), JSON.stringify({ layout: 'list', group: 'added', order: 'newest', height: 'comfortable', show: ['version', 'kind', 'base', 'precision', 'size', 'added'], version: 2 }));
  equal(displayName(route('library', { item: 'folder', root: 'r1', path: 'loras' }), '#/library/folder/r1/loras'), LIBRARY, 'every item of the sidebar shares one set');
  equal(displayName(route('library', { item: 'view', id: 4 }), '#/library/view/4'), '/library/view/4', 'a saved view keeps its own');
  const kept = displayOf({ display: { '/library': { layout: 'pictures', group: 'colour', order: 'size', height: 'compact', show: ['used', 'hash', 'nothing'] } } }, LIBRARY);
  equal(kept.layout, 'pictures', 'All models’ set, kept before there was one, is the Library’s');
  equal(kept.group, 'added', 'a grouping the page doesn’t know is the default');
  equal(kept.order, 'size');
  equal(kept.show.join(), 'kind,precision,used', 'a part it doesn’t draw is dropped; one kept before Precision and Kind were on at first gains them');
  const ui = { display: { library: { layout: 'list', group: 'none', order: 'name', height: 'compact', show: ['version', 'size'], version: 1 }, '/library/view/4': { layout: 'pictures', order: 'oldest', show: ['size'], version: 1 } } };
  equal(displayOf(ui, '/library/view/9').group, 'none', 'a view with none of its own shows the Library’s');
  equal(displayOf(ui, '/library/view/4').layout, 'pictures', 'one with its own, its own');
  const older = displayOf({ display: { v: { layout: 'list', group: 'none', order: 'name', height: 'compact', show: ['version', 'size'] } } }, 'v');
  equal(older.show.join(), 'version,kind,precision,size', 'once, in the parts’ order');
  equal(older.group, 'none', 'the rest as kept');
  const since = displayOf({ display: { v: { layout: 'list', group: 'none', order: 'name', height: 'compact', show: ['version', 'size'], version: 1 } } }, 'v');
  equal(since.show.join(), 'version,kind,size', 'Precision turned off since stays off; Kind, on since, comes');
});

test('Display options in the Pictures view offer Order by and what a tile draws', () => {
  const chips = (el) => [...el.querySelectorAll('.display-chips button')].map((b) => b.textContent).join();
  const list = displayPopover({ layout: 'list', group: 'added', order: 'newest', height: 'comfortable', show: ['base'] }, () => {});
  equal([...list.querySelectorAll('.display-row .display-label')].map((x) => x.textContent).join(), 'Group by,Order by,Row height');
  equal(chips(list), 'Version,Kind,Base model,Precision,Size,Date added,LoRA dim,Folder,Source,Times used');
  const changes = [];
  const tiles = displayPopover({ layout: 'pictures', group: 'added', order: 'newest', height: 'comfortable', show: ['version', 'base'] }, (c) => changes.push(c));
  equal([...tiles.querySelectorAll('.display-row .display-label')].map((x) => x.textContent).join(), 'Order by');
  equal(tiles.querySelector('.display-show').textContent, 'Show on each tile');
  equal(chips(tiles), 'Base model,Precision,Size');
  tiles.querySelectorAll('.display-chips button')[2].click();
  equal(changes[0].show.join(), 'version,base,size', 'a row’s parts stay as they were');
});

test('the sidebar’s tree opens folder by folder, and its first group keeps what was added', () => {
  const tree = [{ id: 'r1', label: 'ComfyUI', count: 9, folders: [{ name: 'loras', path: 'loras', count: 5, folders: [{ name: 'SDXL', path: 'loras/SDXL', count: 3, folders: [] }] }] }];
  const toggled = [];
  let items = treeItems(tree, new Set(), { toggle: (k) => toggled.push(k) });
  equal(items.map((i) => i.label).join(), 'ComfyUI', 'folded at first');
  items[0].toggle();
  equal(toggled.join(), 'r1/');
  items = treeItems(tree, new Set(['r1/', 'r1/loras']));
  equal(items.map((i) => `${i.label}:${i.level}`).join(), 'ComfyUI:0,loras:1,SDXL:2');
  equal(Boolean(items[2].toggle), false, 'a folder with none inside has no caret');
  const tree2 = [...tree, { id: 'r2', label: 'Forge', count: 1, folders: [{ name: 'vae', path: 'vae', count: 1, folders: [] }] }, { id: 'r3', label: 'Empty', count: 0, folders: [] }];
  deepEqual(openable(tree2), ['r1/', 'r1/loras', 'r2/'], 'the folders with folders inside');
  const open = new Set(['r1/']);
  let changes = 0;
  const all = allFolders(tree2, open, () => changes++);
  equal(all.label, 'Unfold every folder');
  equal(all.icon, 'unfoldAll');
  all.run();
  deepEqual([...open].sort(), ['r1/', 'r1/loras', 'r2/']);
  equal(changes, 1);
  equal(treeItems(tree2, open).map((i) => i.label).join(), 'ComfyUI,loras,SDXL,Forge,vae,Empty', 'every folder shown');
  const fold = allFolders(tree2, open, () => changes++);
  equal(fold.label, 'Fold every folder', 'once every one is open it folds them');
  equal(fold.icon, 'foldAll');
  fold.run();
  equal(open.size, 0);
  equal(allFolders([{ id: 'r1', label: 'ComfyUI', count: 0, folders: [] }], open, () => {}), null, 'none to unfold, no button');
  const pinned = pinnedItems(['#/library/kind/lora', '#/library/view/9', '#/downloads'], () => 'x', (r) => r.item !== 'view');
  equal(pinned.length, 1, 'a view gone and another place are left out');
  equal(pinned[0].kind, 'lora');
});

test('rows’ pictures are fetched four at a time, the newest asked first, each once', async () => {
  const asked = [];
  const answers = new Map();
  let changes = 0;
  const pics = createPictures({
    fetch: (id) => new Promise((resolve, reject) => {
      asked.push(id);
      answers.set(id, { resolve, reject });
    }),
    changed: () => changes++,
    makeURL: (b) => `url:${b}`,
    dropURL: () => {},
  });
  for (const id of [1, 2, 3, 4, 5, 6]) equal(pics.url(id), null);
  equal(asked.join(), '1,2,3,4', 'four at once');
  pics.url(1);
  equal(asked.length, 4, 'one on its way isn’t asked again');
  answers.get(1).resolve('a');
  answers.get(2).reject(new Error('gone'));
  await settled();
  await settled();
  equal(pics.url(1), 'url:a');
  equal(asked.slice(4).join(), '6,5', 'the newest waiting next');
  equal(pics.url(2), null);
  equal(pics.failed(2), true, 'one that couldn’t be fetched isn’t asked for again');
  pics.retry(2);
  pics.url(2);
  equal(pics.waiting().includes(2), true, 'until its model changes');
  equal(changes >= 2, true);
});

test('a row’s picture is fetched again when its model is shown by another, and one changed on its way is dropped as it comes', async () => {
  const asked = [];
  const answers = [];
  const dropped = [];
  const pics = createPictures({
    fetch: (id) => new Promise((resolve) => {
      asked.push(id);
      answers.push(resolve);
    }),
    changed: () => {},
    makeURL: (b) => `url:${b}`,
    dropURL: (u) => dropped.push(u),
  });
  pics.url(1, '');
  answers[0]('old');
  await settled();
  equal(pics.url(1, ''), 'url:old');
  equal(pics.url(1, 'output:o1'), null, 'another lead: asked for again');
  deepEqual(dropped, ['url:old'], 'its URL freed');
  equal(pics.url(1, 'beside:.jpg'), null);
  answers[1]('stale');
  await settled();
  await settled();
  equal(asked.join(), '1,1,1', 'forgotten on its way, it is asked for once more');
  equal(pics.state(1), '', 'what came for the old one isn’t kept');
  answers[2]('new');
  await settled();
  equal(pics.url(1, 'beside:.jpg'), 'url:new');
});

test('a picture the page shows is never let go; beside those, the last fetched are kept', async () => {
  const fetched = [];
  const dropped = [];
  const page = new Set(); // the URLs the page's rows and tiles are drawn from
  const pics = createPictures({
    fetch: async (id) => (fetched.push(id), id),
    changed: () => {},
    makeURL: (b) => `url:${b}`,
    dropURL: (u) => dropped.push(u),
    shown: () => page,
  });
  // A window with more tiles in the page than are kept: each is drawn with
  // its picture once it comes.
  const tiles = Array.from({ length: KEPT + 60 }, (_, i) => i + 1);
  const draw = () => {
    for (const id of tiles) {
      const u = pics.url(id);
      if (u) page.add(u);
    }
  };
  await until(() => (draw(), tiles.every((id) => pics.state(id) === 'here')), 'every tile’s picture');
  draw();
  await settled();
  deepEqual(dropped, [], 'none the page shows is let go');
  equal(fetched.length, tiles.length, 'so each is fetched once, and it ends');
  // Scrolled away but the first ten: the next that comes frees the oldest
  // of the others past those kept.
  page.clear();
  for (const id of tiles.slice(0, 10)) page.add(pics.url(id));
  pics.url(999);
  await until(() => pics.state(999) === 'here', 'one more');
  const away = fetched.filter((id) => id > 10);
  deepEqual(dropped, away.slice(0, away.length - KEPT).map((id) => `url:${id}`), 'the first fetched of those not shown go, the last stay');
  equal(pics.state(1), 'here', 'one shown, the oldest of all, stays');
});

test('a picture made for a less dense screen is asked for again, once, as the screen gets denser, and shown until the sharper one comes', async () => {
  const asked = [];
  const answers = [];
  const dropped = [];
  let dense = 1; // the device pixel ratio: zooming in, or a move to a denser screen, raises it
  const pics = createPictures({
    fetch: (id, ratio) => new Promise((resolve) => {
      asked.push(`${id} at ${ratio}`);
      answers.push(resolve);
    }),
    changed: () => {},
    makeURL: (b) => `url:${b}`,
    dropURL: (u) => dropped.push(u),
    ratio: () => dense,
  });
  pics.url(1);
  answers[0]('soft');
  await settled();
  equal(pics.url(1), 'url:soft');
  dense = 2;
  equal(pics.url(1), 'url:soft', 'the one had is shown meanwhile');
  equal(pics.url(1), 'url:soft');
  deepEqual(asked, ['1 at 1', '1 at 2'], 'asked again once, for this screen');
  deepEqual(dropped, []);
  answers[1]('sharp');
  await settled();
  equal(pics.url(1), 'url:sharp');
  deepEqual(dropped, ['url:soft'], 'the one it takes the place of is freed');
  for (dense of [1, 1.5, 2]) equal(pics.url(1), 'url:sharp');
  equal(asked.length, 2, 'a screen less dense, or as dense again, asks for nothing');
});

// A tile's picture at its largest, and a little over, in this screen's
// pixels: what a first picture is kept to cover (pictures.js).
const SHOWN = [Math.ceil(240 * devicePixelRatio), Math.ceil(320 * devicePixelRatio)];

// painted answers a picture of w by h that doesn't pack small: every pixel
// its own.
function painted(w, h, type = 'image/png', quality = 0.9) {
  const canvas = new OffscreenCanvas(w, h);
  const to = canvas.getContext('2d');
  const data = to.createImageData(w, h);
  const pixels = new Uint32Array(data.data.buffer);
  for (let i = 0, v = 1; i < pixels.length; i++) pixels[i] = (v = (v * 1664525 + 1013904223) >>> 0) | 0xff000000;
  to.putImageData(data, 0, 0);
  return canvas.convertToBlob({ type, quality });
}

const sizeOf = async (blob) => {
  const drawn = await createImageBitmap(blob);
  const size = [drawn.width, drawn.height];
  drawn.close();
  return size;
};
const codes = (s) => [...s].map((c) => c.charCodeAt(0));
const be32 = (...ns) => ns.flatMap((n) => [n >>> 24, (n >> 16) & 255, (n >> 8) & 255, n & 255]);
const le24 = (n) => [n & 255, (n >> 8) & 255, (n >> 16) & 255];

// pngChunk answers a PNG's chunk: its data's length, its name, the data and
// the CRC of the last two.
function pngChunk(name, data) {
  const named = [...codes(name), ...data];
  let c = 0xffffffff;
  for (const x of named) {
    c ^= x;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  }
  return new Uint8Array([...be32(data.length), ...named, ...be32(~c >>> 0)]);
}

// withChunks answers png with n chunks of text after its header, before
// its picture.
async function withChunks(png, n) {
  const b = new Uint8Array(await png.arrayBuffer());
  return new Blob([b.subarray(0, 33), ...Array.from({ length: n }, () => pngChunk('tEXt', codes('k\0v'))), b.subarray(33)], { type: 'image/png' });
}

// animatedPNG answers png as an APNG of two frames, the second its first
// again: acTL and a frame's fcTL before its IDAT, then fcTL and the same
// data as fdAT.
async function animatedPNG(png, [w, h]) {
  const b = new Uint8Array(await png.arrayBuffer());
  const chunk = pngChunk;
  const frame = (n) => chunk('fcTL', [...be32(n, w, h, 0, 0), 0, 1, 0, 10, 0, 0]);
  const idat = [];
  let end = 0;
  for (let at = 33; at < b.length; at = end) {
    end = at + 12 + new DataView(b.buffer).getUint32(at);
    if (String.fromCharCode(...b.subarray(at + 4, at + 8)) === 'IDAT') idat.push(b.subarray(at, end));
  }
  const again = idat.flatMap((c) => [...c.subarray(8, -4)]);
  return new Blob([b.subarray(0, 33), chunk('acTL', be32(2, 0)), frame(0), ...idat, frame(1), chunk('fdAT', [...be32(2), ...again]), b.subarray(-12)], { type: 'image/png' });
}

// animatedWebP answers webp as one of two frames, each its picture: VP8X
// with Animation in its flags, ANIM, and the picture's chunk in two ANMF.
async function animatedWebP(webp, [w, h]) {
  const b = new Uint8Array(await webp.arrayBuffer());
  const le32 = (n) => [...le24(n), n >>> 24];
  let at = 12;
  while (String.fromCharCode(...b.subarray(at, at + 4)) !== 'VP8 ') at += 8 + new DataView(b.buffer).getUint32(at + 4, true) + (b[at + 4] & 1);
  const picture = [...b.subarray(at)];
  const frame = [...codes('ANMF'), ...le32(16 + picture.length), ...le24(0), ...le24(0), ...le24(w - 1), ...le24(h - 1), ...le24(100), 0, ...picture];
  const body = [...codes('WEBPVP8X'), ...le32(10), 2, 0, 0, 0, ...le24(w - 1), ...le24(h - 1), ...codes('ANIM'), ...le32(6), 0, 0, 0, 0, 0, 0, ...frame, ...frame];
  return new Blob([new Uint8Array([...codes('RIFF'), ...le32(body.length), ...body])], { type: 'image/webp' });
}

test('a row’s picture is kept at the size it is shown: as it came when it is that small, moves, can’t be drawn, or its copy would hold more', async () => {
  const [w, h] = SHOWN;
  const wide = [3 * w, 2 * h];
  const tall = [2 * w, 4 * h];
  const png = await painted(...wide);
  const webp = await painted(...wide, 'image/webp');
  const small = [
    { name: 'a PNG wider than a tile', blob: png, from: wide },
    { name: 'a JPEG taller than a tile', blob: await painted(...tall, 'image/jpeg'), from: tall },
    { name: 'a WebP', blob: webp, from: wide },
  ];
  for (const { name, blob, from } of small) {
    const kept = await firstPicture(fakeApi(() => blob))(1);
    const [kw, kh] = await sizeOf(kept);
    equal(kw >= w && kh >= h, true, `${name} still covers a tile’s picture: ${kw} × ${kh}`);
    equal(kw === w || kh === h, true, `${name} is no larger than that needs: ${kw} × ${kh}`);
    equal(Math.abs(kw / kh - from[0] / from[1]) < 0.01, true, `${name} keeps its shape`);
    equal(kept.size < blob.size, true, `${name} holds fewer bytes`);
  }
  deepEqual(await sizeOf(await firstPicture(fakeApi(() => withChunks(png, 60)))(1)), await sizeOf(await firstPicture(fakeApi(() => png))(1)),
    'a PNG with text before its picture is made small as one without');
  const asItCame = [
    { name: 'one a tile’s size', blob: await painted(w, h) },
    { name: 'one as wide as a tile’s picture and taller', blob: await painted(w, 3 * h) },
    { name: 'one as tall as a tile’s picture and wider', blob: await painted(3 * w, h) },
    // A little larger than a tile’s picture and packed hard: its copy, nearly as large and packed less, would hold twice the bytes.
    { name: 'one whose small copy would hold more bytes', blob: await painted(w + 10, h + 10, 'image/jpeg', 0.3), drawn: [w + 10, h + 10] },
    { name: 'a PNG that moves', blob: await animatedPNG(png, wide), drawn: wide },
    { name: 'a WebP that moves', blob: await animatedWebP(webp, wide), drawn: wide },
    { name: 'a PNG with more chunks before its picture than are read, which may move', blob: await withChunks(png, 70), drawn: wide },
    { name: 'a GIF', blob: new Blob([png], { type: 'image/gif' }) },
    { name: 'a video', blob: new Blob([png], { type: 'video/mp4' }) },
    { name: 'a PNG that ends before its first chunk', blob: new Blob(['no picture'], { type: 'image/png' }) },
    { name: 'a JPEG the browser can’t draw', blob: new Blob([new Uint8Array([0xff, 0xd8, 0xff, 0xe0]), 'no picture'], { type: 'image/jpeg' }) },
  ];
  for (const { name, blob, drawn } of asItCame) {
    if (drawn) deepEqual(await sizeOf(blob), drawn, `${name} is one the browser would draw still`);
    equal(await firstPicture(fakeApi(() => blob))(1), blob, `${name} is kept as it came`);
  }
});

test('a row’s picture is made small for the screen it is asked for: a denser one keeps more of it', async () => {
  const dense = 2 * devicePixelRatio;
  const [w, h] = [Math.ceil(240 * dense), Math.ceil(320 * dense)];
  const from = [w + 40, h + 200];
  const blob = await painted(...from);
  const [kw, kh] = await sizeOf(await firstPicture(fakeApi(() => blob))(1, dense));
  deepEqual([kw, kh], [w, Math.round((from[1] * w) / from[0])], 'it covers a tile’s picture in that screen’s pixels, and no more');
  const here = await sizeOf(await firstPicture(fakeApi(() => blob))(1));
  deepEqual(here, [SHOWN[0], Math.round((from[1] * SHOWN[0]) / from[0])], 'and in this screen’s when none is named');
  const fits = await painted(2 * SHOWN[0], 2 * SHOWN[1]);
  equal(await firstPicture(fakeApi(() => fits))(1, dense), fits, 'one that needs making small here is small enough there');
});

// banded answers a picture of w by h in three bands along its width: red,
// green, blue. bandsOf names the colour at the middle of each third.
function banded(w, h) {
  const canvas = new OffscreenCanvas(w, h);
  const to = canvas.getContext('2d');
  ['#f00', '#0f0', '#00f'].forEach((colour, i) => {
    to.fillStyle = colour;
    to.fillRect(Math.floor((i * w) / 3), 0, Math.ceil(w / 3), h);
  });
  return canvas.convertToBlob();
}

async function bandsOf(blob) {
  const drawn = await createImageBitmap(blob);
  const canvas = new OffscreenCanvas(drawn.width, 1);
  const to = canvas.getContext('2d', { willReadFrequently: true });
  to.drawImage(drawn, 0, 0);
  drawn.close();
  return [1, 3, 5].map((sixth) => {
    const [r, g, b] = to.getImageData(Math.floor((canvas.width * sixth) / 6), 0, 1, 1).data;
    return r > 200 && g < 50 && b < 50 ? 'red' : g > 200 && r < 50 && b < 50 ? 'green' : b > 200 && r < 50 && g < 50 ? 'blue' : `${r},${g},${b}`;
  });
}

test('a row’s picture too long to be made small whole is kept as it came, never cut', async () => {
  const [, h] = SHOWN;
  const longest = 16383; // the longest side a WebP holds
  // Each a little taller than a tile’s picture, so its small copy is nearly as wide as it is.
  const wide = await banded(12000, h + 10);
  const kept = await firstPicture(fakeApi(() => wide))(1);
  deepEqual(await sizeOf(kept), [Math.round((12000 * h) / (h + 10)), h], 'one whose copy is within the longest side is made small');
  deepEqual(await bandsOf(kept), ['red', 'green', 'blue'], 'and whole');
  const wider = await banded(longest + 1000, h + 10);
  equal(Math.round(((longest + 1000) * h) / (h + 10)) > longest, true, 'the next one’s copy would pass it');
  equal(await firstPicture(fakeApi(() => wider))(1), wider, 'one whose copy would pass it is kept as it came');
});

test('a row’s picture forgotten while it is made small keeps nothing: it is asked for again', async () => {
  const came = new Blob(['as it came'], { type: 'image/png' });
  const small = new Blob(['small'], { type: 'image/webp' });
  const making = []; // each picture being made small: called, it is made
  const made = [];
  const dropped = [];
  const api = fakeApi(() => came);
  const pics = createPictures({
    fetch: firstPicture(api, (b) => new Promise((resolve) => making.push(() => resolve(b === came ? small : b)))),
    changed: () => {},
    makeURL: (b) => (made.push(b), `url:${made.length}`),
    dropURL: (u) => dropped.push(u),
  });
  equal(pics.url(1, ''), null);
  await until(() => making.length === 1, 'the picture fetched and being made small');
  equal(pics.url(1, 'output:o1'), null, 'its model shown by another meanwhile');
  making[0]();
  await until(() => making.length === 2, 'asked for again');
  equal(api.calls.length, 2);
  deepEqual(made, [], 'no URL for what was made of the old one');
  equal(pics.state(1), '');
  making[1]();
  await until(() => pics.state(1) === 'here', 'the new one');
  deepEqual(made, [small], 'the URL is the small picture’s, not the file’s');
  equal(pics.url(1, 'output:o1'), 'url:1');
  deepEqual(dropped, [], 'nothing made, so nothing to free');
});

test('a rename is sent once however often Enter is pressed; a refused name says why and stays; Esc or the same name sends nothing', async () => {
  let answer = null;
  const api = fakeApi((method, path) => (path.endsWith('/rename') ? new Promise((resolve, reject) => (answer = { resolve, reject })) : null));
  const closed = [];
  const m = { id: 7, file: 'moonlit_lake.safetensors' };
  const f = renameField({ api }, m, { done: (renamed) => closed.push(renamed) });
  document.body.append(f.el);
  const key = (k) => f.input.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  try {
    f.focus();
    f.input.value = 'bad/name';
    key('Enter');
    key('Enter');
    await settled();
    equal(api.calls.length, 1, 'Enter twice sends once (#189)');
    deepEqual(api.calls[0].body, { name: 'bad/name.safetensors' }, 'the extension kept');
    answer.reject(refuse(400, 'invalid', 'A name can’t hold a slash.', 'name'));
    await settled();
    equal(f.el.querySelector('.rename-reason').hidden, false);
    equal(f.el.querySelector('.rename-reason').textContent, 'A name can’t hold a slash.');
    equal(f.input.getAttribute('aria-invalid'), 'true');
    equal(f.input.dataset.tip, undefined, 'no tooltip over the reason');
    deepEqual(closed, [], 'still open');
    f.input.value = 'moonlit_lake';
    f.input.dispatchEvent(new Event('input'));
    equal(f.el.querySelector('.rename-reason').hidden, true, 'the reason goes as the name changes');
    equal(f.input.dataset.tip, 'Renames the file on disk', 'and the tooltip comes back');
    key('Enter');
    deepEqual(closed, [false], 'the same name closes, sending nothing');
    equal(api.calls.length, 1);
  } finally {
    f.el.remove();
  }
  const g = renameField({ api }, m, { done: (renamed) => closed.push(renamed) });
  document.body.append(g.el);
  try {
    g.input.value = 'new_name';
    g.input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    deepEqual(closed, [false, false], 'Esc closes');
    equal(api.calls.length, 1, 'and sends nothing');
  } finally {
    g.el.remove();
  }
});

// libraryOver is the Library's place over a real app and a fake API, loaded.
async function libraryOver(handle) {
  const api = fakeApi((method, path, body) => {
    const own = handle(method, path, body);
    if (own !== undefined) return own;
    if (path === '/api/settings') return { revision: 1, settings: {} };
    if (path === '/api/layout') return { kinds: [] };
    if (path.startsWith('/api/models?')) return { groups: [] };
    if (path === '/api/app') return {};
    return { items: [] };
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  const told = [];
  app.setMessages({ done: (m) => told.push(m), problem: (m) => told.push(m) });
  const place = libraryPlace(app);
  await app.reload();
  await settled();
  return { app, api, place, told };
}

test('Undo of Hide this folder reads the hidden folders again and shows only that one again', async () => {
  testStage();
  let hidden = [];
  const { api, place, told } = await libraryOver((method, path, body) => {
    if (path === '/api/tree') return { items: [{ id: 'r1', label: 'Main', count: 2, folders: [{ name: 'a', path: 'a', count: 1 }, { name: 'b', path: 'b', count: 1 }] }] };
    if (path === '/api/hidden-folders' && method === 'GET') return { folders: hidden };
    if (path === '/api/hidden-folders' && method === 'PUT') return { folders: (hidden = body.folders) };
    return undefined;
  });
  const folders = () => place.sidebar(route('library', { item: 'all' })).groups.find((g) => g.id === 'library.folders').items;
  folders()[0].toggle();
  const hide = async (label) => {
    const item = folders().find((x) => x.label === label);
    const at = document.createElement('button');
    document.body.append(at);
    item.menu(at, {});
    [...document.querySelectorAll('.menu-item')].find((b) => b.textContent.includes('Hide this folder')).click();
    at.remove();
    await until(() => told.length && told.at(-1).text.startsWith(`${label} is hidden`), `${label} hidden`);
    return told.at(-1);
  };
  const a = await hide('a');
  await hide('b');
  deepEqual(hidden, [{ root: 'r1', path: 'a' }, { root: 'r1', path: 'b' }]);
  a.action.run();
  await until(() => api.calls.filter((c) => c.method === 'PUT').length === 3, 'the Undo sent');
  deepEqual(hidden, [{ root: 'r1', path: 'b' }], 'b, hidden after a, stays hidden');
});

test('a view’s count heard in views.counted isn’t undone by an older read of the views', async () => {
  let release = null;
  const view = { id: 3, name: 'LoRAs', query: 'kind:lora', count: 10 };
  const { app, place } = await libraryOver((method, path) => {
    if (path === '/api/views') return new Promise((r) => (release = () => r({ items: [view] })));
    return undefined;
  });
  const count = () => place.sidebar(route('library', { item: 'all' })).groups.find((g) => g.id === 'library.views')?.items[0].count;
  await until(() => release, 'the views read');
  app.event({ id: 5, event: 'views.counted', data: JSON.stringify({ items: [{ id: 3, query: 'kind:lora', count: 12 }] }) });
  release();
  await until(() => count() !== undefined, 'the views');
  equal(count(), '12');
});

test('a collection heard in collections.changed isn’t undone by an older read of the collections', async () => {
  let release = null;
  const { app, place } = await libraryOver((method, path) => {
    if (path === '/api/collections') return new Promise((r) => (release = () => r({ items: [] })));
    return undefined;
  });
  const names = () => place.sidebar(route('library', { item: 'all' })).groups.find((g) => g.id === 'library.collections').items.map((x) => x.label);
  await until(() => release, 'the collections read');
  app.event({ id: 5, event: 'collections.changed', data: JSON.stringify({ items: [{ id: 2, name: 'Product shots' }] }) });
  release();
  await settled();
  deepEqual(names(), ['Product shots']);
});

test('a model removed has the collections read again, so their counts show it', async () => {
  let held = 3;
  const { app, place, api } = await libraryOver((method, path) => {
    if (path === '/api/collections') return { items: [{ id: 1, name: 'Favourites', favourites: true, count: held }, { id: 2, name: 'Night scenes', count: held }] };
    return undefined;
  });
  const counts = () => {
    const groups = place.sidebar(route('library', { item: 'all' })).groups;
    return [groups[0].items.find((x) => x.label === 'Favourites')?.count, groups.find((g) => g.id === 'library.collections').items[0].count];
  };
  await until(() => counts()[1] === '3', 'the counts read');
  held = 2;
  const reads = api.calls.filter((c) => c.path === '/api/collections').length;
  app.event({ id: 7, event: 'models.removed', data: JSON.stringify({ ids: [4] }) });
  await until(() => api.calls.filter((c) => c.path === '/api/collections').length > reads, 'read again');
  await until(() => counts()[1] === '2', 'the counts follow');
  equal(counts()[0], '2');
});

// libraryShown is the Library's panel in the page, on All models, over n
// models (handle answers first); its list is 400 tall.
async function libraryShown(n = 30, handle = () => undefined) {
  testStage();
  const all = Array.from({ length: n }, (_, i) => model(i + 1));
  const lib = await libraryOver((method, path, body) => {
    const own = handle(method, path, body, all);
    if (own !== undefined) return own;
    if (path === '/api/collections') return { items: [{ id: 1, name: 'Favourites', favourites: true }] };
    if (method === 'GET' && path.startsWith('/api/models?') && path.includes('offset=')) {
      const u = new URL(path, location.href);
      const off = Number(u.searchParams.get('offset'));
      return { items: all.slice(off, off + Number(u.searchParams.get('limit'))), total: all.length, size: 0, groups: null };
    }
    if (method === 'POST') return {};
    return undefined;
  });
  const panel = h('main', { class: 'panel' });
  document.body.append(panel);
  const r = route('library', { item: 'all' });
  const view = lib.place.mount(panel, r);
  const list = () => panel.querySelector('.library-list');
  list().style.height = '400px';
  list().style.overflow = 'auto';
  atEnd(() => {
    view.unmount();
    panel.remove();
  });
  await until(() => panel.querySelector('.library-row[data-id]'), 'the rows');
  return { ...lib, all, panel, view, list, row: (id) => panel.querySelector(`.library-row[data-id="${id}"]`) };
}

// librarySheet loads the Library's own stylesheet for a test of what it
// draws (the test page loads the components' alone), and takes it away
// after.
async function librarySheet() {
  const link = h('link', { rel: 'stylesheet', href: 'css/places/library.css' });
  const loaded = new Promise((done) => link.addEventListener('load', done, { once: true }));
  document.head.append(link);
  atEnd(() => link.remove());
  await loaded;
}

test('the list’s end has room for the selection bar while it shows, kept till it is out of view', async () => {
  await librarySheet();
  const { panel, list, row, view } = await libraryShown(60);
  const room = () => list().classList.contains('has-room');
  const end = () => list().scrollHeight - list().clientHeight;
  const scrolled = (to) => new Promise((done) => {
    list().addEventListener('scroll', done, { once: true });
    list().scrollTop = to;
  });
  const plain = list().scrollHeight;
  equal(room(), false, 'nothing selected: no room');
  row(2).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  equal(room(), true, 'the bar shows: room at the list’s end');
  equal(list().scrollHeight - plain, 84, 'the bar’s 44, and 20 under and over it');
  await scrolled(end());
  const at = list().scrollTop;
  view.keys.escape();
  equal(panel.querySelector('.selection-bar').hidden, true, 'the bar goes');
  equal(room(), true, 'the room in view stays');
  equal(list().scrollTop, at, 'so no row moves');
  await scrolled(at - 200);
  equal(room(), false, 'out of view, it goes');
  equal(list().scrollTop, at - 200, 'and no row moves then either');
});

test('a row’s picture shows, and is fetched again once its model is shown by another', async () => {
  let fetched = 0;
  const { app, row, all } = await libraryShown(3, (method, path) => {
    if (path === '/api/models/1/pictures/0') return new Blob([String(++fetched)], { type: 'image/png' });
    return undefined;
  });
  all[0] = { ...all[0], preview: true, lead: '' };
  app.event({ id: 9, event: 'models.changed', data: JSON.stringify({ ids: [1] }) });
  await until(() => row(1).querySelector('.picture img'), 'its picture');
  equal(fetched, 1);
  all[0] = { ...all[0], lead: 'output:o1' };
  app.event({ id: 10, event: 'models.changed', data: JSON.stringify({ ids: [1] }) });
  await until(() => fetched === 2, 'fetched again');
});

test('a row’s star pressed keeps focus, on the star in its place, as the row is drawn again', async () => {
  const { app, row } = await libraryShown(5, (method, path, body, all) => {
    if (method !== 'POST' || !path.endsWith('/add')) return undefined;
    all[0] = { ...all[0], favourite: true };
    setTimeout(() => app.event({ id: 9, event: 'models.changed', data: JSON.stringify({ ids: [1] }) }));
    return {};
  });
  row(1).focus();
  row(1).querySelector('[data-act="star"]').focus();
  row(1).querySelector('[data-act="star"]').click();
  await until(() => row(1).querySelector('[data-act="starOn"]'), 'the star filled');
  equal(document.activeElement, row(1).querySelector('[data-act="starOn"]'), 'focus on the star in its place');
});

test('Add to collection from a row’s +, a box ticked, gives focus back to the + in its place', async () => {
  const { app, row } = await libraryShown(5, (method, path, body, all) => {
    if (method !== 'POST' || !path.endsWith('/add')) return undefined;
    all[0] = { ...all[0], favourite: true };
    setTimeout(() => app.event({ id: 9, event: 'models.changed', data: JSON.stringify({ ids: [1] }) }));
    return {};
  });
  row(1).focus();
  row(1).querySelector('[data-act="plus"]').focus();
  row(1).querySelector('[data-act="plus"]').click();
  await until(() => document.querySelector('.popover .collect-item input'), 'Add to collection');
  document.querySelector('.popover .collect-item input').focus();
  document.querySelector('.popover .collect-item input').click();
  await until(() => row(1).querySelector('[data-act="starOn"]'), 'the row drawn again');
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  equal(document.querySelector('.popover'), null, 'closed');
  equal(document.activeElement, row(1).querySelector('[data-act="plus"]'), 'focus on the + in its place');
});

test('a row’s More opens its menu under the button, and Esc gives focus back to it', async () => {
  const { row } = await libraryShown(5);
  row(3).querySelector('[data-act="more"]').click();
  await until(() => document.querySelector('.menu:popover-open'), 'the menu');
  const menu = document.querySelector('.menu:popover-open');
  const b = row(3).querySelector('[data-act="more"]').getBoundingClientRect();
  const at = menu.getBoundingClientRect();
  equal(Math.abs(at.left - b.left) < 1 && (at.top >= b.bottom || at.bottom <= b.top), true, `the menu at ${at.left},${at.top}, the button at ${b.left},${b.bottom}`);
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  equal(document.activeElement, row(3).querySelector('[data-act="more"]'), 'focus on More');
});

// picturesShown is libraryShown in the Pictures view.
async function picturesShown(n, handle) {
  const lib = await libraryShown(n, handle);
  lib.panel.querySelector('.library-layout[aria-label="Pictures"]').click();
  await until(() => lib.panel.querySelector('.tile[data-id]'), 'the tiles');
  return { ...lib, tile: (id) => lib.panel.querySelector(`.tile[data-id="${id}"]`) };
}

test('a tile’s More pressed again, its menu open, opens it under the button, not in the window’s corner', async () => {
  const { tile } = await picturesShown(5);
  tile(1).querySelector('[data-act="more"]').click();
  await until(() => document.querySelector('.menu:popover-open'), 'the menu');
  tile(1).querySelector('[data-act="more"]').click();
  const menus = document.querySelectorAll('.menu:popover-open');
  equal(menus.length, 1, 'one menu');
  const b = tile(1).querySelector('[data-act="more"]').getBoundingClientRect();
  const at = menus[0].getBoundingClientRect();
  equal(Math.abs(at.left - b.left) < 1 && (at.top >= b.bottom || at.bottom <= b.top), true, `the menu at ${at.left},${at.top}, the button at ${b.left},${b.bottom}`);
  equal(tile(1).classList.contains('is-menu'), true, 'the tile shows its menu open');
  closeMenu();
});

test('a click on a selected tile’s box or buttons is theirs, not the picture’s under its wash', async () => {
  await librarySheet();
  const { app, tile } = await picturesShown(5);
  const went = [];
  app.go = (r) => went.push(r);
  // What a click at the middle of the tile's own control lands on.
  const hit = (sel) => {
    const r = tile(1).querySelector(sel).getBoundingClientRect();
    return document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
  };
  tile(1).querySelector('.tile-box input').click();
  equal(tile(1).classList.contains('is-selected'), true, 'ticked');
  tile(1).focus(); // its buttons show with focus in it
  equal(tile(1).querySelector('[data-act="more"]').contains(hit('[data-act="more"]')), true, 'More is over the wash');
  hit('.tile-box input').click();
  equal(tile(1).classList.contains('is-selected'), false, 'the box clicked again unticks it');
  deepEqual(went, [], 'and opens no model');
});

test('a key pressed on a tile’s own button or box is theirs, not the tile’s', async () => {
  const { panel, tile } = await picturesShown(5);
  tile(1).focus();
  for (const sel of ['[data-act="star"]', '[data-act="more"]', '.tile-box input']) {
    const own = tile(1).querySelector(sel);
    own.focus();
    for (const key of ['ArrowRight', 'ArrowDown', 'End', 'Enter', ' ', 'Delete', 'F2']) {
      const ev = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
      own.dispatchEvent(ev);
      equal(ev.defaultPrevented, false, `${key} on ${sel} left to it`);
      equal(document.activeElement, own, `${key} on ${sel}: focus stays on it`);
    }
  }
  equal(tile(1).classList.contains('is-selected'), false, 'no tile ticked');
  equal(panel.querySelector('.selection-bar').hidden, true);
  const ev = new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true });
  tile(1).focus();
  tile(1).dispatchEvent(ev);
  equal(document.activeElement, tile(2), 'on the tile itself, the arrows still move');
});

test('a letter typed on a row or a tile goes to the next model whose name starts with it; Select all from the keys takes every model', async () => {
  const typed = (key) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
  const rows = await libraryShown(5);
  rows.row(1).focus();
  typed('m');
  equal(document.activeElement, rows.row(2), 'the next row: every name starts with M');
  equal(rows.view.keys.selectAll(), true);
  equal(rows.panel.querySelector('.selection-count').textContent, '5 selected');
  const { panel, view, tile } = await picturesShown(5);
  tile(1).focus();
  typed('m');
  equal(document.activeElement, tile(2), 'the next tile');
  typed('M');
  equal(document.activeElement, tile(3), 'the same letter again goes on');
  typed('x');
  equal(document.activeElement, tile(3), 'none starts with “mmx”: focus stays');
  equal(view.keys.selectAll(), true);
  equal(panel.querySelector('.selection-count').textContent, '5 selected', 'in the Pictures view too');
});

test('Space or Enter held down on a tile acts once: its repeats tick and open nothing', async () => {
  const { app, tile } = await picturesShown(5);
  const went = [];
  app.go = (r) => went.push(r);
  const key = (k, opts = {}) => tile(2).dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...opts }));
  tile(2).focus();
  key(' ');
  key(' ', { repeat: true });
  equal(tile(2).classList.contains('is-selected'), true, 'ticked once, and not unticked');
  key('Enter', { repeat: true });
  equal(went.length, 0, 'a repeat of Enter opens nothing');
  key('Enter');
  equal(went.length, 1, 'a fresh Enter opens the model');
});

test('a tile’s star or box pressed keeps focus in the tile as it is drawn again', async () => {
  const { app, tile } = await picturesShown(5, (method, path, body, all) => {
    if (method !== 'POST' || !path.endsWith('/add')) return undefined;
    all[0] = { ...all[0], favourite: true };
    setTimeout(() => app.event({ id: 9, event: 'models.changed', data: JSON.stringify({ ids: [1] }) }));
    return {};
  });
  tile(1).focus();
  tile(1).querySelector('[data-act="star"]').focus();
  tile(1).querySelector('[data-act="star"]').click();
  await until(() => tile(1).querySelector('[data-act="starOn"]'), 'the star filled');
  equal(document.activeElement, tile(1).querySelector('[data-act="starOn"]'), 'focus on the star in its place');
  tile(1).querySelector('.tile-box input').focus();
  tile(1).querySelector('.tile-box input').click();
  equal(tile(1).classList.contains('is-selected'), true, 'ticked');
  equal(document.activeElement, tile(1), 'from the box, focus on its tile, as a row’s');
});

test('Shift takes the models from the one ticked, wherever a model that came above has put it, and from the one that had focus once that one has left, in the list and in the Pictures view', async () => {
  // A press as the mouse makes it: the row or tile takes focus, then the
  // click comes.
  const press = (el, opts) => {
    el.closest('.library-row, .tile').focus();
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, ...opts }));
  };
  const arrive = (lib) => {
    lib.all.unshift(model(100));
    lib.app.event({ id: 9, event: 'models.changed', data: JSON.stringify({ ids: [1] }) });
  };
  const leave = (lib, id) => {
    lib.all.splice(lib.all.findIndex((m) => m.id === id), 1);
    lib.app.event({ id: 10, event: 'models.removed', data: JSON.stringify({ ids: [id] }) });
  };
  const rows = await libraryShown(9);
  const name = (id) => rows.row(id).querySelector('.row-name');
  const selectedRows = () => [...rows.panel.querySelectorAll('.library-row[aria-selected="true"]')].map((el) => el.dataset.id).join();
  press(name(4), { ctrlKey: true });
  arrive(rows);
  await until(() => rows.row(100), 'the model that came');
  press(name(7), { shiftKey: true });
  equal(selectedRows(), '4,5,6,7', 'the rows');
  rows.view.keys.escape();
  press(name(5), { ctrlKey: true });
  leave(rows, 5);
  await until(() => !rows.row(5), 'the model ticked gone');
  press(name(8), { shiftKey: true });
  equal(selectedRows(), '6,7,8', 'from the row in its place, which had focus');

  const tiles = await picturesShown(9);
  const selectedTiles = () => [...tiles.panel.querySelectorAll('.tile.is-selected')].map((el) => el.dataset.id).join();
  press(tiles.tile(4), { ctrlKey: true });
  arrive(tiles);
  await until(() => tiles.tile(100), 'the model that came');
  press(tiles.tile(7), { shiftKey: true });
  equal(selectedTiles(), '4,5,6,7', 'the tiles');
  tiles.view.keys.escape();
  press(tiles.tile(5), { ctrlKey: true });
  leave(tiles, 5);
  await until(() => !tiles.tile(5), 'the model ticked gone');
  press(tiles.tile(8), { shiftKey: true });
  equal(selectedTiles(), '6,7,8', 'from the tile in its place, which had focus');
});

test('models that leave the library leave the selection: its bar goes with the last of them', async () => {
  const { app, all, panel, row } = await libraryShown(5);
  const ctrl = (id) => row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  ctrl(2);
  ctrl(3);
  ctrl(4);
  const bar = panel.querySelector('.selection-bar');
  equal(bar.querySelector('.selection-count').textContent, '3 selected');
  all.splice(1, 2);
  app.event({ id: 9, event: 'models.removed', data: JSON.stringify({ ids: [2, 3] }) });
  equal(bar.querySelector('.selection-count').textContent, '1 selected', 'the one left');
  all.splice(1, 1);
  app.event({ id: 10, event: 'models.removed', data: JSON.stringify({ ids: [4] }) });
  equal(bar.hidden, true, 'nothing selected: the bar goes');
  await until(() => !row(4), 'the rows read again');
  equal(panel.querySelector('.library-row[aria-selected]'), null, 'and the rows’ boxes');
});

// A list of 450 models with Move's folders and its preview answered. Shift
// from the second row to the last selects rows not read: a range, which the
// server works out when an action is sent.
async function rangeShown() {
  const dest = { root: 'r1', path: 'loras/SDXL' };
  const lib = await libraryShown(450, (method, path) => {
    if (path === '/api/models/places') return { folders: [{ folder: dest, reasons: ['Holds 12 SDXL LoRAs already'] }] };
    if (path === '/api/models/move/preview') return { dest, moves: 2, stays: 0, drives: 'one', models: [], more: 0 };
    return undefined;
  });
  const bar = lib.panel.querySelector('.selection-bar');
  return {
    ...lib,
    bar,
    ctrl: (id) => lib.row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true })),
    toEnd: () => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', shiftKey: true, bubbles: true, cancelable: true })),
    press(words) {
      const b = [...bar.querySelectorAll('button')].find((x) => x.textContent === words);
      b.focus();
      b.click();
    },
    sent: (path) => lib.api.calls.filter((c) => c.method === 'POST' && c.path === path),
    // read counts the reads of the rows.
    read: () => lib.api.calls.filter((c) => c.method === 'GET' && c.path.startsWith('/api/models?')).length,
    // A model comes to the list's top: every row is one further down. The
    // event names a row shown, at the top or the end, so the rows are read
    // again at once.
    arrive(id) {
      const shown = [lib.all[0].id, lib.all.at(-1).id];
      lib.all.unshift(model(id));
      lib.app.event({ id, event: 'models.changed', data: JSON.stringify({ ids: shown }) });
    },
  };
}

test('Move over a range of rows closes when the rows change, and sends nothing; over picked models it stays', async () => {
  const { panel, bar, ctrl, toEnd, press, sent, read, arrive, told } = await rangeShown();
  const moveReady = () => document.querySelector('.stage .dialog-action:not([aria-disabled])');
  ctrl(2);
  toEnd();
  equal(bar.querySelector('.selection-count').textContent, '449 selected');
  press('Move');
  await until(moveReady, 'Move, its preview read');
  deepEqual(sent('/api/models/move/preview')[0].body.range, [1, 449], 'asked of the rows, not of models');
  arrive(900);
  await until(() => bar.hidden, 'the selection cleared');
  equal(document.querySelector('.stage .dialog'), null, 'Move closes with it');
  equal(stageOpen(), false);
  deepEqual(told.map((m) => m.text), ['The list changed, so the selection was cleared.']);
  equal(document.activeElement.classList.contains('library-row'), true, 'focus on the list’s row, not on the page');
  equal(sent('/api/models/move').length, 0, 'nothing is sent');

  // Models picked one by one are sent by their ids: the same models
  // wherever their rows go.
  await until(() => panel.querySelector('.library-row[data-id="450"]'), 'the rows read again');
  ctrl(450);
  ctrl(449);
  press('Move');
  await until(moveReady, 'Move again');
  const reads = read();
  arrive(901);
  await until(() => read() > reads, 'the rows asked for again');
  await settled();
  equal(bar.querySelector('.selection-count').textContent, '2 selected', 'the selection as it was');
  moveReady().click();
  await until(() => sent('/api/models/move').length === 1, 'the move sent');
  deepEqual(sent('/api/models/move')[0].body, { ids: [450, 449], dest: { root: 'r1', path: 'loras/SDXL' } });
});

test('Add to collection over every model of the list closes when the rows change', async () => {
  const { view, bar, press, sent, arrive, told } = await rangeShown();
  view.keys.selectAll();
  equal(bar.querySelector('.selection-count').textContent, '450 selected');
  press('Add to collection');
  await until(() => document.querySelector('.popover .collect-item input'), 'Add to collection');
  arrive(900);
  await until(() => bar.querySelector('.selection-count').textContent === '451 selected', 'the rows read again');
  equal(document.querySelector('.popover'), null, 'closed');
  deepEqual(told.map((m) => m.text), ['The list changed, so Add to collection was closed.']);
  equal(document.activeElement, [...bar.querySelectorAll('button')].find((x) => x.textContent === 'Add to collection'), 'focus back on its button');
  equal(sent('/api/collections/1/add').length, 0);
});

test('focus in the selection bar goes to the list when a change to the rows clears the range', async () => {
  const { panel, bar, ctrl, toEnd, arrive } = await rangeShown();
  ctrl(2);
  toEnd();
  [...bar.querySelectorAll('button')].find((b) => b.textContent === 'Move').focus();
  equal(bar.contains(document.activeElement), true, 'focus in the bar');
  arrive(900);
  await until(() => bar.hidden, 'the range cleared, and the bar gone with it');
  equal(Boolean(document.activeElement?.closest('.library-list [role="row"]')), true, 'focus on a row of the list, not lost to the page');
});

test('Move still being read for when the Library is left doesn’t open over the place gone to', async () => {
  const held = [];
  const dest = { root: 'r1', path: 'loras/SDXL' };
  const { view, panel, row } = await libraryShown(450, (method, path) => {
    if (path === '/api/models/places') return new Promise((r) => held.push(() => r({ folders: [{ folder: dest, reasons: ['Holds 12 SDXL LoRAs already'] }] })));
    return undefined;
  });
  const bar = panel.querySelector('.selection-bar');
  row(2).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', shiftKey: true, bubbles: true, cancelable: true }));
  equal(bar.querySelector('.selection-count').textContent, '449 selected');
  [...bar.querySelectorAll('button')].find((b) => b.textContent === 'Move').click();
  await until(() => held.length === 1, 'Move’s folders asked for');
  view.unmount(); // the person goes to another place
  held.splice(0).forEach((r) => r());
  await settled();
  await settled();
  equal(document.querySelector('.stage .dialog'), null, 'no Move over the place gone to');
  equal(stageOpen(), false);
});

test('Delete or Move asked for again before its dialog opens is asked once, and opens one dialog', async () => {
  const held = [];
  const answer = () => held.splice(0).forEach((r) => r());
  const pv = { models: [{ id: 2, name: 'Model 2', folder: { root: 'r1', path: 'loras' }, files: [{ name: 'model_2.safetensors', role: 'model', size: 10 }] }], files: 1, size: 10, forGood: 0, confirm: 'c1' };
  const { view, panel, row, api } = await libraryShown(5, (method, path) => {
    if (path === '/api/models/delete/preview') return new Promise((r) => held.push(() => r(pv)));
    if (path === '/api/models/places') return new Promise((r) => held.push(() => r({ folders: [] })));
    return undefined;
  });
  const asked = (path) => api.calls.filter((c) => c.path === path).length;
  const dialogs = () => document.querySelectorAll('.stage .dialog').length;
  const move = () => [...panel.querySelectorAll('.selection-bar button')].find((b) => b.textContent === 'Move').click();
  row(2).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  view.keys.delete();
  view.keys.delete();
  move();
  await settled();
  equal(asked('/api/models/delete/preview'), 1, 'one preview asked for');
  equal(asked('/api/models/places'), 0, 'and no Move while Delete is on its way');
  answer();
  await until(dialogs, 'Delete');
  await settled();
  equal(dialogs(), 1, 'one dialog');
  document.querySelector('.stage .dialog-cancel').click();

  move();
  move();
  view.keys.delete();
  await settled();
  equal(asked('/api/models/places'), 1, 'Move’s folders asked for once');
  equal(asked('/api/models/delete/preview'), 1);
  answer();
  await until(dialogs, 'Move');
  await settled();
  equal(dialogs(), 1, 'one dialog');
  document.querySelector('.stage .dialog-cancel').click();

  // One that has opened and closed is asked for again.
  view.keys.delete();
  await settled();
  equal(asked('/api/models/delete/preview'), 2);
  answer();
  await until(dialogs, 'Delete again');
});

test('back to the list left, it is where it was: its scroll, its selection and the row opened with focus', async () => {
  const { place, panel, view, list, row } = await libraryShown(60);
  const ctrl = (id) => row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  ctrl(3);
  ctrl(4);
  list().scrollTop = 900;
  await until(() => row(30), 'the rows scrolled to');
  row(30).querySelector('.row-name').click(); // opens the model
  const top = list().scrollTop;
  view.unmount();
  panel.replaceChildren();
  const again = place.mount(panel, route('library', { item: 'all' }));
  atEnd(() => again.unmount());
  list().style.height = '400px';
  list().style.overflow = 'auto';
  again.home()?.focus();
  await until(() => document.activeElement === row(30), 'focus on the row opened');
  equal(list().scrollTop, top, 'the scroll kept');
  equal(panel.querySelector('.selection-count').textContent, '2 selected', 'the selection kept');
});

// A view saved as Kinds › LoRAs' own query: going from one to the other
// asks the list for the query it has.
const loraView = (method, path) => (path === '/api/views' ? { items: [{ id: 4, name: 'LoRAs to try', query: 'kind:lora', count: 60 }] } : undefined);

test('the item shown, chosen again, keeps its rows, scroll and selection; another of the same query draws the rows it has', async () => {
  const { panel, view, list, row } = await libraryShown(60, loraView);
  // Drawn: rows of models, none being read, and the view no longer waiting.
  const drawn = async (what) => {
    await until(() => panel.querySelector('.library-row[data-id]') && !panel.querySelector('.library-row.is-reading'), `${what}: the rows`, 1000);
    equal(view.home()?.matches('.library-row[data-id]'), true, `${what}: focus goes to a row, not to the list waiting`);
  };
  const ctrl = (id) => row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  ctrl(3);
  list().scrollTop = 600;
  await until(() => row(20), 'the rows scrolled to');
  const top = list().scrollTop;
  view.update(route('library', { item: 'all' }));
  await drawn('All models again');
  equal(list().scrollTop, top, 'the scroll kept');
  equal(panel.querySelector('.selection-count').textContent, '1 selected', 'the selection kept');

  view.update(route('library', { item: 'kind', tab: 'lora' }));
  await drawn('LoRAs');
  list().scrollTop = 600;
  await until(() => row(20), 'the rows scrolled to');
  ctrl(20);
  view.update(route('library', { item: 'view', id: 4 }));
  await drawn('a view of the same query');
  equal(list().scrollTop, 0, 'another item starts at the top');
  equal(panel.querySelector('.selection-bar').hidden, true, 'with nothing selected');

  view.update(route('library', { item: 'all' }));
  await drawn('All models');
  panel.querySelector('.library-filter').click();
  await until(() => document.querySelector('.popover .filter-clear'), 'Filter');
  document.querySelector('.popover .filter-clear').click();
  await drawn('Clear with no filter');
});

test('back through several lists, each is where it was left: its scroll and the row with focus', async () => {
  const { panel, view, list, row } = await libraryShown(60, loraView);
  const drawn = async (what) => {
    await until(() => panel.querySelector('.library-row[data-id]') && !panel.querySelector('.library-row.is-reading'), `${what}: the rows`, 1000);
  };
  list().scrollTop = 900;
  await until(() => row(30), 'All models scrolled');
  row(30).querySelector('.row-name').click();
  const allTop = list().scrollTop;
  view.update(route('library', { item: 'kind', tab: 'lora' }));
  await drawn('LoRAs');
  equal(list().scrollTop, 0, 'a list not shown before starts at the top');
  list().scrollTop = 600;
  await until(() => row(20), 'LoRAs scrolled');
  const loraTop = list().scrollTop;
  view.update(route('library', { item: 'view', id: 4 }));
  await drawn('a view');
  view.update(route('library', { item: 'kind', tab: 'lora' }));
  await drawn('LoRAs again');
  equal(list().scrollTop, loraTop, 'LoRAs where it was left');
  view.update(route('library', { item: 'all' }));
  await drawn('All models again');
  equal(list().scrollTop, allTop, 'All models where it was left, two lists back');
  view.home()?.focus();
  equal(document.activeElement, row(30), 'focus on the row it had');
});

test('the Pictures view, its item chosen again or another of the same query, draws its tiles', async () => {
  const { panel, view } = await libraryShown(60, loraView);
  const drawn = async (what) => {
    await until(() => panel.querySelector('.tile[data-id]') && !panel.querySelector('.tile.is-reading'), `${what}: the tiles`, 1000);
    equal(view.home()?.matches('.tile'), true, `${what}: focus goes to a tile, not to the list waiting`);
  };
  panel.querySelector('.library-layout[aria-label="Pictures"]').click();
  await drawn('Pictures');
  view.update(route('library', { item: 'all' }));
  await drawn('All models again');
  view.update(route('library', { item: 'kind', tab: 'lora' }));
  await drawn('LoRAs');
  view.update(route('library', { item: 'view', id: 4 }));
  await drawn('a view of the same query');
});

test('a filter chosen in Filter keeps focus on its item as the items are drawn again', async () => {
  const set = [];
  const fp = filterPopover('', { choices: { kinds: [{ key: 'lora', label: 'LoRAs' }], bases: ['SDXL'], folders: [], collections: [] }, set: (t) => set.push(t), save: () => {}, clear: () => {} });
  document.body.append(fp.el);
  atEnd(() => fp.el.remove());
  equal(fp.el.querySelector('.filter-query-label').control, fp.el.querySelector('.filter-query input'), 'the query’s field is the one its label names');
  const item = (label) => [...fp.el.querySelectorAll('.filter-item')].find((b) => b.textContent.includes(label));
  item('Not identified').focus();
  item('Not identified').click();
  equal(set.at(-1), 'state:unidentified');
  equal(document.activeElement, item('Not identified'), 'a filter on or off: focus on it');
  item('Base model').focus();
  item('Base model').dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }));
  await until(() => document.querySelector('.menu:popover-open'), 'its values beside it');
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  equal(set.at(-1), 'base:SDXL state:unidentified');
  equal(document.activeElement, item('Base model'), 'a value chosen: focus back on its item');
});

test('Save as a view, closed or saved, gives focus back to Filter', async () => {
  const { panel } = await libraryShown(5, (method, path) => (method === 'POST' && path === '/api/views' ? { id: 4, name: 'Mine', query: '' } : undefined));
  const filter = panel.querySelector('.library-filter');
  for (const how of ['cancel', 'save']) {
    filter.focus();
    filter.click();
    await until(() => document.querySelector('.popover'), 'Filter');
    [...document.querySelectorAll('.popover button')].find((b) => b.textContent === 'Save as a view').click();
    await until(() => document.querySelector('dialog.stage[open] input'), 'the dialog');
    if (how === 'cancel') document.querySelector('dialog.stage .dialog-cancel').click();
    else {
      document.querySelector('dialog.stage input').value = 'Mine';
      [...document.querySelectorAll('dialog.stage button')].find((b) => b.textContent === 'Save the view').click();
    }
    await until(() => !document.querySelector('dialog.stage[open]'), 'the dialog closed');
    await until(() => document.activeElement === filter, `${how}: focus on Filter`);
  }
});

test('a query that can’t be read changes no pill, and Filter opened again says why', async () => {
  const { panel } = await libraryShown(5, (method, path) => {
    if (method === 'GET' && path.includes('size%3A%3E%3E3')) throw new ApiError(400, 'invalid', 'size: takes a size.', 'query', '', { start: 0, length: 8 });
    return undefined;
  });
  const pills = () => [...panel.querySelectorAll('.filter-pill')].map((p) => p.textContent).join('|');
  const filter = panel.querySelector('.library-filter');
  filter.click();
  const typed = () => document.querySelector('.popover .filter-query input');
  const type = (text) => {
    typed().value = text;
    typed().dispatchEvent(new Event('input', { bubbles: true }));
  };
  type('kind:lora');
  await until(() => pills().startsWith('Kind'), 'the filter applied');
  const applied = pills();
  type('size:>>3');
  await until(() => typed().getAttribute('aria-invalid') === 'true', 'the query refused');
  equal(pills(), applied, 'the pills are the filters applied');
  filter.click(); // closes
  equal(document.querySelector('.popover'), null);
  equal(pills(), applied);
  filter.click();
  await until(() => document.querySelector('.popover'), 'Filter again');
  equal(typed().value, 'size:>>3');
  equal(typed().getAttribute('aria-invalid'), 'true', 'its Invalid edge again');
});

test('the pills say a kind, a base model, a collection and a folder as the sidebar and the tabs do', async () => {
  const { panel } = await libraryShown(3, (method, path) => {
    if (path === '/api/layout') return { kinds: [{ kind: 'lora', label: 'LoRA', folder: 'loras' }] };
    if (path === '/api/collections') return { items: [{ id: 1, name: 'Favourites', favourites: true }, { id: 2, name: 'Portrait set' }] };
    if (path === '/api/tree') return { items: [{ id: 'r1', label: 'ComfyUI', folders: [{ path: 'loras', folders: [{ path: 'loras/SDXL' }] }] }] };
    if (method === 'GET' && path.includes('group=base')) return { groups: [{ key: 'SDXL', count: 3 }, { key: 'SD 1.5', count: 1 }] };
    return undefined;
  });
  const pills = () => [...panel.querySelectorAll('.filter-pill')].map((p) => `${p.querySelector('.filter-pill-key').textContent}=${p.querySelector('.filter-pill-value').textContent}`);
  panel.querySelector('.library-filter').click();
  const typed = document.querySelector('.popover .filter-query input');
  typed.value = 'kind:loras base:sd15 collection:"portrait set" path:loras/sdxl base:pony';
  typed.dispatchEvent(new Event('input', { bubbles: true }));
  await until(() => pills().length === 5 && pills()[1] === 'Base model=SD 1.5', 'the pills, the base models read');
  deepEqual(pills(), ['Kind=LoRAs', 'Base model=SD 1.5', 'Collection=Portrait set', 'Folder=loras / SDXL', 'Base model=pony']);
});

test('Filter by name narrows the list as typed, keeps per view, and Esc clears it', async () => {
  const { api, panel, view } = await libraryShown(5);
  const field = panel.querySelector('.library-name-input');
  const asked = () => api.calls.filter((c) => c.path.startsWith('/api/models?') && c.path.includes('offset=')).map((c) => new URL(c.path, location.href).searchParams.get('q'));
  panel.querySelector('.library-filter').click();
  const typed = document.querySelector('.popover .filter-query input');
  typed.value = 'kind:lora';
  typed.dispatchEvent(new Event('input', { bubbles: true }));
  await until(() => asked().at(-1) === 'kind:lora', 'the filter asked');
  document.querySelector('.popover .filter-query input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  field.focus();
  field.value = 'moon kind:x';
  field.dispatchEvent(new Event('input', { bubbles: true }));
  const n = asked().length;
  await until(() => asked().length > n, 'the words asked a moment after typing stops');
  equal(asked().at(-1), 'kind:lora moon "kind:x"', 'its words, after the filters');
  equal(field.value, 'moon kind:x', 'what was typed stays as typed');
  deepEqual([...panel.querySelectorAll('.filter-pill')].map((p) => p.textContent), ['Kindlora'], 'the words aren’t pills too');
  view.update(route('library', { item: 'favourites' }));
  await settled();
  equal(field.value, '', 'another view, its own words');
  view.update(route('library', { item: 'all' }));
  await settled();
  equal(field.value, 'moon "kind:x"', 'back again, the words it had');
  const esc = () => {
    const ev = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    field.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  equal(esc(), true, 'Esc with words clears them');
  equal(field.value, '');
  await until(() => asked().at(-1) === 'kind:lora', 'asked again without them, at once');
  equal(esc(), false, 'Esc with none is the frame’s, which leaves the field');
});

test('a model’s menu: each action once with its own icon, Identify flat, Mark as adult on its own, the marks in one list, the keys that work on it', async () => {
  const { row } = await libraryShown(3, (method, path, body, all) => {
    all[0].source = '';
    return undefined;
  });
  const groups = () => [...document.querySelector('.menu:popover-open').children].reduce((gs, el) => {
    if (el.classList.contains('menu-sep')) gs.push([]);
    else gs.at(-1).push([el.querySelector('.icon')?.getAttribute('class').match(/icon-(\w+)/)?.[1] ?? '-', el.querySelector('.menu-label').textContent,
      el.querySelector('.menu-key')?.textContent].filter(Boolean).join(' '));
    return gs;
  }, [[]]).map((g) => g.join(', '));
  row(1).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, clientX: 100, clientY: 100 }));
  await until(() => document.querySelector('.menu:popover-open'), 'the menu');
  deepEqual(groups(), ['file Open Enter', 'star Add to Favourites, plus Add to collection, folder Move…, pencil Rename the file F2',
    'arrowDown Check for updates, search Identify, link Identify from a link…, folder Show in folder',
    'eyeOff Mark as adult, flag Mark', 'trash Delete… Delete']);
  closeMenu();
  row(2).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, clientX: 100, clientY: 100 }));
  await until(() => document.querySelector('.menu:popover-open'), 'the menu');
  equal(groups()[0], 'file Open Enter, external Open its page on Civitai', 'one a service knows opens its page there');
  equal(groups()[2], 'arrowDown Check for updates, folder Show in folder', 'one a service knows isn’t identified again');
  closeMenu();
});

test('a row’s Open its page reads the model’s page: its service’s own opens at once, another address after the ask', async () => {
  const opened = [];
  const pages = { 1: 'https://civitai.com/models/1', 2: 'https://evil.example/civitai.com' };
  const { row } = await libraryShown(3, (method, path, body, all) => {
    all[0].source = 'civitai';
    all[1].source = 'civitai';
    const id = /^\/api\/models\/(\d+)$/.exec(path)?.[1];
    if (method === 'GET' && id) return { ...all[id - 1], service: { page: pages[id] } };
    if (path === '/api/app/open-external') return (opened.push(body.url), {});
    return undefined;
  });
  const open = async (id) => {
    row(id).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, clientX: 100, clientY: 100 }));
    await until(() => document.querySelector('.menu:popover-open'), 'the menu');
    [...document.querySelectorAll('.menu:popover-open .menu-item')].find((b) => b.textContent === 'Open its page on Civitai').click();
  };
  await open(1);
  await until(() => opened.length === 1, 'opened');
  deepEqual(opened, ['https://civitai.com/models/1'], 'on Civitai’s own site: no ask');
  await open(2);
  await until(() => stageOpen(), 'the ask');
  equal(document.querySelector('.stage .open-page-url').textContent, 'https://evil.example/civitai.com');
  document.querySelector('.stage .dialog-cancel').click();
  await settled();
  deepEqual(opened, ['https://civitai.com/models/1'], 'another site: nothing opened on Cancel');
});

test('a selection all adult is marked not adult; one with any not adult, adult', async () => {
  const { api, panel, row } = await libraryShown(5, (method, path, body, all) => {
    if (method === 'GET' && path.includes('offset=')) for (const i of [1, 2]) all[i].adult = true;
    return undefined;
  });
  const ctrl = (id) => row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  const item = (words) => [...document.querySelectorAll('.menu:popover-open .menu-item')].find((b) => b.textContent === words);
  const mark = async () => {
    panel.querySelector('.selection-more').click();
    await until(() => item('Mark as adult') || item('Unmark as adult'), 'More');
    const ticked = Boolean(item('Unmark as adult'));
    (item('Mark as adult') ?? item('Unmark as adult')).click();
    await until(() => api.calls.at(-1).path === '/api/models/adult', 'the mark sent');
    return [ticked, api.calls.at(-1).body.adult];
  };
  ctrl(2);
  ctrl(3);
  deepEqual(await mark(), [true, false], 'every one adult: Unmark as adult makes them not adult');
  ctrl(4);
  deepEqual(await mark(), [false, true], 'one not adult among them');
});

test('Search offers a model’s actions only for the selection, and names it, never the row with focus', async () => {
  const { app, view, panel, row } = await libraryShown(5);
  const ctx = () => ({ ...view.context(), search: true });
  const offered = () => app.actions.offered('search', ctx()).filter((a) => a.id.startsWith('model.')).map((a) => app.actions.words(a, ctx()));
  panel.querySelector('.library-list').focus();
  deepEqual(offered(), [], 'no selection: none, though a row has focus');
  const ctrl = (id) => row(id).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  ctrl(2);
  deepEqual(offered(), ['Move the selected model…', 'Check the selected model for updates', 'Offload the selected model…', 'Delete the selected model…']);
  ctrl(3);
  deepEqual(offered(), ['Move the 2 selected models…', 'Check the 2 selected models for updates', 'Offload the 2 selected models…', 'Bring back the 2 selected models', 'Delete the 2 selected models…']);
  equal(app.actions.words(app.actions.get('model.delete'), view.context()), 'Delete 2…', 'a menu words it as before');
});

test('a name cut short has its whole in a tooltip, by the pointer or focus; one that fits has none', async () => {
  const long = 'a_very_long_checkpoint_file_name_'.repeat(12);
  const { row } = await libraryShown(3, (method, path, body, all) => {
    all[0].name = long;
    return undefined;
  });
  const name = (id) => row(id).querySelector('.row-name');
  for (const id of [1, 2]) name(id).dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  equal(name(1).dataset.tip, long, 'cut: its whole name');
  equal(name(2).dataset.tip, undefined, 'whole already: none');
  row(1).focus();
  equal(row(1).dataset.tip, long, 'focus on its row');
  row(1).blur();
  equal(row(1).dataset.tip, undefined, 'gone with focus');
});

test('a view removed from its own More leaves focus in the panel, not on the page', async () => {
  let views = [{ id: 3, name: 'Big ones', query: 'size:>1GB' }];
  const { place, panel } = await libraryShown(5, (method, path) => {
    if (path === '/api/views' && method === 'GET') return { items: views };
    if (path === '/api/views/3' && method === 'DELETE') {
      views = [];
      return {};
    }
    return undefined;
  });
  const view = place.mount(panel, route('library', { item: 'view', id: 3 }));
  atEnd(() => view.unmount());
  const more = () => panel.querySelector('.library-more');
  await until(() => more() && !more().hidden, 'its More');
  more().focus();
  more().click();
  await until(() => [...document.querySelectorAll('.menu [role^="menuitem"]')].find((b) => b.textContent.includes('Remove this view')), 'the menu');
  [...document.querySelectorAll('.menu [role^="menuitem"]')].find((b) => b.textContent.includes('Remove this view')).click();
  await until(() => document.querySelector('.stage .dialog-action'), 'the confirm');
  document.querySelector('.stage .dialog-action').click();
  await until(() => more().hidden, 'More hidden with the view gone');
  await settled();
  equal(document.activeElement === document.body, false, 'focus not on the page');
});

test('a view, a collection or a library folder that isn’t there says so, and asks for no rows', async () => {
  const { app, api, place, panel } = await libraryShown(5);
  for (const r of [route('library', { item: 'collection', id: 9 }), route('library', { item: 'view', id: 9 }), route('library', { item: 'folder', root: 'r00000009', path: '' })]) {
    const asked = api.calls.length;
    const view = place.mount(panel, r);
    await until(() => panel.querySelector('.empty-title'), 'it says so');
    equal(panel.querySelector('.empty-title').textContent, `This ${r.item} isn’t in the library any more`);
    equal(api.calls.slice(asked).some((c) => c.path.includes('offset=')), false, 'no rows asked for');
    equal(panel.querySelector('.library-list').hidden, true, 'no rows shown');
    equal(view.context().selected, 0);
    app.run('library.select-all');
    equal(panel.querySelector('.selection-bar').hidden, true, 'nothing to select');
    view.unmount();
  }
});

test('the folder shown is the sidebar’s current item: the folders above it open as it is shown', async () => {
  const { place } = await libraryOver((method, path) => {
    if (path === '/api/tree') return { items: [{ id: 'r1', label: 'Main', count: 3, folders: [{ name: 'loras', path: 'loras', count: 3, folders: [{ name: 'SDXL', path: 'loras/SDXL', count: 2, folders: [{ name: 'x', path: 'loras/SDXL/x', count: 1 }] }] }] }] };
    return undefined;
  });
  const folders = (r) => place.sidebar(r).groups.find((g) => g.id === 'library.folders').items;
  const at = route('library', { item: 'folder', root: 'r1', path: 'loras/SDXL' });
  equal(folders(at).map((i) => i.label).join(), 'Main,loras,SDXL', 'open down to it, not inside it');
  folders(at)[1].toggle();
  equal(folders(at).map((i) => i.label).join(), 'Main,loras', 'and folded again while it shows');
  equal(folders(route('library', { item: 'all' })).length, 2);
});

// A job as the jobs store holds it, running since a second before now.
const job = (id, kind, extra = {}) => ({ id, kind, lane: 'network', state: 'running', title: `Job ${id}`, byPerson: true, stopping: false,
  progress: null, started: new Date(Date.now() - 1000).toISOString(), ...extra });

test('the bar shows the work on the models once it has run 400 ms: the scan first, then the person’s', () => {
  const now = Date.now();
  const at = (ms) => new Date(now - ms).toISOString();
  equal(workOf([], now).job, null);
  const quick = job(1, 'identify', { started: at(SHOW_AFTER - 100) });
  const { job: none, soon } = workOf([quick], now);
  equal(none, null, 'work not 400 ms old says nothing yet');
  equal(soon, now + 100, 'and is due in 100 ms');
  equal(workOf([job(2, 'outputs'), job(3, 'identify', { state: 'done' })], now).job, null, 'neither the output folders nor work that ended');
  const mine = job(4, 'update-check', { started: at(5000) });
  const background = job(5, 'hash', { byPerson: false, started: at(9000) });
  equal(workOf([background, mine], now).job.id, 4, 'the person’s before the background’s');
  equal(workOf([background, mine, job(6, 'scan', { byPerson: false })], now).job.id, 6, 'the scan before all');
});

test('the work says what it is and how far, the file in hand counted, with no dot', () => {
  equal(workWords(job(1, 'scan', { progress: { done: 128, total: 198 } })), 'Scanning 128 of 198');
  equal(workWords(job(1, 'scan')), 'Scanning');
  equal(workWords(job(1, 'identify-all', { title: 'Identifying 35 files', progress: { done: 11, total: 35, note: 'ae.safetensors' } })), 'Identifying 12 of 35');
  equal(workWords(job(1, 'identify-all', { progress: { done: 35, total: 35, note: 'Fetching 4 pictures' } })), 'Fetching 4 pictures');
  equal(workWords(job(1, 'identify', { title: 'Identifying ae.safetensors', progress: { done: 0, total: 1, note: 'ae.safetensors' } })), 'Identifying ae.safetensors');
  equal(workWords(job(1, 'update-check', { title: 'Checking 1,200 models for updates', progress: { done: 3, total: 1200 } })), 'Checking 3 of 1,200 for updates');
  equal(workCount(job(1, 'update-check', { progress: { done: 3, total: 1200 } })), '', 'its words say how far');
  equal(workWords(job(1, 'move', { title: 'Moving 3 models', progress: { done: 1, total: 3 } })), 'Moving 3 models');
  equal(workCount(job(1, 'move', { title: 'Moving 3 models', progress: { done: 1, total: 3 } })), '1 of 3', 'another job’s count is beside the bar');
  equal(workCount(job(1, 'move', { title: 'Moving a model', progress: { done: 0, total: 1 } })), '', 'one thing isn’t counted');
});

test('a model says it is being identified only while a job will look it up', () => {
  const waiting = model(1, { status: 'unidentified', unchecked: true });
  const looked = model(2, { status: 'unidentified', unchecked: false });
  const known = model(3);
  const all = job(9, 'identify-all', { progress: { done: 0, total: 2, note: 'model_1.safetensors' } });
  equal(identifying(waiting, [all]), 'now', 'the file in hand');
  equal(identifying(waiting, [{ ...all, progress: { done: 0, total: 2, note: 'other.safetensors' } }]), 'waiting');
  equal(identifying(waiting, [{ ...all, state: 'queued' }]), 'waiting', 'a queued job’s too');
  equal(identifying(looked, [all]), '', 'Identify all takes only those not looked up yet');
  equal(identifying(known, [all]), '');
  equal(identifying(waiting, [{ ...all, state: 'done' }]), '', 'not once it ended');
  const one = job(10, 'identify', { progress: { done: 0, total: 1, note: 'model_2.safetensors' } });
  equal(identifying(waiting, [one]), '', 'another’s Identify isn’t this one’s');
  equal(identifying(looked, [one], new Map([[10, [2]]])), 'now', 'the ones the Library asked for');
  equal(identifying(waiting, [{ ...one, byPerson: false }]), 'waiting', 'identifying new files takes every one not looked up yet');
});

test('while models are identified the bar says how far, with Stop, and their rows say so', async () => {
  const { app, panel, row, api } = await libraryShown(3, (method, path, body, all) => {
    if (!all[0].unchecked) all.forEach((m, i) => Object.assign(m, { status: 'unidentified', unchecked: i < 2 }));
    return undefined;
  });
  const words = () => panel.querySelector('.panel-bar-words').textContent;
  equal(panel.querySelector('.library-scan').hidden, true, 'no work, no strip');
  app.stores.jobs.set([job(7, 'identify-all', { title: 'Identifying 2 files', progress: { done: 0, total: 2, note: 'model_1.safetensors' } })]);
  await until(() => words() === 'Identifying 1 of 2', 'the bar’s words');
  equal(panel.querySelector('.library-scan').hidden, false);
  await until(() => row(1).querySelector('.row-line').textContent === 'Identifying…', 'the file in hand');
  equal(row(2).querySelector('.row-line').textContent, 'Waiting');
  equal(row(3).querySelector('.row-line').textContent, 'v1', 'one looked up already keeps its line');
  panel.querySelector('.library-stop').click();
  await until(() => api.calls.some((c) => c.method === 'POST' && c.path === '/api/jobs/7/stop'), 'Stop sent');
  app.stores.jobs.set([{ ...job(7, 'identify-all'), state: 'done' }]);
  await until(() => panel.querySelector('.library-scan').hidden, 'the strip gone');
  await until(() => row(1).querySelector('.row-line').textContent === 'v1', 'the rows as they were');
  equal(words(), '0 B', 'the bar’s words as they were');
});

test('a row whose name another row read has shows its folder, whatever Display options say', () => {
  const twins = twinNames([{ name: 'sdxl_vae' }, { name: 'ae' }, { name: 'SDXL_VAE' }, { name: 'detail' }]);
  deepEqual([...twins], ['sdxl_vae'], 'a twin by its name, ignoring case');
  const show = ['version', 'size'];
  deepEqual(showFor({ name: 'Sdxl_Vae' }, show, twins), ['version', 'size', 'folder'], 'a twin shows its folder');
  equal(showFor({ name: 'ae' }, show, twins), show, 'another as Display options say');
  equal(showFor({ name: 'sdxl_vae' }, ['folder'], twins).length, 1, 'the folder once, where it shows already');
});

test('the sidebar’s first three say how many models they hold, once read', () => {
  const said = (items) => items.map((x) => `${x.label}:${x.count ?? '-'}`).join();
  equal(said(firstItems()), 'All models:-,Favourites:-,Recently added:-', 'no count before it is read');
  equal(said(firstItems({ all: 1234, favourites: 0, recent: 7 })), 'All models:1,234,Favourites:0,Recently added:7');
});
