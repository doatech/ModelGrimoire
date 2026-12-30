// Tidy up's dialogs (docs/design.md, "Tidy up", Unidentified): the pages a
// look-up found by a file's name (a 640 list, each its title and address,
// with Open this page, which asks first, and Check this page). A page is
// never taken as a match: Check this page looks the file up there, as
// Identify from a link (ui/identifylink.js) does.

import { h } from '../../core/dom.js';
import { link } from '../../core/format.js';
import { button } from '../../ui/button.js';
import { dialogRow, openDialog } from '../../ui/dialog.js';
import { identifyAt } from '../../ui/identifylink.js';
import { openPage } from '../../ui/openpage.js';

// pagesDialog lists the pages found by a file's name: each its title and
// address, Open this page and Check this page.
export function pagesDialog(app, it, { returnTo } = {}) {
  const pages = it.pages ?? [];
  let close = () => {};
  const rows = pages.map((p) => {
    const check = button('Check this page', { kind: 'pill', small: true, onclick: async () => {
      const why = await identifyAt(app, { id: it.id, name: it.name }, p.url);
      if (why) app.problem(why);
      else close();
    } });
    const open = button('Open this page', { kind: 'ghost', small: true, onclick: (ev) => openPage(app, p.url, { returnTo: ev.currentTarget }) });
    const row = dialogRow({ name: p.title || link(p.url), line: link(p.url) });
    row.append(h('span', { class: 'tidy-page-acts' }, open, check));
    return row;
  });
  const d = openDialog({
    title: `${pages.length === 1 ? 'A page has' : `${pages.length} pages have`} a model with this name`,
    line: `Nothing matched ${it.name}’s contents. Check this page looks the file up there; only a file with the same contents is taken.`,
    body: [h('div', { class: 'tidy-pages' }, ...rows)],
    cancel: 'Close',
    width: 'list',
    returnTo,
  });
  close = d.close;
  return d;
}
