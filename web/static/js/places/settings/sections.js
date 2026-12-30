// Settings' sections but Library, Accounts and About (docs/design.md,
// "Settings"; spec.md § 11): each built from the same groups and rows, its
// controls bound to the settings held. A section answers {groups, notice,
// update, read, destroy}: update draws its controls from the settings held,
// read reads what it shows that isn't a setting.

import { h, setText } from '../../core/dom.js';
import { throttle } from '../../core/schedule.js';
import { timeOfDay } from '../../core/format.js';
import { button } from '../../ui/button.js';
import { field } from '../../ui/field.js';
import { notice } from '../../ui/notice.js';
import { segmented } from '../../ui/segmented.js';
import { toggle } from '../../ui/switch.js';
import { chooseFolder, choiceRow, held, hoursRow, numberRow, saveRow, switchRow } from './fields.js';
import { exportLibrary, pickExport } from './restore.js';
import { addButton, group, noneRow, row, well } from './rows.js';
import { RULES, ruleFigure, ruleOn } from './words.js';

// ── Downloads ──────────────────────────────────────────────────────
export function downloadsSection(app) {
  const atOnce = numberRow(app, { group: 'downloads', key: 'filesAtOnce', name: 'Downloads at once' });
  const conns = numberRow(app, { group: 'downloads', key: 'connections', name: 'Connections for each file', hint: 'At most 2 on a hard disk.' });
  const speed = numberRow(app, { group: 'downloads', key: 'speedLimit', name: 'Speed limit', unit: 'MB/s', placeholder: 'No limit' });
  const slow = numberRow(app, { group: 'downloads', key: 'slowFloor', name: 'Restart connections slower than', hint: '0 never restarts one.', unit: 'KB/s' });
  const hours = hoursRow(app);
  const startNow = switchRow(app, { group: 'downloads', key: 'startAtOnce', name: 'Start right away', hint: '' });
  const joins = choiceRow(app, { group: 'downloads', key: 'queueTop', name: 'New downloads go',
    options: [{ value: 'end', label: 'To the end' }, { value: 'start', label: 'To the front' }],
    read: (s) => (s?.downloads?.queueTop ? 'start' : 'end'), write: (v) => ({ queueTop: v === 'start' }) });
  const retry = switchRow(app, { group: 'downloads', key: 'autoRetry', name: 'Try again by itself', hint: 'After a dropped connection or a busy server.' });
  const check = switchRow(app, { group: 'downloads', key: 'checkHashes', name: 'Check each file once it has downloaded', hint: 'Against the hash its site lists. A file that doesn’t match is set aside, never used.' });
  const metered = switchRow(app, { group: 'downloads', key: 'pauseMetered', name: 'Pause on a metered network', hint: 'Downloads wait while Windows marks the connection as metered.' });
  const notify = switchRow(app, { group: 'downloads', key: 'notify', name: 'Tell me when a download finishes or fails', hint: 'A Windows notification, when the window isn’t in front.' });
  const copied = switchRow(app, { group: 'downloads', key: 'offerCopied', name: 'Offer a link I copy', hint: 'A Civitai, Hugging Face or ModelScope link copied while the window was at the back.' });

  // The drive's type, for each drive a library folder is on (not drawn).
  const KINDS = [{ value: 'auto', label: 'Automatic' }, { value: 'ssd', label: 'SSD' }, { value: 'hdd', label: 'Hard disk' }];
  const driveRows = new Map();
  const drives = group('Drives', []);
  function drawDrives() {
    const letters = [...new Set((app.stores.space.get() ?? []).map((s) => s.drive).filter(Boolean))].sort();
    const rows = letters.map((d) => {
      if (!driveRows.has(d)) {
        const read = (s) => s?.downloads?.diskKinds?.[d] ?? 'auto';
        driveRows.set(d, choiceRow(app, { group: 'downloads', key: 'diskKinds', name: `Drive ${d}`, options: KINDS, read,
          write: (v) => (s) => {
            const kinds = { ...(s.downloads.diskKinds ?? {}) };
            if (v !== 'auto') kinds[d] = v;
            else delete kinds[d];
            return { diskKinds: kinds };
          } }));
      }
      return driveRows.get(d).row;
    });
    drives.el.hidden = rows.length === 0;
    drives.set(rows);
  }
  const offs = [app.stores.space.subscribe(drawDrives)];
  drawDrives();

  // Start right away says how many run at once.
  const drawStart = () => startNow.row.hint(`A new download starts as soon as fewer than ${held(app)?.downloads?.filesAtOnce ?? 2} are running.`);
  drawStart();
  const all = [atOnce, conns, speed, hours, startNow, joins, retry, check, metered, notify, copied, slow, ...driveRows.values()];
  return {
    groups: [
      group('Speed', [atOnce.row, conns.row, speed.row, slow.row, hours.row]).el,
      group('Queue', [startNow.row, joins.row, retry.row, check.row, metered.row, notify.row, copied.row]).el,
      drives.el,
    ],
    update() {
      for (const c of all) c.update();
      for (const c of driveRows.values()) c.update();
      drawStart();
    },
    destroy: () => offs.forEach((f) => f()),
  };
}

