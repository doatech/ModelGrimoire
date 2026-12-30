import { ApiError } from '../core/api.js';
import { createApp, crossedWords, queueDoneWords, railDot, railWords } from '../frame/app.js';
import { inField, keyName, watchKeys } from '../frame/keys.js';
import { h } from '../core/dom.js';
import { format, route } from '../frame/routes.js';
import { fakeApi, fakeHistory, settled } from './fakeapi.js';
import { deepEqual, equal, test } from './runner.js';

test('the Downloads dot: needs you wins over working, and nothing is none; its tooltip counts', () => {
  equal(railDot([]), '');
  equal(railDot([{ state: 'done' }, { state: 'paused' }]), '');
  equal(railDot([{ state: 'downloading' }]), 'working');
  equal(railDot([{ state: 'waiting' }, { state: 'needs_you' }]), 'needs-you');
  equal(railWords([]).words, 'Downloads');
  equal(railWords([{ state: 'done' }, { state: 'paused' }]).words, 'Downloads', 'nothing more with no dot');
  equal(railWords([{ state: 'downloading' }, { state: 'waiting' }, { state: 'downloading' }]).words, 'Downloads: 2 downloading', 'how many, in a few words');
  equal(railWords([{ state: 'waiting' }, { state: 'queued' }]).words, 'Downloads: 1 waiting', 'held by the network or a site, its dot working');
  equal(railWords([{ state: 'waiting' }, { state: 'needs_you' }]).words, 'Downloads: 1 needs you');
  equal(railWords([{ state: 'needs_you' }, { state: 'downloading' }, { state: 'needs_you' }]).words, 'Downloads: 2 need you', 'how many, not one');
});

test('one message when the queue is done, saying how many', () => {
  equal(queueDoneWords([{ title: 'A', size: 1024 ** 3 }, { title: 'B', size: 1024 ** 3 }]), '2 downloads finished.');
  equal(queueDoneWords([{ title: 'Aurora XL Base', size: 218 * 1024 ** 2 }]), 'Aurora XL Base is downloaded.');
});

test('keys are named as Windows writes them, and fields keep their own', () => {
  equal(keyName({ key: 'f', ctrlKey: true }), 'Ctrl+F');
  equal(keyName({ key: 'F10', shiftKey: true }), 'Shift+F10');
  equal(keyName({ key: 'Delete' }), 'Delete');
  equal(inField(h('input', { type: 'text' })), true);
  equal(inField(h('input', { type: 'checkbox' })), false);
  equal(inField(h('textarea')), true);
  equal(inField(h('button')), false);
  equal(inField(null), false);
  // A Cyrillic layout's F key with Ctrl is Ctrl F, as it is in Windows; AltGr
  // (Ctrl Alt with a character) types.
  equal(keyName({ key: 'а', code: 'KeyF', ctrlKey: true }), 'Ctrl+F');
  equal(keyName({ key: 'а', code: 'KeyF' }), 'А', 'without Ctrl it is what it types');
  equal(keyName({ key: 'f', code: 'KeyF', ctrlKey: true, altKey: true }), 'Ctrl+Alt+F');
  equal(keyName({ key: 'ł', code: 'KeyL', ctrlKey: true, altKey: true }), 'Ctrl+Alt+Ł', 'AltGr L on a Polish layout');
});

