// Settings › About (docs/design.md, "Settings"; spec.md § 12, Self-update):
// the version at --type-heading, its copyright over its licence, Source code and
// Third-party notices (a 640 dialog that only shows); then Updates: Check
// for app updates (a switch), where the app stands in a sentence, the release's notes in a mono well, and
// Install and restart, Release notes on GitHub, Check now; once ready,
// Restart now.

import { h, setText } from '../../core/dom.js';
import { versionWords } from '../../core/format.js';
import { button, setBusy, setDisabled } from '../../ui/button.js';
import { openDialog } from '../../ui/dialog.js';
import { openExternal } from '../../ui/openpage.js';
import { switchRow } from './fields.js';
import { group, row, well } from './rows.js';
import { updateWords } from './words.js';

export const SOURCE = 'https://github.com/doatech/ModelGrimoire';

export function aboutSection(app) {
  const offs = [];
  let status = null; // GET /api/update
  let checking = 0; // the check's job while it runs
  let installing = 0;
  const open = (url, r) => openExternal(app, url).catch((err) => r.say(err.message));

  const version = h('span', { class: 'settings-version' });
  const head = row({ cls: 'settings-about' });
  head.el.querySelector('.settings-row-words').replaceChildren(version,
    h('span', { class: 'settings-row-hint' }, '© 2026 the Model Grimoire authors'), h('span', { class: 'settings-row-hint' }, 'GPL-3.0-or-later. No warranty.'));
  const notices = button('Third-party notices', { kind: 'ghost', small: true, onclick: () => showNotices(app, notices) });
  head.end.append(button('Source code', { kind: 'ghost', small: true, onclick: () => open(SOURCE, head) }), notices);

  const line = row({ name: '', cls: 'settings-update' });
  line.nameEl.classList.add('is-plain');
  const notes = well('settings-notes', 'Release notes');
  const install = button('Install and restart', { kind: 'main', small: true, onclick: () => doInstall() });
  const restart = button('Restart now', { kind: 'main', small: true, onclick: () => doInstall() });
  const page = button('Release notes on GitHub', { kind: 'ghost', small: true, onclick: () => open(status?.available?.page || `${SOURCE}/releases`, line) });
  const check = button('Check now', { small: true, onclick: () => doCheck() });
  line.end.append(page, check, install, restart);
  const daily = switchRow(app, { group: 'background', key: 'checkAppUpdates', name: 'Check for app updates', hint: 'Once a day.' });
  const updates = group('Updates', [daily.row, line]);
  updates.box.append(h('div', { class: 'settings-notes-wrap' }, notes));

  async function doCheck() {
    if (checking) return;
    line.say('');
    try {
      const r = await app.api.send('POST', '/api/update/check', {});
      checking = r.job;
      draw();
      // Its end may be heard before this answer, or by a load.
      app.jobEnded(r.job).then(() => {
        if (checking !== r.job) return;
        checking = 0;
        read();
      });
    } catch (err) {
      line.say(err.message);
    }
  }
  // Install and restart downloads, checks and stages the release, then
  // restarts; once one is staged, the same route only restarts.
  async function doInstall() {
    if (installing) return;
    line.say('');
    try {
      const r = await app.api.send('POST', '/api/update/install', { restart: true });
      installing = r.job;
      draw();
      app.jobEnded(r.job).then(() => {
        if (installing !== r.job) return;
        installing = 0;
        read();
      });
    } catch (err) {
      line.say(err.message);
    }
  }

  function draw() {
    const info = app.stores.info.get();
    setText(version, `Model Grimoire ${versionWords(info?.version ?? '')}`);
    const u = status;
    setText(line.nameEl, checking ? 'Checking for a newer version…' : installing ? 'Downloading the update…' : updateWords(u) || 'Reading where the app stands…');
    const notesText = u?.available?.notes ?? '';
    notes.textContent = notesText;
    notes.parentElement.hidden = !notesText || Boolean(u?.why);
    const can = u && !u.why;
    install.hidden = !can || !u.available || Boolean(u.staged);
    restart.hidden = !can || !u.staged;
    page.hidden = !can || !u.available;
    check.hidden = !can;
    setBusy(check, Boolean(checking));
    setDisabled(check, Boolean(checking), 'Checking now.');
    setBusy(install, Boolean(installing));
    setBusy(restart, Boolean(installing));
  }

  async function read() {
    try {
      status = await app.api.get('/api/update');
    } catch {
      // As last read.
    }
    draw();
  }
  offs.push(app.on('update.changed', (u) => {
    status = u;
    draw();
  }));
  offs.push(app.on('update.available', () => read()));
  offs.push(app.stores.info.subscribe(() => draw()));
  draw();
  return {
    groups: [group('', [head]).el, updates.el],
    read,
    update: () => daily.update(),
    destroy: () => offs.forEach((f) => f()),
  };
}

// showNotices shows the third-party notices in a 640 dialog: a mono well
// that scrolls sideways rather than wrap. It only shows.
async function showNotices(app, opener) {
  const text = well('settings-notices', 'Third-party notices');
  text.textContent = 'Reading…';
  openDialog({ title: 'Third-party notices', line: 'The parts of others that Model Grimoire is built with, and their licences.', body: [text], width: 'list', cancel: 'Close', returnTo: opener });
  try {
    const res = await fetch('/THIRD-PARTY-NOTICES.txt');
    text.textContent = res.ok ? await res.text() : 'The notices couldn’t be read.';
  } catch {
    text.textContent = 'The notices couldn’t be read.';
  }
}