// ── Files beside models ────────────────────────────────────────────
export function filesSection(app) {
  const record = switchRow(app, { group: 'sidecars', key: 'records', name: 'Record file (.json)', hint: 'What the app knows of the model, for you and other tools.' });
  // Where records go: beside the model, or in one folder chosen in the
  // folder dialog; choosing In one folder asks for the folder at once.
  const where = row({ name: 'Where records go', hint: '' });
  const path = h('span', { class: 'settings-path mono selectable' });
  const change = button('Choose', { small: true, 'aria-label': 'Choose the records folder', onclick: () => chooseFolder(app, where, 'sidecars.recordsFolder') });
  const pathLine = h('div', { class: 'settings-path-line' }, path, change);
  where.el.insertBefore(h('div', { class: 'settings-row-more' }, pathLine), where.reason);
  const seg = segmented({ label: 'Where records go', value: 'beside',
    options: [{ value: 'beside', label: 'Beside the model' }, { value: 'folder', label: 'In one folder' }],
    onchange: async (v) => {
      if (v === 'folder') {
        if (!(await chooseFolder(app, where, 'sidecars.recordsFolder'))) drawWhere();
        return;
      }
      await saveRow(app, where, 'sidecars', { recordsFolder: '' }, { mine: 'Beside the model' });
      drawWhere();
    } });
  where.end.append(seg.el);
  where.el.classList.add('settings-row-wraps');
  function drawWhere() {
    const folder = held(app)?.sidecars?.recordsFolder ?? '';
    seg.set(folder ? 'folder' : 'beside');
    setText(path, folder);
    pathLine.parentElement.hidden = !folder;
    where.hint(folder ? 'Each library folder’s records in a folder of its own name there.' : '');
  }
  const info = switchRow(app, { group: 'sidecars', key: 'civitaiInfo', name: 'Civitai info and preview', hint: 'As other tools read them.',
    read: (s) => Boolean(s?.sidecars?.civitaiInfo && s?.sidecars?.preview), write: (on) => ({ civitaiInfo: on, preview: on }) });
  const triggers = switchRow(app, { group: 'sidecars', key: 'triggerText', name: 'Trigger words as a text file', hint: 'A .txt beside each model with its trigger words.' });
  const moves = switchRow(app, { group: 'library', key: 'moveSidecars', name: 'Files beside a model move with it', hint: 'When you move or rename it.' });
  drawWhere();
  return {
    // One box, as the section's title names it all.
    groups: [group('', [record.row, where, info.row, triggers.row, moves.row]).el],
    update() {
      for (const c of [record, info, triggers, moves]) c.update();
      drawWhere();
    },
  };
}

