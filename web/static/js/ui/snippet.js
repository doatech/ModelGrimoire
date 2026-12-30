// The snippet (docs/spec.md, § 9 "The snippet"; docs/design.md, "The add
// box", Workflow, and Settings › Library): the section of
// extra_model_paths.yaml that lets ComfyUI read a library folder it
// doesn't, to copy and paste. Nothing writes ComfyUI's files.

import { h } from '../core/dom.js';
import { openDialog } from './dialog.js';

// showSnippet(app, root, {returnTo}) reads the library folder's snippet and
// shows it; a folder ComfyUI reads now says so instead.
export async function showSnippet(app, root, { returnTo } = {}) {
  let got;
  try {
    got = await app.api.get('/api/comfy/snippets');
  } catch (err) {
    app.problem(err.message);
    return;
  }
  const it = got.items.find((x) => x.root === root);
  const label = (app.stores.roots.get() ?? []).find((r) => r.id === root)?.label ?? 'this folder';
  if (!it || it.reads) {
    app.done(`ComfyUI reads ${label} now.`);
    return;
  }
  const files = got.files ?? [];
  const dlg = openDialog({
    title: `Let ComfyUI read ${label}`,
    line: 'Paste this at the end of extra_model_paths.yaml, then restart ComfyUI.',
    body: [
      h('pre', { class: 'snippet mono selectable' }, it.snippet),
      // The files it goes in, one a line, so each reads and copies whole.
      files.length ? h('div', { class: 'snippet-files' },
        h('p', null, files.length === 1 ? 'Paste it into this file:' : 'Paste it into one of these files:'),
        h('ul', { class: 'snippet-file-list' }, files.map((f) => h('li', { class: 'mono selectable' }, f)))) : null,
    ],
    width: 'list',
    action: { label: 'Copy', run: async () => {
      await navigator.clipboard.writeText(it.snippet);
      dlg.setAction('Copied');
      return false;
    } },
    cancel: 'Close',
    returnTo,
  });
}
