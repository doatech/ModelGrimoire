// A Tidy up list that is picked and planned (docs/design.md, "Tidy up";
// docs/design.md, "Tidy up"): Free up space, Missing files, Leftovers.
// The bar with More; the summary of what the list could free; the tab row of reasons,
// Pick the safe ones at its right; the rows grouped by reason in the one
// list, focus and row style (one Tab stop, the focused row, its fix select
// after it); the plan in the right pane, a sheet under 1100. Picking a row
// (its box, a click, Space) gives it its suggested fix; a fix chosen picks
// the row. Under 1100 a plan bar says what is picked and what it frees,
// with Show the plan and Apply the plan. The plan is the server's, asked for a moment after the picks
// change; Apply sends only its confirm, and a plan that changed since it
// was shown isn't applied: it is made again and says what changed.

import { h } from '../../core/dom.js';
import { counted } from '../../core/format.js';
import { debounce, perFrame, throttle } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { route } from '../../frame/routes.js';
import { button, iconButton, setBusy, setDisabled } from '../../ui/button.js';
import { empty } from '../../ui/empty.js';
import { createListFocus } from '../../ui/listfocus.js';
import { openMenu } from '../../ui/menu.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { setFacts } from '../../ui/rows.js';
import { stateMark } from '../../ui/states.js';
import { createSummary } from '../../ui/summary.js';
import { createList } from '../../ui/vlist.js';
import { createGroups } from './groups.js';
import { MAX_PICKS, createPicks, readAll } from './picks.js';
import { createPlanPane } from './plan.js';
import { regainFocus, shownButton } from './regain.js';
import { drawGroupHead, drawLoading, drawPickRow, tipCutNames } from './rows.js';
import { OF_MODELS, barWords, countOf, emptyWords, fixLabel, groupsOf, listLabel, lostWords, menuOrder, planBarWords, planWhy, summaryWords, tabsOf } from './words.js';

const PLAN_MS = 150; // picks made together are planned once
const SHOW_DELAY = 400; // --delay-progress: a read shorter than this says nothing

// The lists that offer Pick the safe ones.
const SAFE = new Set(['space', 'leftovers']);

