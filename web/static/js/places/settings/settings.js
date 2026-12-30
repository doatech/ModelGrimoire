// Settings (docs/design.md, "Settings"; spec.md § 11): the sidebar lists the
// sections under Find a setting (find.js), and Settings opens on Library;
// the bar is the breadcrumb ("Settings › Library"); a section is a page 40
// in and 40 down, at most 680 wide, its title, then its groups. Every
// change saves at once (fields.js). First run (firstrun.js) is this place's
// too, and Restore (restore.js), which an export dropped on the window
// opens.

import { h } from '../../core/dom.js';
import { perFrame } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { route } from '../../frame/routes.js';
import { focusables } from '../../ui/focus.js';
import { deal } from '../../ui/motion.js';
import { notice } from '../../ui/notice.js';
import { aboutSection } from './about.js';
import { accountsSection } from './accounts.js';
import { entriesOf, findBox } from './find.js';
import { librarySection } from './library.js';
import { exportLibrary, openRestore, pickExport } from './restore.js';
import { settingsPage } from './rows.js';
import { advancedSection, automaticSection, downloadsSection, filesSection, picturesSection } from './sections.js';
import { SECTIONS, sectionOf } from './words.js';

export { SECTIONS };
export { firstRunPlace } from './firstrun.js';

const BUILD = {
  library: librarySection,
  downloads: downloadsSection,
  files: filesSection,
  pictures: picturesSection,
  accounts: accountsSection,
  automatic: automaticSection,
  advanced: advancedSection,
  about: aboutSection,
};

export function settingsPlace(app) {
  app.actions.add({ id: 'settings.open', title: 'Open Settings', icon: 'gear', search: true, run: () => app.go('#/settings') });
  app.actions.add({ id: 'settings.export', title: 'Export the library…', icon: 'download', search: true, run: () => exportLibrary(app) });
  // settings.restore opens Restore: with {file}, an export dropped on the
  // window; else the browser's file dialog asks for one.
  app.actions.add({ id: 'settings.restore', title: 'Restore from an export…', icon: 'retry', search: true,
    run: (ctx) => (ctx?.file ? openRestore(app, ctx.file) : pickExport(app, document.activeElement)) });

  // Find a setting reads every section as it is drawn: the one shown from
  // the page, the others built from their own code and taken down again,
  // without their reads, so what shows only once its section has read
  // something (ComfyUI, the remembered and hidden folders, Refresh from
  // civitai.red) is found while that section is open.
  let shown = null; // the section the panel shows: {id, body, reveal(key)}
  const built = (id, cache) => {
    if (!cache.has(id)) {
      const part = BUILD[id](app);
      cache.set(id, entriesOf(h('div', {}, ...part.groups)));
      part.destroy?.();
    }
    return cache.get(id);
  };
  const find = findBox(app, {
    index: (cache) => SECTIONS.map((s) => ({ section: s, entries: s.id === shown?.id ? entriesOf(shown.body) : built(s.id, cache) })),
    choose: (section, entry) => {
      app.go(route('settings', { item: section.id }));
      if (shown?.id === section.id) shown.reveal(entry.key);
    },
  });

  // While something is typed in Find a setting, what matches takes the
  // sections' place.
  const sidebar = () => ({
    title: 'Settings',
    current: route('settings', { item: app.stores.route.get().item }),
    top: find.field,
    groups: find.finding()
      ? [{ id: 'settings.found', el: find.list }]
      : [{ id: 'settings.sections', items: SECTIONS.map((s) => ({ route: route('settings', { item: s.id }), label: s.label, icon: s.icon })) }],
  });

  function mount(panel, r) {
    let section = null;
    let page = null;
    let shownId = '';
    let marked = null; // the row or box Find a setting marked last
    const offs = [];
    const scroller = h('div', { class: 'settings scrolls' });

    // The page's notices: settings that couldn't be read head every section
    // (spec § 11), then the section's own. Answered, one goes and focus goes
    // to the section's first control.
    const drawNotice = () => {
      if (!page) return;
      const had = page.notice.contains(document.activeElement);
      const ns = [brokenNotice(app), section?.notice?.() ?? null].filter(Boolean);
      page.notice.replaceChildren(...ns);
      page.notice.hidden = !ns.length;
      if (had) home()?.focus({ preventScroll: true });
    };
    const update = perFrame(() => section?.update?.());

    function show(now) {
      const s = sectionOf(now.item);
      if (s.id === shownId) return;
      shownId = s.id;
      section?.destroy?.();
      const parts = panelParts({ crumbs: [{ label: 'Settings', route: route('settings', { item: SECTIONS[0].id }), icon: 'gear' }, { label: s.label }] }, app.go);
      page = settingsPage({ title: s.label });
      section = BUILD[s.id](app);
      page.body.replaceChildren(...section.groups);
      drawNotice();
      scroller.replaceChildren(page.el);
      scroller.scrollTop = 0;
      parts.list.append(scroller);
      panel.replaceChildren(...parts.parts);
      deal(section.groups);
      shown = { id: s.id, body: page.body, reveal };
      section.read?.();
    }

    // reveal brings what Find a setting chose into view: its row, or its
    // box, scrolled to, focus on the row's control (else its box's first,
    // else the section's first), and the row or box marked for a moment.
    function reveal(key) {
      const found = entriesOf(page.body).find((e) => e.key === key);
      if (!found) return home()?.focus({ preventScroll: true });
      const box = found.kind === 'box' ? found.el.querySelector('.settings-box') : found.el.closest('.settings-box');
      found.el.scrollIntoView({ block: 'nearest' });
      (focusables(found.el)[0] ?? focusables(box ?? page.body)[0] ?? home())?.focus({ preventScroll: true });
      const mark = found.kind === 'box' ? box : found.el;
      marked?.classList.remove('is-found');
      // Taken off and laid out first, a row found again is marked again.
      mark.classList.remove('is-found');
      void mark.offsetWidth;
      mark.classList.add('is-found');
      marked = mark;
    }

    offs.push(app.stores.settings.subscribe(() => update()));
    offs.push(app.stores.info.subscribe(() => drawNotice()));
    // After a reconnect what the section shows is read again.
    offs.push(app.on('loaded', () => section?.read?.()));
    show(r);
    return {
      update(next) {
        const had = panel.contains(document.activeElement);
        show(next);
        if (had) home()?.focus({ preventScroll: true });
      },
      unmount() {
        section?.destroy?.();
        offs.forEach((f) => f());
        shown = null;
        // Settings comes back with its sections, as a place's sidebar does.
        find.clear();
      },
      context: () => ({ place: 'settings' }),
      home,
    };

    // home is the section's first control.
    function home() {
      return focusables(scroller)[0] ?? null;
    }
  }
  return { sidebar, mount };
}

// brokenNotice says the settings file couldn't be read, while it is so.
const brokenNotice = (app) => (app.stores.info.get()?.settingsBroken
  ? notice({ state: 'needs-you', lead: 'Your settings couldn’t be read, so the defaults are in use.', rest: 'The file was kept as settings.json.broken.' })
  : null);
