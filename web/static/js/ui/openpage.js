// The app's own ask before the browser opens a page (docs/spec.md, "A
// model's page": an https:// address in a description is a link, opened
// after a confirm that shows the whole address): a 520 dialog with the
// address whole in mono, its host brighter, so the person sees where it
// goes first, in one place.

import { ApiError } from '../core/api.js';
import { h } from '../core/dom.js';
import { openDialog } from './dialog.js';

// hostOf is a page's host, or '' for an address that isn't one.
export const hostOf = (url) => {
  try {
    return new URL(url).host;
  } catch {
    return '';
  }
};

// isPage says whether url is an https:// address with a host and no user
// name, the only kind opened: the rule the app's own route holds.
export const isPage = (url) => {
  try {
    const u = new URL(url);
    return u.protocol === 'https:' && u.hostname !== '' && u.username === '' && u.password === '';
  } catch {
    return false;
  }
};

// shownHost is the host as the address writes it, where the browser reads
// the same: right after "https://", byte for byte. Anything else (upper
// case, punycode for other letters, escapes, a name before an @) reads as
// one host and goes to another, so it has none.
const shownHost = (url) => {
  const host = hostOf(url);
  return host && url.startsWith(`https://${host}`) && /^($|[/?#:])/.test(url.slice(8 + host.length)) ? host : '';
};

// urlParts is url as the confirm shows it: up to its host, its host, and
// the rest; an address whose host isn't written as it is read is all rest.
export function urlParts(url) {
  const host = shownHost(url);
  if (!host) return [h('span', null, url)];
  return [h('span', null, 'https://'), h('span', { class: 'open-page-host' }, host), h('span', null, url.slice(8 + host.length))];
}

// confirmOpen answers whether the person chose to open url. Where the
// address doesn't write its host as the browser reads it, the host it
// really goes to is the dialog's line.
export function confirmOpen({ url, returnTo }) {
  return new Promise((resolve) => {
    let chose = false;
    openDialog({
      title: 'Open this page in your browser?',
      line: shownHost(url) ? undefined : `It goes to ${hostOf(url) || 'an address that isn’t a page'}.`,
      body: [h('p', { class: 'open-page-url' }, ...urlParts(url))],
      action: { label: 'Open in the browser', run: () => (chose = true) },
      onClose: () => resolve(chose),
      returnTo,
    });
  });
}

// pageSite is the host of a model's page on its service, which Open its
// page opens without asking (a model's bar, a row's menu), or '' for an
// address that isn't on the service's own site, which is asked about first.
const SITES = { civitai: ['civitai.com', 'civitai.red'], huggingface: ['huggingface.co'], modelscope: ['modelscope.cn', 'www.modelscope.cn'] };
export function pageSite(m) {
  const page = m.service?.page;
  if (!page) return '';
  try {
    const u = new URL(page);
    return u.protocol === 'https:' && (SITES[m.source] ?? []).includes(u.host) ? u.host : '';
  } catch {
    return '';
  }
}

// openExternal opens url in the person's browser. On Windows the app hands
// it to the system, as its window can't. Elsewhere the page is a browser tab,
// perhaps on another computer than the app (a Linux server reached through a
// tunnel), so it opens the page beside itself: an https:// address alone,
// as the app's own route takes, whatever named it (a record beside a model
// is outside content).
export function openExternal(app, url) {
  if (!(app.stores?.info.get()?.platform ?? 'windows').startsWith('windows')) {
    if (!isPage(url)) return Promise.reject(new ApiError(400, 'invalid', 'Only https:// links can be opened in the browser.'));
    window.open(url, '_blank', 'noopener');
    return Promise.resolve();
  }
  return app.api.send('POST', '/api/app/open-external', { url });
}

// openPage opens url in the person's browser once they say so (ask false:
// a page the app named itself, such as a model's own service page).
export async function openPage(app, url, { returnTo, ask = true } = {}) {
  if (ask && !(await confirmOpen({ url, returnTo }))) return;
  try {
    await openExternal(app, url);
  } catch (err) {
    app.problem(err instanceof ApiError ? err.message : 'The page couldn’t be opened.');
  }
}