// mountList draws a planned list into panel for route r. ctx: {counts(),
// readCounts(), crumbs, pics, scanTime(), roots()}. It answers the view.
export function mountList(app, panel, r, ctx) {
  const { api, stores } = app;
  const kind = r.item;
  let tab = r.tab;
  let mounted = true;
  const offs = [];

  // ── The panel ─────────────────────────────────────────────────────
  const more = iconButton('more', 'More', { 'aria-haspopup': 'menu', onclick: () => openMore() });
  const tabs = pillTabs({ label: 'Reasons', tabs: [{ id: '', label: 'All', count: null }], chosen: '', onchange: (id) => app.go(route('tidy', { item: kind, tab: id }), { replace: true }) });
  const safeBtn = button('Pick the safe ones', { kind: 'pill', icon: 'check', class: 'tidy-safe', onclick: () => pickSafe() });
  safeBtn.hidden = !SAFE.has(kind);
  const summary = createSummary();
  const planUi = createPlanPane({ onApply: () => apply(), onCopy: () => copyPlan(), onStop: () => stopApplying() });
  const parts = panelParts({ crumbs: ctx.crumbs(kind), buttons: [more], summary: summary.el, tabs: tabs.el, tools: [safeBtn], pane: planUi.pane.el }, app.go);
  const plan = planUi;
  const scroller = h('div', { class: 'tidy-scroll scrolls', role: 'grid', 'aria-label': listLabel(kind), 'aria-multiselectable': 'true' });
  const none = h('div', { class: 'tidy-none', hidden: true });
  const waiting = h('p', { class: 'tidy-reading', hidden: true }, stateMark('working', 'Reading the list…'));
  parts.list.append(waiting, none, scroller);
  // Under 1100, while rows are picked and the plan is put away: the plan bar,
  // as the selection bar, says what is picked and what the plan does. Its
  // Show the plan is the one way to the plan there: with nothing picked the
  // plan has nothing to show.
  const barSaid = h('span', { class: 'plan-bar-what' });
  const barApply = button('Apply the plan', { kind: 'ghost', class: 'plan-bar-apply', onclick: () => apply() });
  const barShow = button('Show the plan', { kind: 'ghost', class: 'plan-bar-show', onclick: () => plan.pane.sheet.show() });
  const planBar = h('div', { class: 'plan-bar', role: 'toolbar', 'aria-label': 'The plan', hidden: true },
    barSaid,
    h('span', { class: 'plan-bar-line', 'aria-hidden': 'true' }),
    barShow,
    barApply);
  panel.replaceChildren(...parts.parts, planBar);
  panel.classList.add('is-tidy');

  // ── The rows ──────────────────────────────────────────────────────
  const picks = createPicks();
  let menuOn = null; // the item a fix menu is open for
  const groups = createGroups({
    read: (k, reason, offset, limit) => api.read(`/api/tend/${k}?reason=${encodeURIComponent(reason)}&offset=${offset}&limit=${limit}`),
    changed: () => {
      schedule();
      replanLater();
    },
    // A list with no rows read says so in its place, with Try again; rows
    // further down that couldn't be read are read again as they show.
    failed: (err) => (groups.error ? schedule() : app.problem(`The list couldn’t be read. ${err.message}`)),
  });
  // A group head takes --group-h, its 36 with 1 clear over and under it, as the
  // Library's does.
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 38;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (it, i) => (groups.isHead(i) ? headH() - list.rowH : 0),
    make: () => h('div', { role: 'row' }),
    need: (a, b) => groups.need(a, b),
    state: (i, it) => {
      if (!it) return 'loading';
      if (it.head) return { head: it.reason, n: it.count };
      return { picked: picks.has(it.id), fix: picks.fixOf(it), locked: Boolean(applying), pic: it.model ? ctx.pics.url(it.model) : '', roots: ctx.roots().length };
    },
    draw: (el, it, i) => {
      el.setAttribute('aria-rowindex', String(i + 1));
      if (!it) return drawLoading(el);
      if (it.head) return drawGroupHead(el, it);
      drawPickRow(el, it, { picked: picks.has(it.id), fix: picks.fixOf(it), locked: Boolean(applying) }, { roots: ctx.roots(), pics: ctx.pics });
      if (menuOn === it.id) el.classList.add('is-menu');
    },
    // The focused row's own controls follow it in Tab order; set here, not
    // drawn, so a press on a row isn't lost to its redraw.
    placed: (el, i) => {
      focus.placed(el, i);
      for (const b of el.querySelectorAll('[data-act]')) b.tabIndex = el.tabIndex;
    },
  });
  const itemAt = (i) => {
    const it = groups.at(i);
    return it && !it.head ? it : null;
  };
  tipCutNames(scroller);
  const focus = createListFocus(list, scroller, {
    count: () => groups.total,
    isHead: (i) => groups.isHead(i),
    toggle: (i) => pickRow(i),
    open: (i) => pickRow(i),
    extend: (a, b) => pickRange(a, b),
    name: (i) => itemAt(i)?.model?.name || itemAt(i)?.name || '',
  });
  // The row's fix select opens its menu; a press on the box is the list's.
  scroller.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-act="fix"]');
    if (!b) return;
    const row = b.closest('.vlist-slot > *');
    const it = row ? itemAt(row._row) : null;
    if (it) openFix(it, b);
  });

  function pickRow(i) {
    const it = itemAt(i);
    if (!it || applying) return;
    picks.toggle(it);
    picked();
  }

  // pickRange picks the rows from a to b; rows not read are read first, up
  // to what a plan takes. A pick made meanwhile drops it.
  let pickEpoch = 0;
  async function pickRange(a, b) {
    if (applying) return;
    const [lo, hi] = a <= b ? [a, b] : [b, a];
    const want = [];
    let all = true;
    for (let i = lo; i <= hi; i++) {
      if (groups.isHead(i)) continue;
      const it = groups.at(i);
      if (!it) all = false;
      else want.push(it);
    }
    if (all) {
      for (const it of want) if (!picks.has(it.id)) picks.pick(it);
      return picked();
    }
    // Rows not read: each group's part of the range, read whole.
    const epoch = ++pickEpoch;
    const spans = new Map();
    for (let i = lo; i <= hi; i++) {
      const p = groups.placeOf(i);
      if (!p) continue;
      const s = spans.get(p.reason) ?? { from: p.at, to: p.at };
      s.to = p.at;
      spans.set(p.reason, s);
    }
    try {
      const got = [];
      for (const [reason, s] of spans) got.push(...await readAll(api, kind, reason, s.from, s.to));
      if (epoch !== pickEpoch || !mounted) return;
      for (const it of got.slice(0, MAX_PICKS)) if (!picks.has(it.id)) picks.pick(it);
      picked();
    } catch (err) {
      app.problem(`The list couldn’t be read. ${err.message}`);
    }
  }

  // Pick the safe ones reads the list whole and picks every safe item, each
  // with its suggested fix.
  let picking = false;
  async function pickSafe() {
    if (picking || applying) return;
    picking = true;
    setBusy(safeBtn, true);
    const epoch = ++pickEpoch;
    try {
      const items = await readAll(api, kind, tab);
      if (epoch !== pickEpoch || !mounted) return;
      const safe = items.filter((it) => it.safe);
      for (const it of safe) picks.pick(it, it.fixes[0]);
      picked();
      // The rows answer; only nothing picked is said.
      if (!safe.length) app.done('Nothing here is safe to fix without asking.');
    } catch (err) {
      app.problem(`The list couldn’t be read. ${err.message}`);
    } finally {
      picking = false;
      setBusy(safeBtn, false);
    }
  }

  // A fix chosen picks its row.
  // The row keeps its hover fill while its menu is open: set on its
  // element, not drawn, so the select the menu sits under stays in place.
  function openFix(it, b) {
    if (applying) return;
    menuOn = it.id;
    const row = b.closest('.tidy-row');
    row?.classList.add('is-menu');
    b.setAttribute('aria-expanded', 'true');
    const current = picks.has(it.id) ? picks.fix(it.id) : '';
    openMenu([menuOrder(it.fixes).map((f) => ({ label: fixLabel(f), checked: f === current, danger: f === 'delete', run: () => {
      picks.pick(it, f);
      picked();
    } }))], {
      anchor: b,
      list: true,
      label: `Fix for ${it.model?.name || it.name}`,
      current: menuOrder(it.fixes).indexOf(current),
      returnTo: b,
      onClose: () => {
        if (b.isConnected) b.setAttribute('aria-expanded', 'false');
        menuOn = null;
        row?.classList.remove('is-menu');
      },
    });
  }

  // ── The plan ──────────────────────────────────────────────────────
  let planned = null; // the plan shown
  let planState = 'idle';
  let planError = '';
  let updated = '';
  let planAsk = 0;
  let applying = null; // {job, done, total, freed, ids, plan, stopping}
  let applySent = false;

  async function makePlan() {
    if (!mounted) return;
    const mine = ++planAsk;
    if (picks.count === 0) {
      planned = null;
      planState = 'idle';
      return schedule();
    }
    planState = 'making';
    schedule();
    try {
      const p = await api.send('POST', '/api/tend/plan', { items: picks.items(kind) });
      if (mine !== planAsk || !mounted) return;
      // A pick no longer on its list is dropped: the plan names it no more.
      for (const x of p.refused ?? []) if (!x.name) picks.forget(x.id);
      planned = { ...p, refused: (p.refused ?? []).filter((x) => x.name) };
      planState = 'ready';
    } catch (err) {
      if (mine !== planAsk || !mounted) return;
      planned = null;
      planState = 'failed';
      planError = err.message;
    }
    schedule();
  }
  const replan = debounce(makePlan, PLAN_MS);
  // A list that changed may change a plan of it: made again, at most once a
  // second, not while one applies.
  const replanLater = throttle(() => picks.count > 0 && !applying && replan(), 1000);

  function picked() {
    if (!mounted) return;
    pickEpoch++;
    if (applying) return schedule(); // the picks wait for the plan applying
    updated = '';
    if (picks.count === 0) {
      replan.cancel();
      makePlan();
    } else {
      planState = 'making';
      replan();
    }
    list.redraw();
    schedule();
  }

  async function apply() {
    if (applySent || applying || planState !== 'ready' || !planned?.steps.length) return;
    const p = planned;
    applySent = true;
    try {
      const { job } = await api.send('POST', '/api/tend/apply', { confirm: p.confirm });
      applying = { job, done: 0, total: p.steps.length, freed: 0, ids: p.steps.map((s) => s.id), plan: p, stopping: false };
      followJob();
      app.jobEnded(job).then(() => mounted && applying?.job === job && ended());
    } catch (err) {
      if (err.code === 'stale') {
        // Made again from the same picks; its line says what changed.
        replan.cancel();
        await makePlan();
        const lost = lostWords(p, planned);
        updated = lost ? `Updated: ${lost}.` : 'Updated: the library changed since the plan was shown.';
      } else app.problem(`The plan couldn’t be applied. ${err.message}`);
    } finally {
      applySent = false;
      list.redraw();
      schedule();
    }
  }

  // followJob follows the plan's job as its events come: the step in hand,
  // and what the steps before it freed. Its end is app.jobEnded's: the jobs
  // store holds only jobs that wait or run, and the end may be heard before
  // the apply's answer, or by a load.
  function followJob() {
    if (!applying) return;
    const j = stores.jobs.get().find((x) => x.id === applying.job);
    if (j?.progress) {
      applying.done = Math.min(Number(j.progress.done) || 0, applying.total);
      applying.freed = applying.plan.steps.slice(0, applying.done).reduce((n, s) => n + Math.max(0, s.frees), 0);
    }
    schedule();
  }
  function ended() {
    // The picks applied go; one made while it applied stays, for a plan of
    // its own.
    for (const id of applying.ids) picks.forget(id);
    applying = null;
    ctx.readCounts();
    groups.refresh();
    picked();
  }

  async function stopApplying() {
    if (!applying || applying.stopping) return;
    applying.stopping = true;
    schedule();
    try {
      await api.send('POST', `/api/jobs/${applying.job}/stop`, {});
    } catch (err) {
      app.problem(err.message);
    }
  }

  async function copyPlan() {
    if (!planned) return;
    try {
      await navigator.clipboard.writeText(planned.text);
      app.done('Copied the plan.');
    } catch {
      app.problem('The plan couldn’t be copied.');
    }
  }

  // Ignore the picked items now takes them off the list at once, without a
  // plan; one request, and a second press waits for it.
  let keepSent = false;
  async function keepNow() {
    const ids = picks.ids();
    if (keepSent || !ids.length || applying) return;
    keepSent = true;
    try {
      const { kept } = await api.send('POST', `/api/tend/${kind}/keep`, { ids });
      for (const id of ids) picks.forget(id);
      picked();
      app.done(`Took ${counted(kept, 'item')} off the list.`);
    } catch (err) {
      app.problem(err.message);
    } finally {
      await groups.refresh();
      ctx.readCounts();
      keepSent = false;
    }
  }

  function openMore() {
    more.setAttribute('aria-expanded', 'true');
    openMenu([[
      { label: picks.count ? `Ignore the ${counted(picks.count, 'picked item')} now` : 'Ignore the picked items now', disabled: !picks.count || Boolean(applying), why: 'Pick items first', run: () => keepNow() },
    ]], { anchor: more, label: `${listLabel(kind)} menu`, returnTo: more, onClose: () => more.setAttribute('aria-expanded', 'false') });
  }

  // ── Drawing ───────────────────────────────────────────────────────
  let shownSince = performance.now();
  let emptyKey = '';
  const draw = () => {
    if (!mounted) return;
    const counts = ctx.counts();
    const c = countOf(counts ?? [], kind);
    const known = counts !== null;
    // Empty: nothing in the list, or in the reason shown, whose tabs stay
    // to go back to All.
    const isEmpty = known && !groupsOf(c, tab).some((g) => g.count > 0);
    // Rows that couldn't be read: said in words, with Try again.
    const failed = known && !isEmpty && !groups.read && groups.error;
    const shut = isEmpty || Boolean(failed);
    // An empty list's Empty says when the last scan was; the bar says
    // nothing then.
    parts.setWords(known && !shut ? barWords(kind, { scan: ctx.scanTime() }) : '');
    summary.set(known && !shut ? summaryWords(tab ? countOf(counts, kind, tab) : c, tab) : {});
    // One reason, or none: no tabs, as its tab would be All again. The tab
    // row goes, the rows coming up in its place, and Pick the safe ones
    // goes to the bar.
    const shownTabs = known ? tabsOf(c, tab) : [];
    parts.showTabs(shownTabs.length > 0);
    if (shownTabs.length) tabs.update(shownTabs, tab);
    safeBtn.hidden = !SAFE.has(kind) || !known || shut;
    setDisabled(safeBtn, Boolean(applying) || picking, applying ? 'A plan is being applied' : '');
    // Empty: the frame's Empty, and no plan pane.
    none.hidden = !shut;
    const w = failed ? { title: 'The list couldn’t be read', words: failed.message } : isEmpty ? emptyWords(kind, { tab, scan: ctx.scanTime() }) : null;
    const key = w ? `${failed ? 'failed' : 'empty'}|${w.title}|${w.words}` : '';
    if (key !== emptyKey) {
      emptyKey = key;
      const had = none.contains(document.activeElement);
      const acts = failed ? { main: { label: 'Try again', run: () => groups.refresh() } } : {};
      none.replaceChildren(...(w ? [empty({ ...w, ...acts })] : []));
      if (had) none.querySelector('button')?.focus();
    }
    scroller.hidden = shut;
    plan.pane.el.hidden = shut;
    // Messages sit left of the plan while it shows beside the list.
    panel.closest('.frame')?.classList.toggle('has-pane', !shut);
    waiting.hidden = (known && groups.read) || failed ? true : performance.now() - shownSince < SHOW_DELAY;
    plan.update({ state: planState, plan: applying ? applying.plan : planned, error: planError, updated, applying });
    planBar.hidden = shut || (!picks.count && !applying);
    // The bar gives the pane's reason where the plan can't be applied.
    const why = applying ? '' : planWhy(planState, planned, planError);
    setFacts(barSaid, planBarWords(picks.count, applying ? applying.plan : planState === 'ready' ? planned : null, why));
    setDisabled(barApply, Boolean(applying) || planState !== 'ready' || !planned?.steps.length, applying ? 'A plan is being applied' : why || 'The plan is being made');
    scroller.setAttribute('aria-rowcount', String(groups.total));
    list.set(groups);
    regain();
  };
  const schedule = perFrame(draw);
  // What had focus hid (Apply once the plan applies, the list emptied, the
  // tabs as one reason was found): the rows take it, else the empty state's
  // button, else the tab row; an empty list's, else the bar's More. A list
  // still being read waits for its rows.
  const regain = regainFocus(panel, () => {
    if (!scroller.hidden && groups.total) return { focus: () => focus.focus({ scroll: false }) };
    return shownButton(none) ?? shownButton(parts.tabRow) ?? shownButton(parts.tools) ?? (scroller.hidden ? more : null);
  });

  function show(nextTab) {
    tab = nextTab;
    const counts = ctx.counts();
    if (counts) groups.set(kind, groupsOf(countOf(counts, kind), tab));
    shownSince = performance.now();
    setTimeout(schedule, SHOW_DELAY);
    schedule();
  }

  // ── Hearing ───────────────────────────────────────────────────────
  const refreshLater = throttle(() => groups.refresh(), 500);
  offs.push(ctx.onCounts(() => {
    const counts = ctx.counts();
    if (counts) groups.set(kind, groupsOf(countOf(counts, kind), tab));
    schedule();
  }));
  offs.push(app.on('tend.changed', (d) => {
    if (d?.kind !== kind) return;
    refreshLater();
    replanLater();
  }));
  offs.push(stores.jobs.subscribe(() => applying && followJob()));
  offs.push(stores.roots.subscribe(() => list.redraw()));
  offs.push(app.on('loaded', () => groups.refresh()));
  for (const name of ['models.changed', 'models.removed']) {
    offs.push(app.on(name, (d) => {
      if (!OF_MODELS.has(kind)) return;
      replanLater();
      if (d?.ids) groups.modelsChanged(d.ids);
      else refreshLater();
    }));
  }

  show(tab);
  // Coming back: the rows where they were left, focus's row with them.
  const back = ctx.kept?.(`${kind}|${tab}`);
  if (back && groups.total) {
    list.set(groups);
    scroller.scrollTop = back.top;
    focus.set(back.at);
  }

  return {
    update(next) {
      if (next.tab !== tab) {
        picks.clear();
        picked();
        show(next.tab);
      }
    },
    redraw: () => {
      list.redraw();
      schedule();
    },
    unmount() {
      ctx.keep?.(`${kind}|${tab}`, { top: scroller.scrollTop, at: focus.at });
      mounted = false;
      replan.cancel();
      replanLater.cancel();
      refreshLater.cancel();
      for (const off of offs) off();
      groups.destroy();
      list.destroy();
      focus.destroy();
      panel.classList.remove('is-tidy');
      panel.closest('.frame')?.classList.remove('has-pane');
    },
    // Arriving puts focus on the rows, else on the tab row.
    home: () => (groups.total ? { focus: () => focus.focus({ scroll: false }) } : parts.tabRow?.querySelector('[tabindex="0"], button:not([hidden])') ?? null),
    sheet: () => ({ el: plan.pane.el, out: plan.pane.sheet.out, putAway: plan.pane.sheet.putAway, toggle: barShow }),
    keys: {
      // Esc drops the picks.
      escape: () => {
        if (!picks.count || applying) return false;
        picks.clear();
        picked();
        return true;
      },
      // The menu key opens the focused row's fix.
      menu: () => {
        const el = list.el(focus.at);
        const b = el?.querySelector('[data-act="fix"]');
        const it = itemAt(focus.at);
        if (!b || !it || !scroller.contains(document.activeElement)) return false;
        openFix(it, b);
        return true;
      },
    },
    context: () => ({ place: 'tidy', list: kind, picked: picks.count }),
  };
}
