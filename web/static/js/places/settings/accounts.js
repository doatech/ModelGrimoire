// Settings › Accounts and first run's Accounts step (docs/design.md,
// "Settings" and "First run"; spec.md § 11, Accounts): a row for each
// service's token saying where it stands, never the token: Paste… while
// none is saved here, Replace… and Remove for one that is (Remove asks
// first), nothing to press for one from the environment. A token is taken
// in a password field in a dialog, sent, and the field is emptied and gone.
// In the same box Civitai's site and, once it changed and something was
// read from the other, the offer to read it again from this one.

import { h, setText } from '../../core/dom.js';
import { counted } from '../../core/format.js';
import { button } from '../../ui/button.js';
import { confirmDialog, openDialog } from '../../ui/dialog.js';
import { field } from '../../ui/field.js';
import { openExternal } from '../../ui/openpage.js';
import { stateShape } from '../../ui/states.js';
import { choiceRow, held } from './fields.js';
import { group, row } from './rows.js';
import { ACCOUNTS, accountButtons, accountLine, accountSaved } from './words.js';

const siteOf = (app) => held(app)?.accounts?.civitaiSite ?? 'civitai.com';

// readAccounts reads the tokens' status into the app's store, which first
// run and Settings share.
export async function readAccounts(app) {
  try {
    app.stores.accounts.set(await app.api.get('/api/accounts'));
  } catch {
    // shown as last read
  }
}

// againWords says what reading again from the site would do.
export function againWords({ files = 0, models = 0 }) {
  const parts = [files ? `tries again to identify ${counted(files, 'file')} another site didn’t` : '', models ? `refreshes the details and pictures of ${counted(models, 'model')}` : ''].filter(Boolean);
  if (!parts.length) return '';
  const w = parts.join(', and ');
  return `${w[0].toUpperCase()}${w.slice(1)}.`;
}

// accountsSection builds the tokens' group, Civitai's site in it; firstRun
// leaves it without a label or hint (the step's title and line say them)
// and without the offer to read again (nothing was read yet). It answers
// {groups, update, read, destroy, first()}.
export function accountsSection(app, { firstRun = false } = {}) {
  const offs = [];
  const rows = ACCOUNTS.map((svc) => {
    const paste = button(svc.paste, { small: true, 'aria-label': `Paste a ${svc.name} ${svc.word}…`, onclick: () => askToken(app, svc, x) });
    const replace = button('Replace…', { small: true, 'aria-label': `Replace the ${svc.name} ${svc.word}…`, onclick: () => askToken(app, svc, x) });
    const remove = button('Remove', { kind: 'ghost', small: true, 'aria-label': `Remove the ${svc.name} ${svc.word}…`, onclick: () => removeToken(app, svc, x) });
    const r = row({ name: svc.name, end: [paste, replace, remove], cls: 'settings-account' });
    r.el.dataset.service = svc.id;
    const x = { svc, r, paste, replace, remove };
    return x;
  });
  function drawTokens() {
    const all = app.stores.accounts.get();
    for (const x of rows) {
      const st = all?.[x.svc.id];
      const focused = x.r.el.contains(document.activeElement) ? document.activeElement : null;
      // One saved here leads with done's tick: "Ends in 1a2b".
      const words = all ? accountLine(st) : 'Reading…';
      const tick = all && accountSaved(st);
      if (x.r.hintEl.textContent !== words || Boolean(x.r.hintEl.firstElementChild) !== tick) {
        x.r.hintEl.replaceChildren(...(tick ? [stateShape('done', { size: 12 })] : []), words);
      }
      x.r.hintEl.hidden = false;
      const shown = all ? accountButtons(st) : [];
      x.paste.hidden = !shown.includes('paste');
      x.replace.hidden = !shown.includes('replace');
      x.remove.hidden = !shown.includes('remove');
      // A control the redraw hid hands focus on in its row (frontend.md).
      if (focused?.hidden) (x.r.end.querySelector('button:not([hidden])') ?? x.r.el.closest('.settings-page')?.querySelector('.settings-title'))?.focus?.();
    }
  }
  const site = choiceRow(app, { group: 'accounts', key: 'civitaiSite', name: 'Civitai site',
    options: [{ value: 'civitai.com', label: 'civitai.com' }, { value: 'civitai.red', label: 'civitai.red' }] });

  // Read again from the site in settings (spec § 5 "Civitai"): only once
  // something was read from the other.
  let again = null; // GET /api/civitai/read-again
  let againJob = 0;
  const refresh = button('Refresh', { small: true, onclick: async () => {
    againRow.say('');
    try {
      const r = await app.api.send('POST', '/api/civitai/read-again', {});
      againJob = r.job;
      drawAgain();
    } catch (err) {
      againRow.say(err.message);
    }
  } });
  const againRow = row({ end: refresh });
  function drawAgain() {
    const words = again ? againWords(again) : '';
    const running = Boolean(againJob || again?.job);
    againRow.el.hidden = !words && !running;
    setText(againRow.nameEl, `Refresh from ${siteOf(app)}`);
    againRow.hint(running ? `Reading them again from ${siteOf(app)}…` : words);
    // Hidden, it would have lost focus already: hand it to the Site first.
    if (running && document.activeElement === refresh) site.seg.el.querySelector('[tabindex="0"]')?.focus();
    refresh.hidden = running;
  }
  async function readAgain() {
    if (firstRun) return;
    try {
      again = await app.api.get('/api/civitai/read-again');
      if (!again.job) againJob = 0;
    } catch {
      // offered as last read
    }
    drawAgain();
  }
  const tokens = group(firstRun ? '' : 'API keys and access tokens', [...rows.map((x) => x.r), site.row, ...(firstRun ? [] : [againRow])], {
    hint: firstRun ? '' : 'Stored encrypted, never shown again.',
  });
  againRow.el.hidden = true;
  if (!firstRun) {
    offs.push(app.on('job.done', (j) => {
      if (j.kind === 'civitai-again' || j.id === againJob) readAgain();
    }));
  }
  offs.push(app.stores.accounts.subscribe(drawTokens));
  drawTokens();

  return {
    groups: [tokens.el],
    update() {
      site.update();
      readAgain();
    },
    read() {
      readAccounts(app);
      readAgain();
    },
    // first is where focus starts on first run's step: the first key to
    // paste, else the first button.
    first: () => tokens.box.querySelector('button[aria-label^="Paste"]:not([hidden])') ?? tokens.box.querySelector('button:not([hidden])'),
    destroy: () => offs.forEach((f) => f()),
  };
}

