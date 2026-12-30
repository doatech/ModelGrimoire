// First run (docs/design.md, "First run"; the FirstRun and FirstRunScan
// boards; spec.md § 11): shown in place of the frame while there are no
// library folders, a page on --base of three steps, Folders, Accounts and
// Scan (#/first-run, /accounts, /scan). It tells the same library as
// Settings, through the same routes and the same line of saves: installs
// are only found, never changed. Folders lists the installs found, ticked;
// a folder added through the folder dialog becomes a library folder at once
// (the API takes no path), and Next takes off the unticked ones, then adds
// the ticked installs, the first the main one. Skip for now takes off what
// was added here, so first run comes back at the next start.

import { ApiError } from '../../core/api.js';
import { h, setText } from '../../core/dom.js';
import { count, counted } from '../../core/format.js';
import { perFrame, throttle } from '../../core/schedule.js';
import { route } from '../../frame/routes.js';
import { button, setDisabled } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { deal } from '../../ui/motion.js';
import { progress } from '../../ui/progress.js';
import { facts, setFacts } from '../../ui/rows.js';
import { stateShape } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { tag } from '../../ui/tag.js';
import { accountsSection, readAccounts } from './accounts.js';
import { choiceRow, held, switchRow } from './fields.js';
import { LAYOUTS } from './library.js';
import { pickExport } from './restore.js';
import { addButton, group, noneRow, pathLine, row } from './rows.js';
import { sharedNotice } from './sections.js';
import { clashWords, foundWhat, holds, scanFootWords } from './words.js';

const STEPS = [
  { id: 'folders', label: 'Folders' },
  { id: 'accounts', label: 'Accounts' },
  { id: 'scan', label: 'Scan' },
];

const norm = (p) => String(p ?? '').replace(/[\\/]+$/, '').toLowerCase();

// firstRunRows lists Folders' rows: the installs found, then the library
// folders that aren't one (added here), each ticked unless the person
// unticked it, with why it can't be one beside a ticked one before it
// (inside it, or holding it), the first good one ticked the main one.
export function firstRunRows({ installs = [], roots = [], ticked = new Map(), counts = new Map() }) {
  const out = installs.map((i) => {
    const root = roots.find((r) => norm(r.path) === norm(i.path)) ?? null;
    return { key: i.id, install: i, root, path: i.path };
  });
  for (const r of roots) if (!out.some((x) => x.root === r)) out.push({ key: r.id, install: null, root: r, path: r.path });
  const before = [];
  for (const x of out) {
    x.ticked = ticked.get(x.key) ?? true;
    const c = x.root ? counts.get(x.root.id) : null;
    x.models = c ? c.count : x.install?.models ?? 0;
    x.size = c ? c.size : x.install?.size ?? 0;
    x.why = clashWords(x.path, before);
    if (x.ticked && !x.why) before.push(x.path);
  }
  const main = out.find((x) => x.ticked && !x.why);
  for (const x of out) x.main = x === main;
  return out;
}

// scanState says where the scan is for a library folder: reading, done or
// waiting, and the file in hand. job is the scan running or queued (null
// when none); seen is the folders it was heard reading.
export function scanState(root, { job, seen, ended }) {
  const note = job?.state === 'running' ? job.progress?.note ?? '' : '';
  const prefix = `${root.label}/`;
  if (note.toLowerCase().startsWith(prefix.toLowerCase())) {
    const file = note.slice(prefix.length);
    return { state: 'reading', file: root.path.includes('\\') ? file.replaceAll('/', '\\') : file, done: job.progress.done, total: job.progress.total };
  }
  if (ended || seen.has(root.id)) return { state: 'done' };
  return { state: 'waiting' };
}

