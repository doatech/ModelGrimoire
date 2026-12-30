// What a download's buttons, its menu and its keys do (docs/design.md,
// "Downloads"), one place for the queue's rows, the pane and History. Each
// acts on the download as the store holds it when it runs, not as it was
// when its button was made, and is sent once: a second press for the same
// thing while the first is on its way is dropped, and one for another thing
// waits for it (frontend.md, "State": Space twice sends once, #267).

import { ApiError } from '../../core/api.js';
import { chooseFolder } from '../../ui/choosefolder.js';
import { openDialog } from '../../ui/dialog.js';
import { isPage, openPage } from '../../ui/openpage.js';
import { radio } from '../../ui/switch.js';
import { h } from '../../core/dom.js';
import { serviceName } from '../../core/format.js';
import { cancelWords, nameOf, nextIndex, listedIndex } from './words.js';

export function createActs(app) {
  const acting = new Map(); // download id → {what, done}
  const current = (id) => app.stores.downloads.get().find((x) => x.id === id) ?? null;
  const problem = (err, words) => app.problem(err instanceof ApiError && err.message ? `${words} ${err.message}` : words);

  // once runs fn for d unless the same is on its way for it; another thing
  // waits for the one before.
  const once = async (d, what, fn) => {
    for (let a = acting.get(d.id); a; a = acting.get(d.id)) {
      if (a.what === what) return null;
      await a.done;
    }
    const run = Promise.resolve().then(fn);
    const done = run.then(() => {}, () => {});
    acting.set(d.id, { what, done });
    try {
      return await run;
    } finally {
      if (acting.get(d.id)?.done === done) acting.delete(d.id);
    }
  };

  // post sends an action and puts its answer in the store, unless an event
  // about it came first.
  async function post(d, what, body = {}) {
    try {
      const { data, seq } = await app.api.write('POST', `/api/downloads/${d.id}/${what}`, body);
      app.putDownload(data, seq);
      return data;
    } catch (err) {
      problem(err, `${nameOf(d)} couldn’t be changed.`);
      return null;
    }
  }

  async function move(d, index) {
    try {
      const { data, seq } = await app.api.write('PATCH', `/api/downloads/${d.id}`, { position: index });
      app.putDownload(data, seq);
    } catch (err) {
      problem(err, `${nameOf(d)} couldn’t be moved.`);
    }
  }

  async function choose(d, returnTo) {
    let tree = [];
    try {
      tree = (await app.api.get('/api/tree')).items ?? [];
    } catch {
      // The lists offer the base's folder and none.
    }
    const got = await chooseFolder(d, { roots: app.stores.roots.get() ?? [], tree, kinds: app.stores.kinds.get(), space: app.stores.space.get(),
      siteName: serviceName(d.source) ?? '', returnTo });
    if (!got) return;
    if (got.remember) {
      try {
        const { items } = await app.api.get('/api/destinations');
        await app.api.send('PUT', '/api/destinations', { items: [...(items ?? []), got.remember] });
      } catch (err) {
        problem(err, 'The folder couldn’t be remembered.');
      }
    }
    const now = current(d.id);
    if (now?.state === 'needs_you') await post(now, 'choose', { dest: got.dest });
  }

  // page looks the download's link up again: its refusal, or its answer,
  // names the service's page, opened after the app's own ask.
  async function page(d, returnTo) {
    let url = '';
    try {
      const r = await app.api.send('POST', '/api/resolve', { url: d.link, readHeaders: false });
      url = r?.about?.page ?? '';
    } catch (err) {
      url = err instanceof ApiError ? err.link ?? '' : '';
      if (!url) return problem(err, `${nameOf(d)}’s page couldn’t be found.`);
    }
    if (!url || !isPage(url)) return app.problem(`${nameOf(d)}’s page couldn’t be found.`);
    await openPage(app, url, { returnTo });
  }

  // cancel asks first, focus on Keep downloading; one with bytes asks
  // whether its partial file goes, for good, or stays. One with
  // none isn't asked, and sends no answer: the server then removes only a
  // partial file with none of the file in it, never one kept at an earlier
  // cancel that this download took up (spec.md § 4, "The queue").
  function cancel(d, returnTo) {
    return new Promise((resolve) => {
      const w = cancelWords(d);
      const kept = d.doneBytes > 0;
      const pair = kept ? [
        radio({ name: 'partial', value: 'delete', checked: true, words: [h('span', { class: 'cancel-choice' }, 'Delete the partial file'), h('span', { class: 'cancel-hint' }, 'For good, not to the Recycle Bin')] }),
        radio({ name: 'partial', value: 'keep', words: [h('span', { class: 'cancel-choice' }, 'Keep the partial file'), h('span', { class: 'cancel-hint cancel-file' }, `${d.file}.part`)] }),
      ] : [];
      let chose = null;
      openDialog({
        title: w.title,
        line: w.line,
        alert: true,
        deletes: true,
        body: kept ? [h('div', { class: 'cancel-choices', role: 'radiogroup', 'aria-label': 'The partial file' }, pair.map((r) => r.el))] : [],
        action: { label: 'Cancel the download', kind: 'danger', run: () => (chose = kept ? { keepPartial: pair[1].input.checked } : {}) },
        cancel: 'Keep downloading',
        returnTo,
        onClose: () => resolve(chose),
      });
    }).then((chose) => {
      const now = current(d.id);
      if (chose && now && now.state !== 'done') return post(now, 'cancel', chose);
      return null;
    });
  }

  async function reveal(d) {
    try {
      const det = await app.api.get(`/api/downloads/${d.id}`);
      if (det.model) await app.api.send('POST', `/api/models/${det.model}/reveal`, {});
      else if (d.dest) await app.api.send('POST', '/api/folders/reveal', d.dest);
    } catch (err) {
      problem(err, 'The folder couldn’t be shown.');
    }
  }

  // open opens a finished download's model, or says why it can't.
  async function open(d) {
    try {
      const det = await app.api.get(`/api/downloads/${d.id}`);
      if (det.model) return app.go(`#/model/${det.model}`);
      app.problem(`${nameOf(d)} isn’t in the library yet, or was moved since: look for it in the library.`);
    } catch (err) {
      problem(err, `${nameOf(d)} couldn’t be opened.`);
    }
  }

  // run does what an act names, for download id as it is now.
  const run = (act, id, { returnTo = document.activeElement } = {}) => {
    const d = current(id) ?? null;
    if (!d) return null;
    switch (act) {
      case 'pause':
      case 'resume':
      case 'retry':
        return once(d, act, () => post(current(id) ?? d, act));
      case 'remove':
        return once(d, act, () => post(d, 'remove'));
      case 'choose':
        return once(d, act, () => choose(d, returnTo));
      case 'cancel':
        return once(d, act, () => cancel(d, returnTo));
      case 'page':
        return once(d, act, () => page(d, returnTo));
      case 'next':
        return once(d, act, async () => {
          const list = app.stores.downloads.get();
          if (d.state === 'paused') await post(d, 'resume');
          return move(d, nextIndex(list, d));
        });
      case 'key':
        return app.go('#/settings/accounts');
      case 'open':
        return open(d);
      case 'reveal':
        return reveal(d);
    }
    return null;
  };

  return {
    run,
    // moveTo puts a download before another (null: at the end).
    moveTo: (id, target) => {
      const d = current(id);
      if (d) return once(d, 'move', () => move(d, listedIndex(app.stores.downloads.get(), id, target)));
      return null;
    },
    page,
    reveal,
    // all pauses or resumes the whole queue, or clears what is done today.
    async all(what, ids = []) {
      try {
        if (what === 'clear') {
          for (const id of ids) {
            const { data, seq } = await app.api.write('POST', `/api/downloads/${id}/remove`, {});
            app.putDownload(data, seq);
          }
        } else await app.api.send('POST', `/api/downloads/${what}`, {});
      } catch (err) {
        problem(err, 'The downloads couldn’t be changed.');
      }
    },
  };
}
