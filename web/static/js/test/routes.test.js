import { format, home, parse, railOf, route, same } from '../frame/routes.js';
import { deepEqual, equal, test } from './runner.js';

// Every address the boards have a place for reads as its route and writes
// back as itself.
const ADDRESSES = [
  '#/library', '#/library/favourites', '#/library/recent', '#/library/view/12', '#/library/kind/lora',
  '#/library/kind/diffusion_model', '#/library/collection/5', '#/library/folder/r1a2b3c4d',
  '#/library/folder/r1a2b3c4d/loras/SDXL', '#/library/folder/r1a2b3c4d/loras/My%20styles%20%23%201',
  '#/model/12', '#/model/12/pictures', '#/model/12/versions', '#/model/12/files', '#/model/12/metadata',
  '#/downloads', '#/downloads/queue/needs-you', '#/downloads/queue/done-today',
  '#/downloads/history', '#/downloads/log',
  '#/tidy', '#/tidy/updates', '#/tidy/updates/text-encoder', '#/tidy/space/duplicate', '#/tidy/missing/lost', '#/tidy/unidentified/pages',
  '#/tidy/leftovers/partial', '#/tidy/storage', '#/tidy/storage/largest',
  '#/activity', '#/activity/running', '#/activity/needs-you', '#/activity/everything/downloads',
  '#/settings', '#/settings/accounts', '#/settings/about',
  '#/first-run', '#/first-run/accounts', '#/first-run/scan',
];

test('every place reads as its route and writes back the same', () => {
  for (const a of ADDRESSES) {
    const r = parse(a);
    equal(r === null, false, `${a} reads`);
    equal(format(r), a, `${a} writes back`);
  }
});

test('a route holds what its place takes', () => {
  deepEqual(parse('#/library/folder/r1a2b3c4d/loras/My%20styles'), route('library', { item: 'folder', root: 'r1a2b3c4d', path: 'loras/My styles' }));
  deepEqual(parse('#/library/kind/lora'), route('library', { item: 'kind', tab: 'lora' }));
  deepEqual(parse('#/model/7'), route('model', { id: 7, tab: 'overview' }));
  deepEqual(parse('#/downloads'), route('downloads', { item: 'queue', tab: 'all' }));
  deepEqual(parse('#/tidy'), route('tidy', { item: 'space' }));
  deepEqual(parse('#/activity'), route('activity', { item: 'everything', tab: 'all' }));
  deepEqual(parse('#/settings'), route('settings', { item: 'library' }));
  deepEqual(parse('#/settings/general'), route('settings', { item: 'library' }), 'General went: its address opens the first section');
  deepEqual(home(), parse('#/library'));
});

test('the longer ways of writing a place write back short', () => {
  for (const [long, short] of [['#/library/', '#/library'], ['#/model/12/overview', '#/model/12'], ['#/downloads/queue', '#/downloads'],
    ['#/downloads/queue/all', '#/downloads'], ['#/downloads/queue/active', '#/downloads'], ['#/tidy/space', '#/tidy'], ['#/activity/everything', '#/activity'],
    ['#/activity/everything/all', '#/activity'], ['#/activity/running/tidy', '#/activity/running'], ['#/activity/needs-you/library', '#/activity/needs-you'],
    ['#/settings/general', '#/settings'], ['#/settings/library', '#/settings'], ['#/first-run/folders', '#/first-run'], ['/settings', '#/settings']]) {
    equal(format(parse(long)), short, long);
  }
});

test('an address that names nothing reads as null', () => {
  for (const a of ['', '#', '#token=abc', '#library', '#/', '#/nowhere', '#/library/kinds/lora', '#/library/view/0', '#/library/view/x',
    '#/library/view/12/more', '#/library/kind/LoRA', '#/library/folder/C:', '#/library/folder/r1a2b3c4d/..', '#/library/folder/r1a2b3c4d/a/%2E%2E',
    '#/library/folder/r1a2b3c4d/a%2Fb', '#/library/folder/r1a2b3c4d/a%5Cb', '#/library/folder/r1a2b3c4d//x', '#/library/folder/r1a2b3c4d/%E0%A4%A',
    '#/model', '#/model/-1', '#/model/12/likes', '#/model/12/files/more', '#/downloads/queue/later', '#/downloads/history/x',
    '#/tidy/everything', '#/tidy/space/Dupes', '#/tidy/space/duplicates', '#/tidy/unidentified/xyz', '#/tidy/storage/by-kind', '#/tidy/updates/LoRA', '#/activity/all', '#/activity/running/now', '#/settings/keys', '#/settings/general/x',
    '#/first-run/done', `#/library/${'x'.repeat(1100)}`]) {
    equal(parse(a), null, a || '(nothing)');
  }
});

test('a model’s page is the Library’s on the rail, and routes compare by address', () => {
  equal(railOf(parse('#/model/3/files')), 'library');
  equal(railOf(parse('#/downloads/log')), 'downloads');
  equal(same(parse('#/downloads'), parse('#/downloads/queue/all')), true);
  equal(same(parse('#/downloads'), parse('#/downloads/history')), false);
  equal(same(null, parse('#/library')), false);
});