// ── Pictures ───────────────────────────────────────────────────────
export function picturesSection(app) {
  const fetch = switchRow(app, { group: 'pictures', key: 'fetchSamples', name: 'Download pictures', hint: 'The pictures a model’s page shows, kept for the library.' });
  const cover = switchRow(app, { group: 'pictures', key: 'coverAdult', name: 'Cover adult pictures', hint: 'Until you click one.' });
  const addLine = row({ cls: 'settings-row-line' });
  const add = addButton('Add an output folder', async () => {
    addLine.say('');
    await chooseFolder(app, addLine, 'pictures.outputFolders');
    draw();
  });
  const yours = group('Your pictures', [], { hint: 'Pictures you make in these folders show on the models that made them.', foot: add });
  const rows = new Map();
  function draw() {
    const list = held(app)?.pictures?.outputFolders ?? [];
    for (const p of [...rows.keys()]) if (!list.includes(p)) rows.delete(p);
    const shown = list.map((p) => {
      if (!rows.has(p)) {
        const remove = button('Remove', { kind: 'ghost', small: true, 'aria-label': `Remove ${p}`, onclick: () => removeFolder(p) });
        rows.set(p, { r: row({ name: p, mono: true, end: remove, cls: 'settings-row-short' }), remove });
      }
      return rows.get(p).r;
    });
    yours.set([...(shown.length ? shown : [noneRow('None yet. Add the folder ComfyUI saves its pictures in, such as ComfyUI\\output.')]), ...(addLine.reason.hidden ? [] : [addLine])]);
  }
  async function removeFolder(p) {
    const list = held(app)?.pictures?.outputFolders ?? [];
    const at = list.indexOf(p);
    const x = rows.get(p);
    // Built in the save's turn from the settings held then.
    await saveRow(app, x.r, 'pictures', (s) => ({ outputFolders: (s.pictures.outputFolders ?? []).filter((q) => q !== p) }), { mine: 'this' });
    draw();
    if (!x.r.el.isConnected) {
      const now = held(app)?.pictures?.outputFolders ?? [];
      (rows.get(now[Math.min(at, now.length - 1)])?.remove ?? add).focus();
    }
  }
  draw();
  return {
    groups: [group('From the services', [fetch.row, cover.row]).el, yours.el],
    update() {
      fetch.update();
      cover.update();
      draw();
    },
  };
}

