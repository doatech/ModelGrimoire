// Identify from a link (docs/design.md, "A model", Identify from a link…;
// spec § 7 "Identify"), which the Library, a model's page and Tidy up
// share: a 520
// dialog over the file's name with the one field a link to its page goes
// in. The server reads the link, so why one can't be used shows under the
// field as it says it; a link it takes closes the dialog, and its job's
// message says what was found. Where no file at the link is this file, that
// message offers Link anyway…, which asks first (linkAnywayDialog).

import { ApiError } from '../core/api.js';
import { h } from '../core/dom.js';
import { openDialog } from './dialog.js';
import { field } from './field.js';

// linkRefusal says what a typed link can't be, as the server would refuse
// it, before it is sent: '' for one to send. A bare org/name reads as a
// relative path too, so it is refused (spec § 7), as internal/source's
// BareRepo tells one: no dot before its slash.
export function linkRefusal(text) {
  const t = text.trim();
  if (!t) return 'Paste the address of its page first.';
  if (/^[A-Za-z0-9][\w.-]{0,95}\/[\w.-]{1,96}$/.test(t) && !t.split('/')[0].includes('.')) return 'Paste the whole address of the page, not only its name.';
  return '';
}

// identifyAt sends the link to look the model {id, name} up at: '' once it
// is sent, else why it wasn't. Its job's entry is the message: what was
// found, or, where no file at the link is this file, a problem that offers
// Link anyway….
export async function identifyAt(app, { id, name }, url) {
  try {
    const { job } = await app.api.send('POST', `/api/models/${id}/identify`, { url });
    app.entryOf(job).then((e) => {
      if (!e) return;
      if (e.kind !== 'identify.unproven') return app.done(e.text);
      app.problem(e.text, [{ label: 'Link anyway…', run: () => linkAnyway(app, { id, name }, url) }, { label: 'Show in Activity', run: () => app.go('#/activity') }]);
    });
    return '';
  } catch (err) {
    return err instanceof ApiError ? err.message : 'The link couldn’t be sent.';
  }
}

// linkAnyway asks, then links the model to the page whose file isn't its
// file. It answers a promise of whether it was linked, so the message that
// offered it stays when the person cancels.
function linkAnyway(app, { id, name }, url) {
  return new Promise((resolve) => {
    let linked = false;
    linkAnywayDialog({
      name,
      send: async () => {
        try {
          const { job } = await app.api.send('POST', `/api/models/${id}/link`, { url });
          linked = true;
          app.entryOf(job).then((e) => e && app.done(e.text));
          return '';
        } catch (err) {
          return err instanceof ApiError ? err.message : 'The model couldn’t be linked to the page.';
        }
      },
      onClose: () => resolve(linked),
    });
  });
}

// identifyFromLink is Identify from a link… for the model {id, name}, its
// file's name: the dialog, the link sent, and its job's message.
export function identifyFromLink(app, m, { returnTo } = {}) {
  return identifyLinkDialog({ name: m.name, send: (url) => identifyAt(app, m, url), returnTo });
}

// identifyLinkDialog asks for the link to look the file called name up at.
// send(link) answers '' when the link is taken, else why it isn't, which
// shows under the field. It answers the dialog.
export function identifyLinkDialog({ name, send, returnTo }) {
  const f = field({
    words: 'Link to its page',
    placeholder: 'https://',
    // A Civitai AIR is taken too, but not offered: it is jargon.
    hint: 'Civitai, Hugging Face or ModelScope. Used only if a file there is this file.',
    mono: true,
    check: linkRefusal,
  });
  return openDialog({
    title: 'Identify from a link',
    line: name,
    width: 'confirm',
    body: [f.el],
    action: {
      label: 'Identify',
      run: async () => {
        const link = f.input.value.trim();
        if (!f.validate()) {
          f.input.focus();
          return false;
        }
        const why = await send(link);
        if (!why) return true;
        f.say(why);
        f.input.focus();
        return false;
      },
    },
    focus: f.input,
    returnTo,
  });
}

// linkAnywayDialog says what linking a page whose file isn't this one means,
// and asks; Cancel has focus. send() answers '' when it is taken, else why
// not, which shows in the dialog; onClose hears it close whichever way.
export function linkAnywayDialog({ name, send, returnTo, onClose }) {
  const why = h('p', { class: 'field-reason selectable', role: 'alert', hidden: true });
  return openDialog({
    title: 'Link the model to this page anyway?',
    line: name,
    body: [h('p', { class: 'dialog-text selectable' }, 'The page’s details and pictures will show for the model. The file on the page is a different file: nothing will be downloaded or replaced without asking.'), why],
    action: {
      label: 'Link anyway',
      run: async () => {
        const err = await send();
        if (!err) return true;
        why.textContent = err;
        why.hidden = false;
        return false;
      },
    },
    deletes: true,
    returnTo,
    onClose,
  });
}
