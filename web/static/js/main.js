// Boot (docs/frontend.md, "Boot"): the token from the address, the API
// client, the event stream, the app and its actions, the frame and the
// places. The frame is hidden until the app's state is read; with no library
// folder, first run shows instead.

import { createApi, takeToken } from './core/api.js';
import { connectEvents } from './core/events.js';
import { createApp } from './frame/app.js';
import { watchDrops, watchPaste } from './frame/drop.js';
import { createFrame } from './frame/frame.js';
import { watchKeys } from './frame/keys.js';
import { createMessages } from './frame/messages.js';
import { home, parse } from './frame/routes.js';
import { openSearch } from './frame/search.js';
import { activityPlace } from './places/activity/activity.js';
import { addBox } from './places/add/add.js';
import { downloadsPlace } from './places/downloads/downloads.js';
import { libraryPlace } from './places/library/library.js';
import { modelPlace } from './places/model/model.js';
import { firstRunPlace, settingsPlace } from './places/settings/settings.js';
import { tidyPlace } from './places/tidy/tidy.js';
import { createAnnouncer } from './ui/announce.js';
import { markKeyless } from './ui/focus.js';
import { fadePictures, lean } from './ui/motion.js';
import { showScrolling } from './ui/scrolling.js';
import { keepSelecting } from './ui/selecting.js';
import { initStage, onStage, stageOpen } from './ui/stage.js';
import { createTooltips } from './ui/tooltip.js';

// How long the event stream may be away before the page says so.
const AWAY_SAID = 3000;

async function boot() {
  const token = takeToken();
  if (!token) {
    document.querySelector('.no-token').hidden = false;
    return;
  }
  window.addEventListener('error', (ev) => console.error('The page:', ev.message));
  // The route the address names (a link, or a reload) wins over the one
  // ui-state kept.
  const asked = parse(location.hash);

  const api = createApi(token);
  const app = createApp({ api });
  initStage(document.querySelector('.stage'), document.querySelector('.layers'));
  createTooltips(document);
  keepSelecting();
  showScrolling();
  markKeyless();
  fadePictures();
  lean();

  const root = document.querySelector('.frame');
  const firstRunHost = document.querySelector('.first-run');
  const frame = createFrame(app, { root, firstRunHost });
  const messages = createMessages({
    host: document.querySelector('.messages'),
    say: createAnnouncer(document.querySelector('.live')),
    sayProblem: createAnnouncer(document.querySelector('.live-problem')),
    stageOpen,
    onStage,
    home: () => frame.view?.home?.() ?? null,
  });
  app.setMessages(messages);

  frame.addPlace('library', libraryPlace(app));
  frame.addPlace('model', modelPlace(app));
  frame.addPlace('downloads', downloadsPlace(app));
  frame.addPlace('tidy', tidyPlace(app));
  frame.addPlace('activity', activityPlace(app));
  frame.addPlace('settings', settingsPlace(app));
  frame.addPlace('first-run', firstRunPlace(app));
  const add = addBox(app, frame.floats, { opened: (on) => root.classList.toggle('has-add', on) });

  app.actions.add({ id: 'search.open', title: 'Search', run: () => openSearch(app) });
  watchKeys(frame, { search: () => openSearch(app), add, back: () => app.back(), forward: () => app.forward() });
  watchPaste((text) => app.run('add.open', { text }), { stageOpen });
  // Files or links dropped on the window: the add box takes links and
  // workflows; an export opens Restore (Settings), or says where it is.
  watchDrops(frame.panel, {
    open: async (kind, { text = '', files = [], file = null }) => {
      if (kind === 'links') return app.run('add.open', { text, files });
      if (kind === 'workflow') return app.run('add.workflow', { file });
      if (!(await app.run('settings.restore', { file }))) {
        app.problem('This is an export of a library. Restore it from Settings, under Advanced.', [{ label: 'Show', run: () => app.go('#/settings/advanced') }]);
      }
    },
    refuse: (words) => app.problem(words),
  });

  // Back and Forward step through what was shown.
  window.addEventListener('popstate', (ev) => app.stepped(ev.state, location.hash));

  // The first load: ui-state, then the frame at the route; first run while
  // there is no library folder.
  let started = false;
  // The links handed over while no page listened: the one the app was started
  // with, and those that came while the stream was away (asleep, reconnecting).
  const handedOver = async () => {
    try {
      const { link } = await api.send('POST', '/api/app/launch-link', {});
      if (link) app.run('add.open', { text: link, held: true });
    } catch {
      // None to open.
    }
  };
  app.on('loaded', async () => {
    if (started) return handedOver();
    started = true;
    try {
      app.stores.ui.set(await api.get('/api/ui-state'));
    } catch {
      // The defaults stand.
    }
    const kept = parse(app.stores.ui.get().route);
    const roots = app.stores.roots.get() ?? [];
    frame.start(roots.length ? asked ?? kept ?? home() : parse('#/first-run'));
    const info = app.stores.info.get();
    if (info?.settingsBroken) {
      app.problem('Your settings couldn’t be read, so the defaults are in use. The file was kept beside them.',
        [{ label: 'Show', run: () => app.go('#/settings') }]);
    }
    if (info?.dataFolderShared) {
      app.problem('Other users of this PC can change the folder the app keeps its data in.',
        [{ label: 'Show', run: () => app.go('#/settings/advanced') }]);
    }
    // Once the library folders are known.
    await handedOver();
  });

  // The window got focus: the server may look for new files.
  window.addEventListener('focus', () => {
    api.send('POST', '/api/library/scan', { focus: true }).catch(() => {});
  });

  // The app not answering is said once it has been away a moment (a quick
  // reconnect says nothing), and taken away when it answers again. A token
  // it no longer takes (it was started again) can't be joined: the page
  // says to open it from its window, as with no token.
  let away = null;
  let awayTimer = null;
  const connection = (s) => {
    app.stores.connection.set(s);
    if (s === 'reconnecting' && !away && !awayTimer) {
      awayTimer = setTimeout(() => {
        awayTimer = null;
        away = messages.problem({ text: 'Model Grimoire isn’t responding. Check that it’s still running.' });
      }, AWAY_SAID);
    } else if (s === 'connected' || s === 'unauthorized') {
      clearTimeout(awayTimer);
      awayTimer = null;
      away?.();
      away = null;
    }
    if (s === 'unauthorized') {
      root.hidden = true;
      firstRunHost.hidden = true;
      document.querySelector('.no-token').hidden = false;
    }
  };
  connectEvents({
    token,
    onHello: () => app.reload(),
    onEvent: (ev) => app.event(ev),
    onState: connection,
    onError: (err) => console.error('An event couldn’t be shown:', err),
  });
}

boot();