// ── Automatic ──────────────────────────────────────────────────────
// The rules, as Tidy up's sidebar has them, each a switch with what it does
// in a few words, and beside it, as a muted figure, what it did or would do
// now; Remove old leftovers with "older than [30] days" beside it while on.
export function automaticSection(app) {
  const offs = [];
  let rules = []; // GET /api/tend/rules' rules
  const bg = () => held(app)?.background;
  const rows = RULES.map((rule) => {
    const sw = toggle({ label: rule.label });
    const figure = h('span', { class: 'settings-holds settings-figure' });
    const r = row({ name: rule.label, hint: rule.hint, end: [figure, sw.el] });
    // The switch reads its figure too, before the hint.
    r.describe(sw.input);
    figure.id = `${r.id}-figure`;
    sw.input.setAttribute('aria-describedby', `${figure.id} ${sw.input.getAttribute('aria-describedby')}`);
    sw.input.removeAttribute('aria-label');
    sw.input.addEventListener('change', async () => {
      const on = sw.input.checked;
      const days = bg()?.leftoverDays;
      const change = rule.key === 'leftoverDays' ? { leftoverDays: on ? (days > 0 ? days : 30) : 0 } : { [rule.key]: on };
      await saveRow(app, r, 'background', change, { mine: 'this', value: (s) => ruleOn(s?.background, rule.key), words: (v) => (v ? 'on' : 'off') });
      draw();
    });
    return { rule, r, sw, figure };
  });
  // Older than [30] days, while Remove old leftovers is on.
  const leftovers = rows.find((x) => x.rule.key === 'leftoverDays');
  const days = field({ label: 'Days', check: (t) => (/^\d+$/.test(t.trim()) && Number(t) >= 1 && Number(t) <= 365 ? '' : 'Use a whole number of days from 1 to 365.'),
    onchange: (t) => saveRow(app, leftovers.r, 'background', { leftoverDays: Number(t) }, { mine: `${t.trim()} days`, typed: true, value: (s) => s?.background?.leftoverDays, words: (v) => `${v} days` }) });
  days.input.classList.add('settings-number', 'settings-most');
  days.input.inputMode = 'numeric';
  const own = days.el.querySelector('.field-reason');
  own.classList.add('settings-reason');
  leftovers.r.el.insertBefore(own, leftovers.r.reason);
  const daysWords = h('span', { class: 'settings-days' }, 'older than', days.input, 'days');
  leftovers.r.end.prepend(daysWords);

  function draw() {
    const b = bg();
    for (const x of rows) {
      const on = ruleOn(b, x.rule.key);
      x.sw.input.checked = on;
      const got = rules.find((y) => y.rule === x.rule.rule);
      const would = x.rule.rule === 'updates' ? checkable : x.rule.key === 'identifyNew' ? unchecked : got?.would ?? null;
      setText(x.figure, ruleFigure(x.rule, { on, ran: got?.ran ?? null, would }));
    }
    daysWords.hidden = !ruleOn(b, 'leftoverDays');
    if (document.activeElement !== days.input) days.value = String(b?.leftoverDays || 30);
  }
  // Check models for new versions would check the models an update check can ask
  // about (GET /api/tend's checkable); Identify new files counts the files
  // not looked up yet.
  let checkable = null;
  let unchecked = null;
  let asked = 0;
  async function read() {
    const mine = ++asked;
    const [r, t] = await Promise.allSettled([app.api.get('/api/tend/rules'), app.api.get('/api/tend')]);
    if (mine !== asked) return;
    if (r.status === 'fulfilled') rules = r.value.rules ?? [];
    if (t.status === 'fulfilled') {
      const kinds = t.value.kinds ?? [];
      checkable = kinds.find((k) => k.kind === 'updates')?.checkable ?? 0;
      unchecked = kinds.find((k) => k.kind === 'unidentified')?.reasons?.find((x) => x.reason === 'unchecked')?.count ?? 0;
    }
    draw();
  }
  const later = throttle(read, 1000);
  for (const name of ['tend.rules', 'tend.changed', 'models.changed', 'models.removed', 'loaded']) offs.push(app.on(name, () => later()));
  draw();
  return {
    groups: [group('', rows.map((x) => x.r), { hint: '' }).el],
    update: () => {
      draw();
      later();
    },
    read,
    destroy: () => offs.forEach((f) => f()),
  };
}