// firstRunPlace is first run, shown instead of the frame. Its context
// offers only its own actions: a link pasted or dropped meanwhile opens the
// add box, which shows once the Library does.
export function firstRunPlace(app) {
  function mount(host, r) {
    const offs = [];
    let step = r.item || 'folders';
    let installs = null; // GET /api/comfy/installs, null until read
    let counts = new Map(); // root id → {count, size}, from the tree
    const ticked = new Map(); // a row's key → the person's tick
    const refused = new Map(); // a row's key → the server's reason
    let layoutChosen = false;
    let busy = false;
    // The library folders there before first run showed: Skip for now
    // leaves them, taking off only those added here.
    const had = new Set((app.stores.roots.get() ?? []).map((x) => x.id));

    // ── The page ─────────────────────────────────────────────────
    const stepsEl = h('ol', { class: 'first-run-steps', 'aria-label': 'Steps' });
    const noticeEl = h('div', { class: 'first-run-notice' });
    const title = h('h1', { class: 'first-run-title', tabindex: '-1' });
    const line = h('p', { class: 'first-run-line' });
    const body = h('div', { class: 'first-run-groups' });
    const footWords = h('span', { class: 'first-run-foot-words' }); // words, or a line of facts
    const back = button('Back', { kind: 'ghost', class: 'first-run-back', onclick: () => goStep(step === 'scan' ? 'accounts' : 'folders') });
    const skip = button('Skip for now', { kind: 'ghost', class: 'first-run-skip', onclick: () => skipAll() });
    const next = button('Next', { kind: 'main', class: 'first-run-next', onclick: () => onNext() });
    const page = h('main', { class: 'first-run-page', 'aria-labelledby': 'first-run-title' },
      h('div', { class: 'first-run-head' }, h('span', { class: 'first-run-mark', 'aria-hidden': 'true' }, icon('mark')), h('span', { class: 'first-run-name' }, 'Model Grimoire')),
      stepsEl, noticeEl, title, line, body,
      h('div', { class: 'first-run-foot' }, footWords, back, skip, next));
    title.id = 'first-run-title';
    host.replaceChildren(page);
    host.classList.add('scrolls');

    function drawSteps() {
      const at = STEPS.findIndex((s) => s.id === step);
      stepsEl.replaceChildren(...STEPS.map((s, i) => {
        const lead = i < at ? h('span', { class: 'first-run-step-done' }, stateShape('done')) : h('span', { class: 'first-run-step-n' }, String(i + 1));
        const words = [lead, s.label, i < at ? h('span', { class: 'visually-hidden' }, ', done') : null];
        if (i < at) return h('li', null, h('button', { type: 'button', class: 'first-run-step', onclick: () => goStep(s.id) }, ...words));
        return h('li', null, h('span', { class: ['first-run-step', i === at && 'is-current'], 'aria-current': i === at ? 'step' : null }, ...words));
      }));
    }

    // ── Folders ──────────────────────────────────────────────────
    const rowsNow = () => firstRunRows({ installs: installs ?? [], roots: app.stores.roots.get() ?? [], ticked, counts })
      .map((x) => ({ ...x, why: refused.get(x.key) ?? x.why }));
    const firstInstall = () => rowsNow().find((x) => x.ticked && !x.why && x.install)?.install ?? null;
    const made = new Map(); // a row's key → its elements, kept so focus stays
    const addLine = row({ cls: 'settings-row-line' });
    const add = addButton('Add another folder', () => addFolder());
    const found = group('Found on this PC', [], { foot: add });
    // The layout found first is chosen to start: the segment says which.
    const layout = choiceRow(app, { group: 'library', key: 'layout', name: 'Folder layout', hint: '', options: LAYOUTS,
      read: (s) => (layoutChosen ? s?.library?.layout : firstInstall()?.layout ?? s?.library?.layout),
      write: (v) => {
        layoutChosen = true;
        return { layout: v };
      } });
    const bases = switchRow(app, { group: 'library', key: 'baseSubfolders', name: 'A folder for each base model', hint: 'New downloads go into SDXL, Flux, Pony and so on.' });
    const filing = group('Filing new models', [layout.row, bases.row]);
    // Restore from an export, under the groups: the file dialog at once.
    const more = button('Restore from an export…', { kind: 'ghost', class: 'first-run-more', onclick: () => pickExport(app, more) });

    function tickRow(x) {
      if (!made.has(x.key)) {
        const box = tickBox({ label: x.path });
        box.input.dataset.key = x.key;
        const path = pathLine('settings-row-name first-run-path');
        path.set(x.path);
        const what = h('span', { class: 'settings-row-hint first-run-what' });
        const main = tag('Main');
        main.classList.add('first-run-main');
        const r = row({ lead: box.el, end: main });
        r.el.querySelector('.settings-row-words').replaceChildren(path.el, what);
        r.el.classList.add('first-run-tick');
        box.input.setAttribute('aria-describedby', `${r.id}-what`);
        what.id = `${r.id}-what`;
        made.set(x.key, { r, box, what, main });
      }
      const m = made.get(x.key);
      m.box.input.checked = x.ticked;
      m.main.hidden = !x.main;
      // Why it can't be ticked, else what was found there: a tag naming it,
      // then what it holds.
      const found = foundWhat(x);
      m.what.replaceChildren(...(x.why ? [stateShape('needs-you', { size: 12 }), x.why]
        : [...(found ? [tag(found)] : []), facts(holds(x.models, x.size))]));
      m.what.classList.toggle('is-why', Boolean(x.why));
      m.what.classList.toggle('settings-found', !x.why);
      m.r.el.classList.toggle('is-refused', Boolean(x.why));
      return m.r;
    }
    function drawFolders() {
      const rows = rowsNow();
      for (const k of [...made.keys()]) if (!rows.some((x) => x.key === k)) made.delete(k);
      const shown = rows.map(tickRow);
      const none = installs && !rows.length ? [noneRow('No ComfyUI, Forge or A1111 install was found on this PC. Add the folder your models are in.')] : [];
      const reading = !installs && !rows.length ? [noneRow('Looking for installs on this PC…')] : [];
      found.set([...reading, ...none, ...shown, ...(addLine.reason.hidden ? [] : [addLine])]);
      layout.update();
      if (step === 'folders') {
        setFacts(footWords, scanFootWords(rows));
        const ok = rows.some((x) => x.ticked && !x.why);
        const clash = rows.some((x) => x.ticked && x.why);
        setDisabled(next, !ok || clash, clash ? 'Untick the folder that can’t be added first.' : 'Tick a folder, or add one.');
      }
    }
    found.box.addEventListener('change', (ev) => {
      const box = ev.target.closest('input[data-key]');
      if (!box) return;
      ticked.set(box.dataset.key, box.checked);
      refused.delete(box.dataset.key);
      drawFolders();
    });
    // Enter on a box goes on, as a dialog's default button does.
    found.box.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && ev.target.matches('input[data-key]')) {
        ev.preventDefault();
        onNext();
      }
    });

    // addFolder adds a folder through Windows' folder dialog: it is a
    // library folder at once, and joins the rows ticked.
    async function addFolder() {
      addLine.say('');
      try {
        const r = await app.api.send('POST', '/api/roots', { dialog: true });
        if (!r) return;
        app.stores.roots.update((list) => ((list ?? []).some((x) => x.id === r.id) ? list : [...(list ?? []), r]));
        drawFolders();
        made.get(r.id)?.box.input.focus();
        readTree();
      } catch (err) {
        addLine.say(err instanceof ApiError ? err.message : 'The folder couldn’t be added.');
        drawFolders();
      }
    }

    // applyFolders makes the ticked rows library folders and takes off the
    // unticked ones, the unticked first, so a folder inside one goes before
    // that one is added; the first ticked is the main one, and the layout
    // found first is saved unless the person chose one.
    async function applyFolders() {
      let rows = rowsNow();
      for (const x of rows) {
        if (x.ticked || !x.root) continue;
        try {
          await app.api.send('DELETE', `/api/roots/${encodeURIComponent(x.root.id)}`);
        } catch (err) {
          refused.set(x.key, err.message);
        }
      }
      for (const x of rows) {
        if (!x.ticked || x.why || x.root || !x.install) continue;
        try {
          await app.api.send('POST', '/api/roots', { install: x.install.id });
        } catch (err) {
          refused.set(x.key, err.message);
        }
      }
      try {
        app.stores.roots.set((await app.api.get('/api/roots')).items ?? []);
      } catch {
        // roots.changed brings them
      }
      rows = rowsNow();
      drawFolders();
      const failed = rows.find((x) => refused.has(x.key));
      if (failed) {
        made.get(failed.key)?.box.input.focus();
        return false;
      }
      const order = rows.filter((x) => x.ticked && !x.why && x.root).map((x) => x.root);
      for (const [i, root] of order.entries()) {
        const now = (app.stores.roots.get() ?? []).findIndex((y) => y.id === root.id);
        if (now !== i) await app.api.send('PATCH', `/api/roots/${encodeURIComponent(root.id)}`, { position: i }).catch(() => {});
      }
      if (order[0] && !order[0].main) await app.api.send('PATCH', `/api/roots/${encodeURIComponent(order[0].id)}`, { main: true }).catch(() => {});
      const foundFirst = rows.find((x) => x.ticked && x.install)?.install;
      if (foundFirst && !layoutChosen && held(app)?.library?.layout !== foundFirst.layout) await app.saveSettings('library', { layout: foundFirst.layout });
      return order.length > 0;
    }

    // skipAll leaves first run for the next start: the folders added here
    // go again, their files kept.
    async function skipAll() {
      if (busy) return;
      busy = true;
      try {
        const added = (app.stores.roots.get() ?? []).filter((x) => !had.has(x.id));
        for (const r of added) await app.api.send('DELETE', `/api/roots/${encodeURIComponent(r.id)}`);
        app.stores.roots.update((list) => (list ?? []).filter((x) => had.has(x.id)));
        app.go('#/library');
      } catch (err) {
        app.problem(err.message);
      } finally {
        busy = false;
      }
    }

    // ── Accounts ─────────────────────────────────────────────────
    const accounts = accountsSection(app, { firstRun: true });

    // ── Scan ─────────────────────────────────────────────────────
    const scanRows = new Map(); // root id → its row's parts
    const scanGroup = group('Library folders', []);
    // What comes after the scan is the person's choice: looking the models
    // up, which is off until it is switched on (Identify new files).
    const lookUp = switchRow(app, { group: 'background', key: 'identifyNew', name: 'Look up new models on Civitai and Hugging Face', hint: 'Names, versions and pictures. You can change this in Settings › Automatic.' });
    const nextGroup = group('', [lookUp.row]).el;
    const seen = new Set(); // folders the scan was heard reading
    let lastOn = '';
    let ran = false; // a scan was queued or ran since first run showed
    let readAfter = false; // the tree was read after the scan ended
    const scanJob = () => (app.stores.jobs.get() ?? []).find((j) => j.kind === 'scan' && (j.state === 'queued' || j.state === 'running')) ?? null;
    function follow() {
      const job = scanJob();
      if (job) ran = true;
      const note = job?.state === 'running' ? job.progress?.note ?? '' : '';
      const on = (app.stores.roots.get() ?? []).find((x) => note.toLowerCase().startsWith(`${x.label.toLowerCase()}/`));
      if (on && lastOn && lastOn !== on.id) seen.add(lastOn);
      if (on) lastOn = on.id;
      return job;
    }
    function drawScan() {
      const job = follow();
      const roots = app.stores.roots.get() ?? [];
      const ended = ran && !job;
      if (ended && lastOn) seen.add(lastOn);
      let models = 0;
      const rows = roots.map((root) => {
        if (!scanRows.has(root.id)) {
          const path = pathLine('settings-row-name first-run-path');
          const file = h('span', { class: 'settings-row-hint mono first-run-file' });
          const where = h('span', { class: 'first-run-count' });
          const bar = progress({ label: `Reading ${root.label}`, wide: true });
          // Its state's shape leads the row, as the FirstRunScan board draws it.
          const lead = h('span', { class: 'settings-lead first-run-scan-state' });
          const r = row({ lead, end: where, more: bar.el, cls: 'settings-row-wraps first-run-scan' });
          r.el.querySelector('.settings-row-words').replaceChildren(path.el, file);
          scanRows.set(root.id, { r, lead, path, file, where, bar });
        }
        const x = scanRows.get(root.id);
        const c = counts.get(root.id);
        models += c?.count ?? 0;
        const st = scanState(root, { job, seen, ended });
        if (x.r.el.dataset.state !== st.state) x.lead.replaceChildren(stateShape(st.state === 'reading' ? 'working' : st.state));
        x.r.el.dataset.state = st.state;
        x.path.set(root.path);
        // Done's tick says it: the file line goes once a folder is read.
        setText(x.file, st.state === 'reading' ? st.file : st.state === 'done' ? '' : 'Waiting to start');
        x.file.hidden = st.state === 'done';
        x.file.classList.toggle('mono', st.state === 'reading');
        setFacts(x.where, st.state === 'reading' && st.total ? [`${count(st.done)} of ${count(st.total)}`] : st.state === 'done' && c ? holds(c.count, c.size) : []);
        x.bar.el.parentElement.hidden = st.state !== 'reading';
        x.bar.set(st.total ? st.done / st.total : 0);
        return x.r;
      });
      scanGroup.set(rows);
      const finished = ended && readAfter;
      if (step === 'scan') {
        setText(title, finished ? 'Your library is ready' : 'Scanning your models');
        const m = counted(models, 'model');
        setText(line, finished ? `${m} in ${counted(roots.length, 'folder')}. Nothing was moved.` : 'You can open the library now. The scan carries on there.');
        // The line says the count once finished; while reading, the foot.
        setFacts(footWords, finished ? [] : [`${m} so far`]);
      }
      if (ended && !readAfter) readTree().then(() => {
        readAfter = true;
        draw();
      });
    }

    async function readTree() {
      try {
        counts = new Map(((await app.api.get('/api/tree')).items ?? []).map((x) => [x.id, x]));
      } catch {
        // The counts say nothing they can't read.
      }
      draw();
    }
    const treeLater = throttle(readTree, 1000);

    // ── Steps ────────────────────────────────────────────────────
    const WORDS = {
      folders: ['Where are your models?', 'The first scan only reads. Nothing is moved or changed.'],
      accounts: ['Add your API keys and access tokens', 'Some models on Civitai and Hugging Face need one. Each is sent only to its own service.'],
      scan: ['Scanning your models', 'You can open the library now. The scan carries on there.'],
    };
    function drawBody() {
      drawSteps();
      setText(title, WORDS[step][0]);
      setText(line, WORDS[step][1]);
      const shared = step === 'folders' && app.stores.info.get()?.dataFolderShared;
      // Made again only as it comes or goes, so Keep this folder keeps focus.
      if (Boolean(noticeEl.firstChild) !== Boolean(shared)) noticeEl.replaceChildren(...(shared ? [sharedNotice(app)] : []));
      noticeEl.hidden = !shared;
      const parts = step === 'folders' ? [found.el, filing.el, more]
        : step === 'accounts' ? accounts.groups : [scanGroup.el, nextGroup];
      // Put back as they are, the groups would lose the focus in them: the
      // app's info read again on a reconnect draws the body again.
      if (parts.length !== body.children.length || parts.some((el, i) => body.children[i] !== el)) {
        body.replaceChildren(...parts);
        deal([title, line, ...parts]);
      }
      back.hidden = step === 'folders';
      // Skip for now only on Folders: on Accounts, Next goes on just the same.
      skip.hidden = step !== 'folders';
      setText(next, step === 'scan' ? 'Open the library' : 'Next');
      setDisabled(next, false);
      if (step === 'accounts') setFacts(footWords, ['You can add these later in Settings.']);
      draw();
    }
    const draw = perFrame(() => {
      if (step === 'folders') drawFolders();
      if (step === 'scan') drawScan();
      else follow();
    });

    // A key or a press since a step showed: focus is the person's then.
    let touched = false;
    page.addEventListener('keydown', () => (touched = true));
    page.addEventListener('pointerdown', () => (touched = true));

    // goStep shows a step: through the route, so Back and Forward step too.
    const goStep = (id) => app.go(route('first-run', { item: id }));
    async function onNext() {
      if (busy) return;
      if (step === 'scan') {
        app.go('#/library');
        return;
      }
      if (next.getAttribute('aria-disabled') === 'true') return;
      busy = true;
      next.setAttribute('aria-busy', 'true');
      try {
        if (step === 'folders') {
          if (await applyFolders()) {
            ran = ran || Boolean(scanJob());
            goStep('accounts');
          }
        } else goStep('scan');
      } finally {
        busy = false;
        next.removeAttribute('aria-busy');
      }
    }

    // focusStep puts focus where design.md has it: the first box, the first
    // key to paste, Open the library.
    function focusStep() {
      const target = step === 'folders' ? found.box.querySelector('input[data-key]') ?? add : step === 'accounts' ? accounts.first() ?? next : next;
      target?.focus({ preventScroll: true });
    }

    function show(id) {
      // A later step can't be reached before Folders has a library folder.
      step = id !== 'folders' && !(app.stores.roots.get() ?? []).length ? 'folders' : id;
      drawBody();
      host.scrollTop = 0;
      // Its keys' buttons show once their state is read: focus goes to the
      // first to paste then, unless the person moved it meanwhile.
      touched = false;
      if (step === 'accounts') readAccounts(app).then(() => step === 'accounts' && !touched && focusStep());
      if (step === 'scan') {
        readTree();
        readScans();
      }
    }
    // readScans looks for a scan that ended before this page heard of it
    // (the jobs store holds those running): one there means the scan ran.
    async function readScans() {
      try {
        if (((await app.api.get('/api/jobs?limit=200')).items ?? []).some((j) => j.kind === 'scan')) ran = true;
      } catch {
        // job.done tells it
      }
      draw();
    }

    offs.push(app.stores.roots.subscribe(() => {
      draw();
      treeLater();
    }));
    offs.push(app.stores.jobs.subscribe(() => draw()));
    // A scan may end before Scan shows: heard from the start.
    offs.push(app.on('job.done', (j) => {
      if (j.kind !== 'scan') return;
      ran = true;
      readAfter = false;
      draw();
    }));
    for (const name of ['library.changed', 'models.changed']) offs.push(app.on(name, () => treeLater()));
    offs.push(app.stores.settings.subscribe(() => {
      layout.update();
      bases.update();
      lookUp.update();
      accounts.update();
    }));
    // The notice answered goes: focus goes on to the step's first control.
    offs.push(app.stores.info.subscribe(() => {
      const had = noticeEl.contains(document.activeElement);
      drawBody();
      if (had && !noticeEl.contains(document.activeElement)) focusStep();
    }));

    show(step);
    (async () => {
      try {
        installs = (await app.api.get('/api/comfy/installs')).items ?? [];
      } catch (err) {
        installs = [];
        addLine.say(err.message);
      }
      const was = document.activeElement;
      drawFolders();
      // Focus moves to the first box once the installs are read, unless the
      // person moved it meanwhile.
      if (step === 'folders' && (was === add || was === document.body || !was || !host.contains(was))) focusStep();
    })();

    return {
      update(nextRoute) {
        show(nextRoute.item || 'folders');
        focusStep();
      },
      unmount() {
        offs.forEach((f) => f());
        accounts.destroy();
      },
      context: () => ({ place: 'first-run', only: ['search.open', 'add.open', 'add.workflow', 'settings.restore'] }),
      home: () => {
        const t = step === 'folders' ? found.box.querySelector('input[data-key]') ?? add : step === 'accounts' ? accounts.first() ?? next : next;
        return t;
      },
    };
  }
  return { sidebar: () => null, mount };
}
