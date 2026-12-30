import { h } from '../core/dom.js';
import { dropKind, isExport, watchDrops, watchPaste } from '../frame/drop.js';
import { atEnd, deepEqual, equal, test, until } from './runner.js';

const dt = (types, items = []) => ({ types, items: items.map((type) => ({ type })) });
const fileOf = (name, type = '') => new File(['x'], name, { type });

test('what a drag carries, from its types, and once dropped from its files', () => {
  equal(dropKind(dt(['text/uri-list', 'text/plain'])), 'links');
  equal(dropKind(dt(['Files'], ['text/plain'])), 'links', 'a .txt');
  equal(dropKind(dt(['Files'], ['image/png'])), 'workflow');
  equal(dropKind(dt(['Files'], ['application/json'])), 'workflow');
  equal(dropKind(dt(['Files'], [''])), 'unknown', 'Explorer may give no type yet');
  equal(dropKind(dt(['Files'], ['application/zip'])), 'refused');
  equal(dropKind(dt(['application/x-modelgrimoire-models', 'text/plain'])), null, 'the page’s own rows');
  equal(dropKind(dt(['text/plain']), null, { fromPage: true }), null, 'words dragged in the page');
  equal(dropKind(dt(['Files']), [fileOf('links.txt')]), 'links');
  equal(dropKind(dt(['Files']), [fileOf('ComfyUI_00042_.png')]), 'workflow');
  equal(dropKind(dt(['Files']), [fileOf('flow.JSON')]), 'workflow');
  equal(dropKind(dt(['Files']), [fileOf('model.safetensors')]), 'refused');
});

test('an export is told from a workflow by its first bytes', () => {
  equal(isExport('{"format": "model-grimoire-library", "version": 1}'), true);
  equal(isExport(' {\n  "format":"model-grimoire-library"'), true);
  equal(isExport('{"nodes": [], "format": "model-grimoire-library"}'), false);
  equal(isExport('{"last_node_id": 9, "nodes": []}'), false);
  equal(isExport(`${' '.repeat(300)}{"format": "model-grimoire-library"}`), false, 'only the first bytes are read');
});

test('a paste outside a field is the add box’s; one in a field is the field’s', () => {
  const doc = document;
  const got = [];
  const stop = watchPaste((text) => got.push(text), { doc });
  atEnd(stop);
  const paste = (target, text) => {
    const d = new DataTransfer();
    d.setData('text/plain', text);
    const ev = new ClipboardEvent('paste', { clipboardData: d, bubbles: true, cancelable: true });
    target.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  const field = h('input', { type: 'text' });
  const box = h('input', { type: 'checkbox' });
  document.body.append(field, box);
  atEnd(() => {
    field.remove();
    box.remove();
  });
  equal(paste(document.body, 'https://civitai.com/models/1'), true);
  field.focus();
  equal(paste(field, 'https://a'), false, 'the field’s');
  box.focus();
  equal(paste(box, 'https://b'), true, 'a box takes no text');
  deepEqual(got, ['https://civitai.com/models/1', 'https://b']);
});

test('a drop opens what it carries: links, a workflow, an export, or says why not', async () => {
  const target = h('div');
  document.body.append(target);
  const opened = [];
  const refused = [];
  const stop = watchDrops(target, { open: (kind, p) => opened.push([kind, p.text || p.file?.name || p.files?.map((f) => f.name).join()]), refuse: (w) => refused.push(w) });
  atEnd(() => {
    stop();
    target.remove();
  });
  const drop = (files, text = '') => {
    const d = new DataTransfer();
    for (const f of files) d.items.add(f);
    if (text) d.setData('text/plain', text);
    const over = new DragEvent('dragover', { dataTransfer: d, bubbles: true, cancelable: true, clientX: 10, clientY: 10 });
    document.body.dispatchEvent(over);
    const ev = new DragEvent('drop', { dataTransfer: d, bubbles: true, cancelable: true });
    document.body.dispatchEvent(ev);
    return over;
  };
  const over = drop([], 'https://civitai.com/models/1');
  equal(over.defaultPrevented, true, 'the window takes it');
  equal(target.classList.contains('is-drop-target'), false, 'the look goes with the drop');
  drop([new File(['https://x'], 'links.txt', { type: 'text/plain' })]);
  drop([new File(['{"nodes": []}'], 'flow.json', { type: 'application/json' })]);
  drop([new File(['{"format": "model-grimoire-library"}'], 'library.json', { type: 'application/json' })]);
  drop([new File(['x'], 'model.safetensors')]);
  await until(() => opened.length === 4, 'four opened');
  // A .json is read for its first bytes first, so the two may come in either order.
  deepEqual(opened.map((x) => x.join(' ')).sort(), ['export library.json', 'links https://civitai.com/models/1', 'links links.txt', 'workflow flow.json']);
  equal(refused.length, 1);
  // Text dropped on a field is the field's.
  const field = h('input', { type: 'text' });
  document.body.append(field);
  atEnd(() => field.remove());
  const d = new DataTransfer();
  d.setData('text/plain', 'words');
  const ev = new DragEvent('drop', { dataTransfer: d, bubbles: true, cancelable: true });
  field.dispatchEvent(ev);
  equal(ev.defaultPrevented, false);
  equal(opened.length, 4);
});
