// Restore and Export (places/settings/restore.js): what a person ticks is
// what is sent; a file chosen first never shows over a later one; a model
// linked manually is ticked only after the second question; a restore the
// library changed under is shown again with the ticks kept; a second Export
// press waits for the first.

import { ApiError } from '../core/api.js';
import { exportLibrary, openRestore } from '../places/settings/restore.js';
import { fakeApi } from './fakeapi.js';
import { deepEqual, equal, settled, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

const missing = (n, extra = {}) => ({ n, file: `m${n}.safetensors`, title: `Model ${n}`, size: 1024 ** 3, kind: 'lora', base: 'SDXL',
  to: { root: 'r1', path: 'loras/SDXL' }, place: 'Main/loras/SDXL', why: '', linked: false, pageFile: '', ...extra });
const preview = (extra = {}) => ({ exported: '2026-11-02T10:00:00Z', app: 'v0.9.0', models: 4, here: 1, unchanged: 0,
  changes: [{ id: 41, name: 'moonlit_lake.safetensors', place: 'Main/loras/SDXL', note: { from: '', to: 'for night scenes' }, collections: [], overwrites: false }],
  collections: [], missing: [missing(1), missing(2), missing(3, { linked: true, pageFile: 'm3_v2.safetensors' })], overwrites: 0, confirm: 'c1', ...extra });

// appWith is an app over a fake API whose answers come from handle, and its
// model events.
function appWith(handle) {
  const api = fakeApi(handle);
  const listeners = new Map();
  const app = {
    api,
    on: (name, fn) => {
      listeners.set(name, [...(listeners.get(name) ?? []), fn]);
      return () => listeners.set(name, listeners.get(name).filter((f) => f !== fn));
    },
    problem: () => {},
  };
  const hear = (name, data) => (listeners.get(name) ?? []).forEach((f) => f(data));
  return { app, api, hear };
}

const file = (name, text = '{"models": []}') => new File([text], name, { type: 'application/json' });
// top is the dialog shown on top: the one under it waits, out of sight.
const top = () => [...document.querySelectorAll('.stage[open] .dialog')].filter((d) => d.checkVisibility()).at(-1) ?? null;
const dialogTitle = () => top()?.querySelector('.dialog-title')?.textContent ?? '';
const box = (n) => document.querySelector(`.stage[open] .restore-tick[data-n="${n}"]`);
const tick = (input) => {
  input.click();
};

test('a file chosen first never shows over one chosen after it', async () => {
  testStage();
  const answers = [];
  const { app } = appWith((method, path) => (path === '/api/restore/preview' ? new Promise((resolve) => answers.push(resolve)) : null));
  const first = openRestore(app, file('first.json'));
  await until(() => answers.length === 1, 'the first preview asked');
  const second = openRestore(app, file('second.json'));
  await until(() => answers.length === 2, 'the second preview asked');
  answers[1](preview());
  await second;
  answers[0](preview());
  await first;
  equal(dialogTitle(), 'Restore from second.json');
  equal(document.querySelectorAll('.stage .dialog').length, 1, 'one dialog');
});

test('what is ticked is sent; one linked manually is ticked only after the second question and isn’t in the box for all', async () => {
  testStage();
  const { app, api } = appWith((method, path) => (path === '/api/restore/preview' ? preview() : path === '/api/restore' ? { job: 9 } : null));
  await openRestore(app, file('library.json'));
  await until(() => box(1), 'the rows');
  const all = document.querySelector('.stage[open] .restore-all input');
  tick(all);
  await settled();
  equal(box(1).checked && box(2).checked, true, 'the box for all ticks those that can be');
  equal(box(3).checked, false, 'but not the one linked manually');

  // Ticking it asks first; Cancel, which has focus, leaves it unticked.
  tick(box(3));
  await until(() => dialogTitle() === 'Download the file from its page?', 'the second question');
  equal(document.activeElement.classList.contains('dialog-cancel'), true, 'focus on Cancel');
  document.activeElement.click();
  await until(() => dialogTitle().startsWith('Restore from'), 'back to Restore');
  equal(box(3).checked, false, 'not ticked after Cancel');

  tick(box(3));
  await until(() => dialogTitle() === 'Download the file from its page?', 'asked again');
  top().querySelector('.dialog-action').click();
  await until(() => dialogTitle().startsWith('Restore from') && box(3).checked, 'ticked after yes');
  equal(top().querySelector('.dialog-action').textContent, 'Restore 1 model and download 3');

  tick(box(2));
  await settled();
  top().querySelector('.dialog-action').click();
  await until(() => api.calls.some((c) => c.path === '/api/restore'), 'sent');
  deepEqual(api.calls.find((c) => c.path === '/api/restore').body, { confirm: 'c1', download: [1, 3], other: [3] });
});

test('a restore the library changed under is shown again as it is now, the ticks kept that still can be', async () => {
  testStage();
  let confirm = 'c1';
  const { app, api } = appWith((method, path) => {
    if (path === '/api/restore/preview') return preview({ confirm, missing: confirm === 'c1' ? preview().missing : [missing(1), missing(2, { to: null, why: 'Its service no longer lists it.' })] });
    if (path === '/api/restore') {
      if (confirm === 'c1') {
        confirm = 'c2';
        throw new ApiError(409, 'stale', 'The library changed.');
      }
      return { job: 9 };
    }
    return null;
  });
  await openRestore(app, file('library.json'));
  await until(() => box(2), 'the rows');
  tick(box(1));
  tick(box(2));
  await settled();
  top().querySelector('.dialog-action').click();
  await until(() => !document.querySelector('.restore-changed').hidden, 'said');
  equal(document.querySelector('.restore-changed').textContent.startsWith('Your library changed since this was shown, so nothing was restored.'), true);
  equal(dialogTitle(), 'Restore from library.json', 'still open');
  equal(box(1).checked, true, 'a tick kept');
  equal(box(2).checked || !box(2).disabled, false, 'one that can’t be downloaded now is unticked and can’t be ticked');
  top().querySelector('.dialog-action').click();
  await until(() => api.calls.filter((c) => c.path === '/api/restore').length === 2, 'sent again');
  deepEqual(api.calls.at(-1).body, { confirm: 'c2', download: [1], other: [] });
});

test('models that change while Restore is open read its preview again', async () => {
  testStage();
  let missingNow = [missing(1), missing(2)];
  const { app, api, hear } = appWith((method, path) => (path === '/api/restore/preview' ? preview({ missing: missingNow }) : null));
  await openRestore(app, file('library.json'));
  await until(() => box(2), 'the rows');
  missingNow = [missing(1)];
  hear('models.changed', { ids: [7] });
  await until(() => !box(2), 'read again', 2000);
  equal(api.calls.filter((c) => c.path === '/api/restore/preview').length, 2);
  top().querySelector('.dialog-cancel').click();
});

test('a second Export press waits for the first', async () => {
  let done;
  const { app, api } = appWith((method, path) => (path === '/api/export' ? new Promise((resolve) => (done = resolve)) : null));
  const a = exportLibrary(app);
  const b = exportLibrary(app);
  equal(a, b, 'the same press');
  await settled();
  done(null);
  await a;
  equal(api.calls.filter((c) => c.path === '/api/export').length, 1);
});