// ── Advanced ───────────────────────────────────────────────────────
export function advancedSection(app) {
  const offs = [];
  const info = () => app.stores.info.get();
  // The data folder: where it is, in mono, with Show in folder.
  const reveal = (folder, r) => app.api.send('POST', '/api/app/reveal', { folder }).catch((err) => r.say(err.message));
  const dataRow = row({ name: 'Data folder', end: button('Show in folder', { small: true, onclick: () => reveal('data', dataRow) }) });
  dataRow.hintEl.classList.add('mono', 'selectable');
  // Export and Restore, one row: what an export holds, the two ways.
  const libraryRow = row({ name: 'Notes, marks and collections', hint: 'Saved to one file, without paths on this PC.' });
  const exportBtn = button('Export…', { small: true, onclick: () => exportLibrary(app, libraryRow) });
  const restoreBtn = button('Restore…', { small: true, class: 'settings-restore', onclick: () => pickExport(app, restoreBtn) });
  libraryRow.end.append(exportBtn, restoreBtn);

  // The app's log: its last lines in a mono well, Show the log file and
  // Copy at the right over it.
  const logWell = well('settings-log', 'The app’s log');
  const copied = h('span', { class: 'settings-copied', role: 'status' });
  const copy = button('Copy', { small: true, onclick: async () => {
    try {
      await navigator.clipboard.writeText(logText());
      setText(copied, 'Copied');
    } catch {
      setText(copied, 'It couldn’t be copied.');
    }
  } });
  const logRow = row({ cls: 'settings-row-short' });
  const showLog = button('Show the log file', { kind: 'ghost', small: true, onclick: () => reveal('logs', logRow) });
  logRow.end.append(copied, showLog, copy);
  const logBox = group('Log', [logRow]);
  logBox.box.append(h('div', { class: 'settings-log-wrap' }, logWell));
  const SHOWN = 500;
  const logText = () => app.log.lines().map(lineWords).join('\n');
  const drawLog = throttle(() => {
    const atEnd = logWell.scrollHeight - logWell.scrollTop - logWell.clientHeight < 4;
    const lines = app.log.lines();
    logWell.textContent = lines.slice(-SHOWN).map(lineWords).join('\n') || 'Nothing logged yet.';
    if (atEnd) logWell.scrollTop = logWell.scrollHeight;
  }, 250);
  offs.push(app.log.subscribe(() => drawLog()));

  // An assistant: what it can do, then what its settings take to start the
  // mcp command on this data folder, with Copy.
  const mcpWell = well('settings-mcp', 'An assistant’s settings');
  const mcpCopied = h('span', { class: 'settings-copied', role: 'status' });
  const mcpCopy = button('Copy', { small: true, onclick: async () => {
    try {
      await navigator.clipboard.writeText(mcpWell.textContent);
      setText(mcpCopied, 'Copied');
    } catch {
      setText(mcpCopied, 'It couldn’t be copied.');
    }
  } });
  const mcpRow = row({ name: 'Connect an assistant', hint: 'An assistant app that takes MCP servers can search the library, check workflows and propose downloads, which wait in Add for you. Add this to its MCP servers:', end: [mcpCopied, mcpCopy] });
  const mcpBox = group('Assistants', [mcpRow]);
  mcpBox.box.append(h('div', { class: 'settings-log-wrap' }, mcpWell));

  const draw = () => {
    dataRow.hint(info()?.dataFolder ?? '');
    mcpWell.textContent = mcpSettings(info());
  };
  offs.push(app.stores.info.subscribe(() => draw()));
  draw();
  return {
    groups: [group('', [dataRow, libraryRow]).el, mcpBox.el, logBox.el],
    // A data folder others can change says so, with Keep this folder.
    notice: () => (info()?.dataFolderShared ? sharedNotice(app) : null),
    read() {
      app.log.read().then(() => {
        drawLog();
        requestAnimationFrame(() => (logWell.scrollTop = logWell.scrollHeight));
      });
      drawLog();
    },
    update: () => {},
    destroy: () => offs.forEach((f) => f()),
  };
}

// mcpSettings is the entry an assistant's MCP servers take to start the mcp
// command on this app's data folder (spec § 12 "Assistants").
export const mcpSettings = (info) => JSON.stringify({ mcpServers: { modelgrimoire: { command: info?.exe || 'ModelGrimoire.exe', args: ['mcp', '-data', info?.dataFolder ?? ''] } } }, null, 2);

// lineWords is a log line as the well shows it.
const lineWords = (e) => {
  const attrs = e.attrs && Object.keys(e.attrs).length ? ` ${Object.entries(e.attrs).map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' ')}` : '';
  return `${timeOfDay(e.time)} ${String(e.level ?? '').toUpperCase().padEnd(5)} ${e.component ? `${e.component}: ` : ''}${e.message}${attrs}`;
};

// sharedNotice is the notice of a data folder other users can change,
// with Keep this folder; Settings › Advanced and first run's Folders step.
export function sharedNotice(app) {
  return notice({ state: 'needs-you', lead: 'Other users of this PC can change the folder the app keeps its data in.', rest: 'A folder in your own user profile is private to you.',
    actions: [{ label: 'Keep this folder', kind: 'pill', run: async () => {
      try {
        await app.api.send('POST', '/api/app/keep-data-folder', {});
        app.stores.info.set({ ...app.stores.info.get(), dataFolderShared: false });
      } catch (err) {
        app.problem(err.message);
      }
    } }] });
}