// askToken takes a token in a 520 dialog: one password field, where to get
// one as a link, Save and Cancel. The field is emptied once it is sent.
function askToken(app, svc, x) {
  const site = siteOf(app);
  const f = field({ words: svc.word === 'API key' ? 'API key' : 'Access token', type: 'password', mono: true, check: (v) => (v.trim() ? '' : `Paste your ${svc.word}.`) });
  const where = h('button', { type: 'button', class: 'settings-link' }, svc.whereWords(site));
  where.addEventListener('click', () => openExternal(app, svc.where(site)).catch((err) => f.say(err.message)));
  const opener = x.r.end.querySelector('button:not([hidden])');
  openDialog({
    title: `Paste your ${svc.name} ${svc.word}`,
    line: `It is sent only to ${svc.name}. Some models there can’t be downloaded without one.`,
    body: [f.el, h('p', { class: 'settings-dialog-hint' }, 'Get one from ', where, '.')],
    width: 'confirm',
    returnTo: opener,
    action: { label: 'Save', run: async () => {
      if (!f.validate()) return false;
      const token = f.value.trim();
      try {
        const st = await app.api.send('PUT', `/api/accounts/${svc.id}`, { token });
        f.value = '';
        app.stores.accounts.update((all) => ({ ...(all ?? {}), [svc.id]: st }));
        return true;
      } catch (err) {
        f.say(err.message);
        return false;
      }
    } },
    onClose: () => {
      f.value = '';
      // Focus goes back to the row's button now shown (Replace… once saved).
      queueMicrotask(() => {
        if (!x.r.el.contains(document.activeElement)) x.r.end.querySelector('button:not([hidden])')?.focus();
      });
    },
  });
}

async function removeToken(app, svc, x) {
  const yes = await confirmDialog({
    title: `Remove your ${svc.name} ${svc.word}?`,
    line: `Models on ${svc.name} that need one won’t download until you paste one again.`,
    yes: 'Remove',
    returnTo: x.remove,
  });
  if (!yes) return;
  try {
    const st = await app.api.send('DELETE', `/api/accounts/${svc.id}`);
    app.stores.accounts.update((all) => ({ ...(all ?? {}), [svc.id]: st }));
  } catch (err) {
    x.r.say(err.message);
  }
}