test('the fixed keys: Ctrl F anywhere, Esc puts a sheet away first, a field keeps Delete, a key taken isn’t answered again', () => {
  const heard = [];
  const sheet = { out: true, putAway: () => { sheet.out = false; heard.push('sheet away'); } };
  const view = {
    sheet: () => (sheet.out ? sheet : null),
    keys: { escape: () => heard.push('escape') && true, delete: () => heard.push('delete') && true, rename: () => heard.push('rename') && true, menu: () => heard.push('menu') && true },
  };
  const root = h('div', null, h('input', { type: 'text' }), h('input', { type: 'checkbox' }), h('button', { type: 'button' }, 'A row'));
  const frame = { view, panel: root, putSideAway: () => false };
  document.body.append(root);
  const [text, box, row] = root.children;
  const stop = watchKeys(frame, { search: () => heard.push('search'), doc: document });
  const press = (el, init) => {
    const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  try {
    equal(press(text, { key: 'а', code: 'KeyF', ctrlKey: true }), true, 'Ctrl F on a Cyrillic layout, in a field');
    equal(press(text, { key: 'Delete' }), false, 'a field’s Delete is its own');
    equal(press(box, { key: 'Delete' }), true, 'a tick box takes no typing');
    equal(press(row, { key: 'Escape' }), true);
    equal(press(row, { key: 'Escape' }), true, 'the second Esc is the place’s');
    equal(press(row, { key: 'F2' }), true);
    equal(press(row, { key: 'F10', shiftKey: true }), true);
    equal(press(row, { key: 'f', code: 'KeyF', ctrlKey: true, altKey: true }), false, 'AltGr F types');
    // A key a list or a menu took (its default prevented) isn't answered again.
    const taken = (ev) => ev.preventDefault();
    row.addEventListener('keydown', taken);
    press(row, { key: 'Delete' });
    row.removeEventListener('keydown', taken);
    equal(press(row, { key: 'Delete', isComposing: true }), false, 'a key in an IME’s composition');
    deepEqual(heard, ['search', 'delete', 'sheet away', 'escape', 'rename', 'menu']);
  } finally {
    stop();
    root.remove();
  }
});

test('Esc puts the add box away wherever focus is, after the sidebar’s sheet and before the place’s', () => {
  const heard = [];
  let side = true;
  let box = true;
  const sheet = { out: true, putAway: () => { sheet.out = false; heard.push('sheet'); } };
  const frame = {
    view: { sheet: () => (sheet.out ? sheet : null), keys: { escape: () => heard.push('escape') && true } },
    putSideAway: () => side && !(side = false) && heard.push('side') > 0,
  };
  const add = { shown: () => box, putAway: () => { box = false; heard.push('add'); } };
  const row = h('button', { type: 'button' }, 'A row');
  document.body.append(row);
  const stop = watchKeys(frame, { search: () => {}, add, doc: document });
  try {
    for (let i = 0; i < 4; i++) row.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    deepEqual(heard, ['side', 'add', 'sheet', 'escape']);
  } finally {
    stop();
    row.remove();
  }
});

test('Esc with nothing on top and no selection leaves a field for the control nearest it', () => {
  const panel = h('main', null, h('button', { type: 'button', class: 'before' }, 'Speed limit'), h('input', { type: 'text', class: 'f1' }), h('input', { type: 'text', class: 'f2' }));
  const first = h('main', null, h('input', { type: 'text', class: 'f0' }), h('button', { type: 'button', class: 'after' }, 'Save'));
  document.body.append(panel, first);
  const frame = { panel, view: { keys: {} }, putSideAway: () => false };
  const stop = watchKeys(frame, { search: () => {}, doc: document });
  const esc = (el) => {
    el.focus();
    const ev = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  try {
    equal(esc(panel.querySelector('.f2')), true, 'Esc is taken');
    equal(document.activeElement, panel.querySelector('.before'), 'to the nearest control before it, past another field');
    frame.panel = first;
    esc(first.querySelector('.f0'));
    equal(document.activeElement, first.querySelector('.after'), 'else the one after it');
    // A selection cleared answers Esc first, and the field keeps focus.
    frame.view.keys.escape = () => true;
    const f1 = panel.querySelector('.f1');
    frame.panel = panel;
    esc(f1);
    equal(document.activeElement, f1, 'the place took it');
  } finally {
    stop();
    panel.remove();
    first.remove();
  }
});

test('Back and Forward: Alt with an arrow, the keyboard’s keys, the mouse’s buttons and Backspace out of a field, never under a layer', () => {
  const heard = [];
  const frame = { view: { keys: {} }, putSideAway: () => false };
  const root = h('div', null, h('input', { type: 'text' }), h('button', { type: 'button' }, 'A row'));
  const layer = h('div', { class: 'layers' }, h('button', { type: 'button' }, 'A menu item'));
  document.body.append(root, layer);
  const [text, row] = root.children;
  const item = layer.firstChild;
  const stop = watchKeys(frame, { search: () => {}, back: () => heard.push('back'), forward: () => heard.push('forward'), doc: document });
  const press = (el, init) => {
    const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  const mouse = (el, type, button) => {
    const ev = new MouseEvent(type, { bubbles: true, cancelable: true, button });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  try {
    equal(press(row, { key: 'ArrowLeft', altKey: true }), true, 'Alt ←');
    equal(press(text, { key: 'ArrowRight', altKey: true }), true, 'Alt → in a field too');
    equal(press(row, { key: 'Backspace' }), true, 'Backspace out of a field');
    equal(press(text, { key: 'Backspace' }), false, 'a field’s Backspace is its own');
    equal(press(row, { key: 'BrowserBack' }), true, 'the keyboard’s Back key');
    equal(press(row, { key: 'ArrowLeft' }), false, 'an arrow alone is the list’s');
    equal(mouse(row, 'mousedown', 3), true, 'the browser’s own step held back on the press');
    equal(heard.length, 4, 'the press alone steps nowhere');
    equal(mouse(row, 'mouseup', 3), true, 'the mouse’s back button');
    equal(mouse(row, 'mouseup', 4), true, 'and its forward button');
    equal(mouse(row, 'mouseup', 0), false, 'a click is a click');
    equal(press(item, { key: 'Backspace' }), true, 'in a menu, held back');
    equal(mouse(item, 'mouseup', 3), true);
    deepEqual(heard, ['back', 'forward', 'back', 'back', 'back', 'forward'], 'nothing stepped under a layer');
  } finally {
    stop();
    root.remove();
    layer.remove();
  }
});

test('Ctrl A selects all in the place that has it, not in a field, a menu or the add box', () => {
  const heard = [];
  const root = h('div', null, h('input', { type: 'text' }), h('button', { type: 'button' }, 'A row'));
  const floats = h('div', { class: 'floats' }, h('button', { type: 'button' }, 'A link in the add box'));
  const layer = h('div', { class: 'layers' }, h('button', { type: 'button' }, 'A menu item'));
  document.body.append(root, floats, layer);
  const selectAll = () => {
    heard.push('all');
    return true;
  };
  const frame = { floats, view: { keys: { selectAll } }, putSideAway: () => false };
  const stop = watchKeys(frame, { search: () => {}, doc: document });
  const ctrlA = (el, init = {}) => {
    const ev = new KeyboardEvent('keydown', { key: 'a', code: 'KeyA', ctrlKey: true, bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  const [text, row] = root.children;
  try {
    equal(ctrlA(text), false, 'a field selects its own words');
    equal(ctrlA(layer.firstChild), false, 'a menu');
    equal(ctrlA(floats.firstChild), false, 'the add box');
    equal(heard.length, 0, 'none of them selected the list');
    equal(ctrlA(row), true, 'the list');
    equal(ctrlA(document.body, { key: 'A', shiftKey: true }), false, 'Ctrl Shift A is another key');
    equal(ctrlA(row, { key: 'ф' }), true, 'on a Cyrillic layout, by the key pressed');
    deepEqual(heard, ['all', 'all']);
    frame.view.keys = {};
    equal(ctrlA(row), false, 'a place with no Select all leaves the key alone');
  } finally {
    stop();
    root.remove();
    floats.remove();
    layer.remove();
  }
});

test('Delete acts on what is selected wherever focus is on the page; it and F2 act on the row with focus only from the panel or the page itself, and neither from the add box or a menu', () => {
  const heard = [];
  let selected = 0;
  const control = (words) => h('button', { type: 'button' }, words);
  const side = h('nav', null, control('Checkpoints'));
  const panel = h('main', null, control('A row'));
  const floats = h('div', { class: 'floats' }, control('Close the add box'));
  const layer = h('div', { class: 'layers' }, control('A menu item'));
  document.body.append(side, panel, floats, layer);
  const keys = { delete: () => heard.push('delete') && true, rename: () => heard.push('rename') && true, selectAll: () => heard.push('all') && true };
  const frame = { panel, floats, view: { keys, context: () => ({ place: 'library', selected }) }, putSideAway: () => false };
  const stop = watchKeys(frame, { search: () => {}, doc: document });
  const press = (el, init) => {
    const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  try {
    // Nothing selected: the keys would act on the list's focused row.
    for (const key of ['Delete', 'F2']) {
      equal(press(side.firstChild, { key }), false, `${key} on a sidebar item`);
      equal(press(floats.firstChild, { key }), false, `${key} in the add box`);
      equal(press(layer.firstChild, { key }), false, `${key} in a menu`);
    }
    deepEqual(heard, [], 'none of them reached the list under it');
    equal(press(panel.firstChild, { key: 'Delete' }), true, 'in the panel');
    equal(press(panel.firstChild, { key: 'F2' }), true);
    equal(press(document.body, { key: 'Delete' }), true, 'with focus on nothing');
    equal(press(side.firstChild, { key: 'a', code: 'KeyA', ctrlKey: true }), true, 'Ctrl A from the sidebar selects the list’s models');
    deepEqual(heard.splice(0), ['delete', 'rename', 'delete', 'all']);
    // Models selected: Delete asks about them from where a click on the
    // sidebar leaves focus; F2 is the focused row's still.
    selected = 3;
    equal(press(side.firstChild, { key: 'Delete' }), true, 'Delete on a sidebar item, models selected');
    equal(press(side.firstChild, { key: 'F2' }), false, 'F2 renames no selection');
    equal(press(floats.firstChild, { key: 'Delete' }), false, 'not from the add box');
    equal(press(layer.firstChild, { key: 'Delete' }), false, 'nor from a menu');
    deepEqual(heard, ['delete']);
  } finally {
    stop();
    for (const el of [side, panel, floats, layer]) el.remove();
  }
});

test('Back and Forward step through the routes the app showed, never past the first, nor to one before a reload', async () => {
  const { location, history, nav } = fakeHistory();
  const app = createApp({ api: fakeApi(() => ({})), location, history });
  nav.stepped = app.stepped;
  const shown = () => format(app.stores.route.get());
  app.go('#/library/kind/lora', { replace: true });
  equal(nav.entries.length, 1, 'the start takes the entry the page opened in');
  equal(app.back(), false, 'nothing behind the first');
  app.go('#/model/5');
  app.go('#/model/5/files');
  app.go('#/model/5/metadata');
  const from = app.before((r) => r.place !== 'model' || r.id !== 5);
  deepEqual([format(from.route), from.steps], ['#/library/kind/lora', 3], 'the route before the model’s own');
  equal(app.back(from.steps), true);
  await settled();
  equal(shown(), '#/library/kind/lora', 'where the model was opened from');
  equal(app.forward(), true);
  await settled();
  equal(shown(), '#/model/5', 'Forward comes to the model again');
  app.go('#/downloads');
  equal(app.forward(), false, 'a route gone to drops what was ahead');
  equal(nav.entries.length, 3);

  // An entry the browser made itself (a link it followed) is the one after.
  history.pushState(null, '', '#/activity');
  app.stepped(null, '#/activity');
  equal(shown(), '#/activity');
  equal(format(app.before(() => true).route), '#/downloads');
  equal(app.back(), true);
  await settled();
  equal(shown(), '#/downloads');

  // Opened again on the same history (a reload): what was before is unknown.
  const again = createApp({ api: fakeApi(() => ({})), location, history });
  nav.stepped = again.stepped;
  again.go(location.hash, { replace: true });
  equal(again.back(), false, 'none of the entries before the reload');
  equal(again.before(() => true), null);
  equal(nav.i, 2, 'nor did it step');
});

// An app over a fake API whose load reads nothing, and a stand-in for the
// frame's messages.
async function loadedApp() {
  const api = fakeApi((method, path) => {
    if (path.startsWith('/api/downloads') || path.startsWith('/api/jobs') || path.startsWith('/api/activity') || path.startsWith('/api/roots')) return { items: [] };
    if (path === '/api/layout') return { kinds: [] };
    if (path === '/api/space') return { items: [] };
    if (path === '/api/settings') return { revision: 1, settings: {} };
    return {};
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  const told = [];
  app.setMessages({ done: (m) => told.push(['done', m.text]), problem: (m) => told.push(['problem', m.text]) });
  await app.reload();
  let seq = 0;
  const hear = (event, data) => app.event({ id: ++seq, event, data: JSON.stringify(data) });
  return { app, told, hear };
}

test('a job that changed nothing says why as a problem; a link copied is offered, Add it opening the add box with it', async () => {
  const { app, told, hear } = await loadedApp();
  const job = { id: 8, byPerson: true, state: 'running', title: 'Bringing back 1 model' };
  hear('job.added', job);
  hear('activity.added', { id: 2, kind: 'models.stayed', text: 'Queued nothing to bring back.', ref: { job: 8 } });
  hear('job.done', { ...job, state: 'done' });
  await settled();
  deepEqual(told, [['problem', 'Queued nothing to bring back.']]);
  const opened = [];
  app.actions.add({ id: 'add.open', title: 'Add', run: (ctx) => opened.push(ctx) });
  let offer;
  app.setMessages({ done: (m) => (offer = m), problem: () => {} });
  hear('clipboard.link', { url: 'https://civitai.com/models/1', service: 'civitai' });
  equal(offer.text, 'You copied a Civitai link.');
  offer.action.run();
  await settled();
  deepEqual(opened, [{ text: 'https://civitai.com/models/1' }]);
});

test('the drives’ free space keeps the newest read’s answer, whichever answer comes last', async () => {
  const asked = [];
  const api = fakeApi((method, path) => (path === '/api/space' ? new Promise((resolve) => asked.push(resolve)) : {}));
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  const space = (free) => ({ items: [{ root: 'r1', drive: 'D:', free, total: 1000 }] });
  const before = app.readSpace();
  const after = app.readSpace();
  await settled();
  equal(asked.length, 2, 'two reads under way');
  asked[1](space(200)); // the newer read, after a delete, answers first
  await after;
  equal(app.stores.space.get()[0].free, 200);
  asked[0](space(100)); // a slow drive's older answer
  await before;
  equal(app.stores.space.get()[0].free, 200, 'the older answer, come late, must not replace it');
});

test('a place that asks for a job’s entry gets it, and the frame doesn’t tell it', async () => {
  const { app, told, hear } = await loadedApp();
  const job = { id: 7, byPerson: true, state: 'running', title: 'Identifying' };
  hear('job.added', job);
  const got = app.entryOf(7);
  hear('activity.added', { id: 1, kind: 'identify.unproven', text: 'None of the files is it.', ref: { job: 7, model: 3 } });
  hear('job.done', { ...job, state: 'done' });
  equal((await got).kind, 'identify.unproven');
  deepEqual(told, [], 'the frame told nothing of it');

  // Another job's entry is still the frame's.
  hear('job.added', { ...job, id: 8 });
  hear('activity.added', { id: 2, kind: 'models.moved', text: 'Moved 1 model.', ref: { job: 8 } });
  hear('job.done', { ...job, id: 8, state: 'done' });
  await settled();
  deepEqual(told, [['done', 'Moved 1 model.']]);
});

test('a job asked for that fails or ended before the ask answers null, or its entry', async () => {
  const { app, hear } = await loadedApp();
  const job = { id: 9, byPerson: true, state: 'running', title: 'Identifying' };
  hear('job.added', job);
  const got = app.entryOf(9);
  hear('job.done', { ...job, state: 'failed', error: { code: 'stopped', message: 'Stopped.' } });
  equal(await got, null);

  // Its entry heard before the ask, the job ending after: the entry.
  hear('job.added', { ...job, id: 10 });
  hear('activity.added', { id: 3, kind: 'identify.done', text: 'Found it.', ref: { job: 10 } });
  const late = app.entryOf(10);
  hear('job.done', { ...job, id: 10, state: 'done' });
  equal((await late).text, 'Found it.');
});

test('a job the page followed that ended while the stream was away is told once the load has it, and only then', async () => {
  // What the server has: changed while the stream is away.
  const now = { jobs: [], entries: [] };
  const api = fakeApi((method, path) => {
    if (path.startsWith('/api/jobs')) return { items: now.jobs };
    if (path.startsWith('/api/activity')) return { items: now.entries };
    if (path.startsWith('/api/downloads') || path.startsWith('/api/roots') || path === '/api/space') return { items: [] };
    if (path === '/api/layout') return { kinds: [] };
    if (path === '/api/settings') return { revision: 1, settings: {} };
    return {};
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  const told = [];
  app.setMessages({ done: (m) => told.push(['done', m.text]), problem: (m) => told.push(['problem', m.text]) });
  // An older job of the person's, read as ended by the first load: never told.
  now.jobs = [{ id: 1, byPerson: true, state: 'failed', title: 'Moving 1 model', error: { code: 'x', message: 'Gone.' } }];
  await app.reload();
  let seq = 0;
  const hear = (event, data) => app.event({ id: ++seq, event, data: JSON.stringify(data) });
  const move = { id: 7, byPerson: true, state: 'running', title: 'Moving 2 models' };
  const identify = { id: 8, byPerson: true, state: 'running', title: 'Identifying' };
  const failing = { id: 9, byPerson: true, state: 'running', title: 'Deleting 1 model' };
  for (const j of [move, identify, failing]) hear('job.added', j);
  const entry = app.entryOf(8);
  let ended = '';
  app.jobEnded(7).then((s) => (ended = s));

  // The stream drops; the three end meanwhile; hello reloads.
  now.jobs = [{ ...move, state: 'done' }, { ...identify, state: 'done' }, { ...failing, state: 'failed', error: { code: 'not_found', message: 'Its file is gone.' } }, now.jobs[0]];
  now.entries = [
    { id: 12, kind: 'identify.done', text: 'Found it.', ref: { job: 8 } },
    { id: 11, kind: 'models.moved', text: 'Moved 2 models.', ref: { job: 7, undo: 1 } },
  ];
  await app.reload();
  await settled();
  deepEqual(told, [['done', 'Moved 2 models.'], ['problem', 'Deleting 1 model didn’t finish. Its file is gone.']]);
  equal((await entry)?.text, 'Found it.', 'the place that asked has its entry');
  equal(ended, 'done', 'a part that waits for the job hears its end');

  // A job.done replayed after the load (it ended between the load's reads) isn't told again.
  seq = 0;
  hear('job.done', { ...move, state: 'done' });
  hear('job.done', { ...failing, state: 'failed', error: { code: 'not_found', message: 'Its file is gone.' } });
  await settled();
  equal(told.length, 2, 'each told once');
});

// appOver is an app whose reads answer from fixed data, loaded.
async function appOver(handle = () => null) {
  const api = fakeApi((method, path, body) => {
    const own = handle(method, path, body);
    if (own !== null) return own;
    if (path === '/api/settings') return { revision: 1, settings: { downloads: { filesAtOnce: 2, connections: 16 } } };
    if (path.startsWith('/api/downloads')) return { items: [{ id: 1, state: 'queued', title: 'A' }] };
    if (path === '/api/layout') return { kinds: [] };
    if (path === '/api/app') return {};
    return { items: [] };
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  await app.reload();
  return { app, api };
}

const heard = (id, event, data) => ({ id, event, data: JSON.stringify(data) });

test('an action’s answer read before an event about its download is dropped', async () => {
  const { app } = await appOver();
  app.event(heard(5, 'download.changed', { id: 1, state: 'paused', title: 'A' }));
  app.putDownload({ id: 1, state: 'queued', title: 'A' }, 3);
  equal(app.stores.downloads.get()[0].state, 'paused', 'an older answer');
  app.putDownload({ id: 1, state: 'downloading', title: 'A' }, 6);
  equal(app.stores.downloads.get()[0].state, 'downloading', 'a newer answer');
});

test('settings are saved against the revision held, and a crossed save says what changed', async () => {
  let refuse = null;
  let elsewhere = null; // the settings as another change left them
  const { app, api } = await appOver((method, path, body) => {
    if (method === 'GET' && path === '/api/settings' && elsewhere) return elsewhere;
    if (method !== 'PUT') return null;
    if (refuse) throw refuse;
    return { revision: body.revision + 1, settings: body.settings };
  });
  equal(await app.saveSettings('downloads', { filesAtOnce: 3 }), null);
  const put = api.calls.find((c) => c.method === 'PUT');
  equal(put.body.revision, 1);
  deepEqual(put.body.settings.downloads, { filesAtOnce: 3, connections: 16 }, 'only what changed, the rest kept');
  equal(app.stores.settings.get().revision, 2);

  refuse = new ApiError(400, 'invalid', 'Files at once must be between 1 and 8.', 'downloads.filesAtOnce');
  deepEqual(await app.saveSettings('downloads', { filesAtOnce: 9 }), { message: 'Files at once must be between 1 and 8.', field: 'downloads.filesAtOnce' });

  refuse = new ApiError(409, 'stale', 'Changed.');
  elsewhere = { revision: 7, settings: { downloads: { filesAtOnce: 2, connections: 16 } } };
  const said = { mine: '4', typed: true, value: (s) => s.downloads?.filesAtOnce, words: String };
  const got = await app.saveSettings('downloads', { filesAtOnce: 4 }, said);
  equal(got.crossed, true);
  // Read again, they say 2 at once, neither held nor sent.
  equal(app.stores.settings.get().revision, 7);
  equal(got.message, 'Changed elsewhere to 2 while you typed 4, so 4 wasn’t saved.');
});

test('a crossed save that changed another setting says so', () => {
  equal(crossedWords(null, { a: 1 }, { a: 2 }, { a: 1, b: 3 }), 'Another setting changed at the same time, so this wasn’t saved. Make the change again to save it.');
});

test('a sidebar group of the place’s own controls keeps them, and their focus, when it is drawn again', async () => {
  const { createSidebar } = await import('../frame/sidebar.js');
  const { createStore } = await import('../core/store.js');
  const { route } = await import('../frame/routes.js');
  const app = { stores: { ui: createStore({ folded: [] }), space: createStore([]), driveRoot: createStore(''), roots: createStore([]), jobs: createStore([]) }, saveUi: () => {}, run: () => {} };
  const side = createSidebar(app, { chosen: () => {} });
  document.body.append(side.el);
  const sw = h('input', { type: 'checkbox', role: 'switch' });
  const own = h('div', { class: 'own' }, sw);
  const spec = { title: 'Tidy up', groups: [{ id: 'a', items: [{ route: route('tidy', { item: 'space' }), label: 'Free up space', icon: 'bars' }] }, { id: 'tidy.rules', label: 'Automatic', el: own }] };
  try {
    side.show(spec, route('tidy', { item: 'space' }));
    equal(side.el.querySelector('.own'), own, 'the element is in the sidebar');
    sw.focus();
    sw.checked = true;
    side.show(spec, route('tidy', { item: 'space' }));
    equal(side.el.querySelector('.own'), own, 'the same element, not a copy');
    equal(sw.checked, true, 'its state kept');
    equal(document.activeElement, sw, 'its focus kept');
  } finally {
    side.el.remove();
  }
});

test('work on the models shows over the sidebar’s foot in every place while it runs, and leads to Activity', async () => {
  const { createSidebar } = await import('../frame/sidebar.js');
  const { createStore } = await import('../core/store.js');
  const { route } = await import('../frame/routes.js');
  const went = [];
  const jobs = createStore([]);
  const app = { stores: { ui: createStore({ folded: [] }), space: createStore([]), driveRoot: createStore(''), roots: createStore([]), jobs }, saveUi: () => {}, run: () => {}, go: (to) => went.push(to) };
  const side = createSidebar(app, { chosen: () => {} });
  document.body.append(side.el);
  const work = side.el.querySelector('.sidebar-work');
  const long = new Date(Date.now() - 5000).toISOString();
  try {
    side.show({ title: 'Downloads', groups: [] }, route('downloads'));
    equal(work.hidden, true, 'nothing running: nothing');
    jobs.set([{ id: 1, kind: 'identify-all', state: 'running', started: new Date().toISOString(), title: 'Identifying 10 models', progress: { done: 2, total: 10 } }]);
    equal(work.hidden, true, 'not before it has run a moment, so a quick one doesn’t flash');
    jobs.set([{ id: 1, kind: 'identify-all', state: 'running', started: long, title: 'Identifying 10 models', progress: { done: 2, total: 10 } }]);
    equal(work.hidden, false);
    equal(work.querySelector('.sidebar-work-words').textContent, 'Identifying 3 of 10', 'the file in hand of how many');
    equal(work.querySelector('.progress').getAttribute('aria-valuenow'), '20', 'its bar as far as it has got');
    work.click();
    deepEqual(went, ['#/activity/running']);
    jobs.set([{ id: 2, kind: 'move', state: 'running', started: long, title: 'Moving 3 models', progress: { done: 1, total: 3 } }]);
    deepEqual([work.querySelector('.sidebar-work-words').textContent, work.querySelector('.sidebar-work-count').textContent], ['Moving 3 models', '1 of 3'], 'its count where its words don’t say it');
    jobs.set([{ id: 3, kind: 'scan', state: 'running', started: long, title: 'Scanning', progress: null }]);
    const tall = work.getBoundingClientRect().height;
    equal(work.querySelector('.progress').hidden, false, 'no end known: the bar stays, empty, so the button keeps its height');
    jobs.set([{ id: 2, kind: 'move', state: 'running', started: long, title: 'Moving 3 models', progress: { done: 1, total: 3 } }]);
    equal(work.getBoundingClientRect().height, tall);
    work.focus();
    jobs.set([{ id: 2, kind: 'move', state: 'done', started: long, title: 'Moving 3 models' }]);
    equal(work.hidden, true, 'gone once it ends');
    equal(document.activeElement, side.el.querySelector('.sidebar-add'), 'focus on it goes to the sidebar, never to the page');
  } finally {
    side.el.remove();
  }
});

test('the rail: Library pressed on a model’s page shows the list it was opened over, from elsewhere the model; Activity’s dot while work runs', async () => {
  const { createFrame } = await import('../frame/frame.js');
  const { location, history, nav } = fakeHistory();
  const app = createApp({ api: fakeApi(() => ({})), location, history });
  nav.stepped = app.stepped;
  app.stores.roots.set([{ id: 'r1', label: 'Main', main: true }]);
  const root = h('div', { class: 'frame' });
  const firstRunHost = h('div', { hidden: true });
  document.body.append(root, firstRunHost);
  try {
    const frame = createFrame(app, { root, firstRunHost });
    const place = { sidebar: () => ({ title: 'Library', groups: [] }), mount: () => ({}) };
    frame.addPlace('library', place);
    frame.addPlace('model', place);
    frame.addPlace('downloads', { sidebar: () => ({ title: 'Downloads', groups: [] }), mount: () => ({}) });
    frame.addPlace('activity', { sidebar: () => ({ title: 'Activity', groups: [] }), mount: () => ({}) });
    const shown = () => format(app.stores.route.get());
    frame.start(route('library', { item: 'kind', tab: 'lora' }));
    app.go('#/model/5');
    frame.railButton('library').click();
    equal(shown(), '#/library/kind/lora', 'on a model’s page: the list');
    app.go('#/model/5');
    frame.railButton('downloads').click();
    frame.railButton('library').click();
    equal(shown(), '#/model/5', 'from another place: what was last shown there');

    const activity = frame.railButton('activity');
    const dot = () => activity.querySelector('.rail-dot');
    equal(dot().hidden, true, 'nothing running: no dot');
    app.stores.jobs.set([{ id: 1, kind: 'identify', state: 'running', started: new Date(Date.now() - 5000).toISOString(), title: 'Identifying 4 models', progress: { done: 1, total: 4 } }]);
    equal(dot().hidden, false, 'work running: the dot');
    equal(activity.getAttribute('aria-label'), 'Activity: Identifying 2 of 4', 'its name says what');
    equal(activity.dataset.tip, activity.getAttribute('aria-label'));
    app.stores.jobs.set([]);
    deepEqual([dot().hidden, activity.getAttribute('aria-label')], [true, 'Activity']);
  } finally {
    root.remove();
    firstRunHost.remove();
  }
});

test('a sidebar drawn again keeps its items and a group’s +, so what opened a dialog is there when it closes', async () => {
  const { createSidebar } = await import('../frame/sidebar.js');
  const { createStore } = await import('../core/store.js');
  const { route } = await import('../frame/routes.js');
  const app = { stores: { ui: createStore({ folded: [] }), space: createStore([]), driveRoot: createStore(''), roots: createStore([]), jobs: createStore([]) }, saveUi: () => {}, run: () => {} };
  const side = createSidebar(app, { chosen: () => {} });
  document.body.append(side.el);
  const ran = [];
  const spec = (name, n) => ({ title: 'Library', groups: [
    { id: 'a', items: [{ route: route('library'), label: 'All models', icon: 'tiles' }] },
    { id: 'c', label: 'Collections', add: { label: 'New collection', run: () => ran.push(n) },
      items: [{ route: route('library', { item: 'collection', id: 7 }), label: name, icon: 'folder' }] },
  ] });
  try {
    side.show(spec('Portraits', 1), route('library'));
    const item = side.el.querySelector('[data-key="#/library/collection/7"]');
    const plus = side.el.querySelector('.sidebar-group-add');
    equal(Boolean(item && plus), true, 'drawn');
    side.show(spec('Faces', 2), route('library'));
    equal(side.el.querySelector('[data-key="#/library/collection/7"]'), item, 'the same item, renamed');
    equal(item.isConnected && item.textContent.includes('Faces'), true, 'saying its new name');
    equal(side.el.querySelector('.sidebar-group-add'), plus, 'the same +');
    plus.click();
    deepEqual(ran, [2], 'the + runs what was drawn last');
    // A group's button with an icon of its own, which says what it will do
    // next and keeps focus as it changes (Folders' Unfold every folder).
    const folders = (all) => ({ title: 'Library', groups: [{ id: 'f', label: 'Folders', add: { label: all ? 'Fold every folder' : 'Unfold every folder', icon: all ? 'foldAll' : 'unfoldAll', run: () => {} }, items: [] }] });
    side.show(folders(false), route('library'));
    const unfold = side.el.querySelector('[data-key="add:f"]');
    equal(Boolean(unfold.querySelector('.icon-unfoldAll')), true);
    unfold.focus();
    side.show(folders(true), route('library'));
    equal(side.el.querySelector('[data-key="add:f"]'), unfold, 'the same button');
    equal(unfold.getAttribute('aria-label'), 'Fold every folder');
    equal(Boolean(unfold.querySelector('.icon-foldAll')), true);
    equal(document.activeElement, unfold, 'its focus kept');
  } finally {
    side.el.remove();
  }
});

test('a sidebar state with nothing in it is quiet: only a working item with a count turns', async () => {
  const { sideState } = await import('../frame/sidebar.js');
  const running = sideState({ state: 'working', count: '2' });
  equal(running.classList.contains('is-idle'), false, 'in its colour while it has a count');
  equal(running.querySelector('.state').classList.contains('is-turning'), true, 'turning while something runs');
  const none = sideState({ state: 'working', count: null });
  equal(none.classList.contains('is-idle'), true, 'in the item’s colour with none');
  equal(none.querySelector('.state').classList.contains('is-turning'), false, 'standing still with nothing running');
  equal(sideState({ state: 'needs-you' }).classList.contains('is-idle'), true, 'no count is none');
  equal(sideState({ state: 'needs-you', count: '1' }).classList.contains('is-idle'), false);
});
