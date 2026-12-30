// Downloads (docs/design.md, "Downloads"): its sidebar (Queue with its
// count, History and Log; Limits; Sites), and the view its route names: the
// queue (queue.js, with the download's pane), History (history.js) or the
// Log (log.js). The acts on a download (acts.js) are one set for all three.

import { count } from '../../core/format.js';
import { UNFINISHED } from '../../frame/app.js';
import { route } from '../../frame/routes.js';
import { createActs } from './acts.js';
import { historyView } from './history.js';
import { LIMIT_ROWS, limitPopover } from './limits.js';
import { logView } from './log.js';
import { queueView } from './queue.js';
import { LIMITS, createHostSpeeds, createSpeedHold, sitesOf } from './words.js';

const VIEWS = { queue: queueView, history: historyView, log: logView };

export function downloadsPlace(app) {
  const acts = createActs(app);
  const hostSpeeds = createHostSpeeds();
  const steady = createSpeedHold();
  const shown = () => app.stores.route.get().place === 'downloads';
  const tell = () => {
    if (shown()) app.emit('sidebar.changed');
  };

  // The sidebar is drawn again only when what it says changes, not at each
  // progress event: the queue's count, the limits, the sites.
  const waitingNow = () => app.stores.downloads.get().filter((d) => UNFINISHED.has(d.state)).length;
  let counted = waitingNow();
  app.stores.downloads.subscribe(() => {
    hostSpeeds.add(app.stores.downloads.get());
    if (waitingNow() === counted) return;
    counted = waitingNow();
    tell();
  });
  let limitsSaid = '';
  app.stores.settings.subscribe(() => {
    const said = JSON.stringify(limitWords());
    if (said === limitsSaid) return;
    limitsSaid = said;
    tell();
  });

  // The paced sites, as host.changed says them; a pause a site asked for
  // goes at its end, which no event marks.
  const hosts = new Map();
  let pauseTimer = null;
  const heardHosts = () => {
    clearTimeout(pauseTimer);
    const ends = [...hosts.values()].map((x) => new Date(x.waitUntil ?? 0).getTime()).filter((t) => t > Date.now());
    if (ends.length) pauseTimer = setTimeout(heardHosts, Math.min(...ends) - Date.now() + 50);
    tell();
  };
  let hostsAsked = false;
  const readHosts = async () => {
    hostsAsked = true;
    try {
      for (const x of (await app.api.get('/api/hosts')).items ?? []) hosts.set(x.host, x);
      heardHosts();
    } catch {
      // The next host.changed says them.
    }
  };
  app.on('host.changed', (x) => {
    hosts.set(x.host, x);
    heardHosts();
  });
  app.on('loaded', readHosts);

  const limitWords = () => {
    const s = app.stores.settings.get()?.settings?.downloads ?? {};
    return LIMIT_ROWS.map((r) => LIMITS[r.id](s));
  };

  app.actions.add({ id: 'downloads.open', title: 'Open Downloads', icon: 'download', search: true, run: () => app.go('#/downloads') });
  app.actions.add({ id: 'downloads.pause-all', title: 'Pause all downloads', icon: 'pause', search: true,
    when: () => app.stores.downloads.get().some((d) => ['queued', 'downloading', 'waiting'].includes(d.state)), run: () => acts.all('pause-all') });
  app.actions.add({ id: 'downloads.resume-all', title: 'Resume all downloads', icon: 'resume', search: true,
    when: () => app.stores.downloads.get().some((d) => d.state === 'paused'), run: () => acts.all('resume-all') });
  app.actions.add({ id: 'downloads.log', title: 'Show the download log', icon: 'file', search: true, run: () => app.go('#/downloads/log') });

  // A Limits row's popover, its row marked open while it shows; the row
  // drawn again meanwhile is found again by its key.
  const openLimit = (row, el) => {
    const key = el.dataset.key;
    limitPopover(app, row, el, { onClose: () => {
      const now = document.querySelector(`.sidebar [data-key="${CSS.escape(key)}"]`);
      now?.setAttribute('aria-expanded', 'false');
      if (document.activeElement === document.body) now?.focus({ preventScroll: true });
    } });
  };

  function sidebar(r) {
    const waiting = waitingNow();
    const said = limitWords();
    const sites = sitesOf([...hosts.values()]);
    if (!hostsAsked) readHosts();
    const groups = [
      { id: 'downloads.lists', items: [
        { route: route('downloads', { item: 'queue', tab: 'all' }), label: 'Queue', icon: 'queue', count: waiting ? count(waiting) : null },
        { route: route('downloads', { item: 'history' }), label: 'History', icon: 'clock' },
        { route: route('downloads', { item: 'log' }), label: 'Log', icon: 'file' },
      ] },
      { id: 'downloads.limits', label: 'Limits', items: LIMIT_ROWS.map((row, i) => ({ id: row.id, label: row.label, value: said[i], run: (el) => openLimit(row, el) })) },
    ];
    if (sites.length) groups.push({ id: 'downloads.sites', label: 'Sites', items: sites });
    return {
      title: 'Downloads',
      groups,
      current: route('downloads', { item: r.item || 'queue', tab: 'all' }),
    };
  }

  // What the queue and History leave while the page is open: where their
  // list was scrolled to and the download focused in it, given back when
  // they are drawn again.
  const kept = { queue: {}, history: {} };

  function mount(panel, r) {
    let item = r.item || 'queue';
    let view = VIEWS[item](app, panel, r, { acts, hostSpeeds, steady, kept: kept[item] });
    return {
      update(next) {
        const was = item;
        item = next.item || 'queue';
        if (item === was) return view.update(next);
        const had = panel.contains(document.activeElement);
        view.unmount();
        view = VIEWS[item](app, panel, next, { acts, hostSpeeds, steady, kept: kept[item] });
        if (had) view.home()?.focus({ preventScroll: true });
      },
      unmount: () => view.unmount(),
      context: () => ({ place: 'downloads' }),
      home: () => view.home(),
      sheet: () => view.sheet?.() ?? null,
      keys: { menu: (ev) => view.keys?.menu?.(ev) ?? false },
    };
  }
  return { sidebar, mount };
}
