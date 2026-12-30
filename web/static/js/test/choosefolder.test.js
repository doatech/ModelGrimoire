// Choose a folder (ui/choosefolder.js): its lists, the rules a typed folder
// keeps (#222), the path the choices make, and what it answers.

import { chooseFolder, destOf, folderRefusal, kindWords, pathOf, subfolders, typedFolder, waitWords } from '../ui/choosefolder.js';
import { deepEqual, equal, settled, test } from './runner.js';
import { testStage } from './stage.helpers.js';

const KINDS = [{ kind: 'other', label: 'Other', folder: 'other' }, { kind: 'lora', label: 'LoRA', folder: 'loras' }, { kind: 'checkpoint', label: 'Checkpoint', folder: 'checkpoints' }];
const ROOTS = [{ id: 'r1', label: 'ComfyUI', main: true, path: 'D:\\ComfyUI\\models' }, { id: 'r2', label: 'Forge', main: false, path: 'E:\\Forge\\models' }];
const TREE = [{ id: 'r1', folders: [{ name: 'loras', folders: [{ name: 'styles', folders: [] }, { name: 'Flux', folders: [] }] }] }];

test('its lists read A to Z, other and none last', () => {
  deepEqual(subfolders(TREE, 'r1', 'loras', 'SDXL'), ['Flux', 'SDXL', 'styles', ''], 'the base’s folder offered among those there');
  deepEqual(subfolders(TREE, 'r2', 'loras', ''), ['']);
  deepEqual(subfolders(TREE, 'r1', 'vae', 'Pony'), ['Pony', ''], 'the base offered where there is none yet');
  deepEqual(subfolders([{ id: 'r1', folders: [{ name: 'loras', folders: [{ name: 'Flux' }, { name: 'anime' }, { name: 'SDXL' }] }] }], 'r1', 'loras', 'SDXL'), ['anime', 'Flux', 'SDXL', ''], 'by name ignoring case');
  equal(kindWords('LoRA'), 'LoRAs');
  equal(kindWords('Checkpoint'), 'checkpoints');
});

test('a typed folder keeps the server’s rules, said while it is typed (#222)', () => {
  equal(folderRefusal(''), 'Type the folder’s name, or choose one from the list.');
  equal(folderRefusal('Flux/styles'), '');
  equal(folderRefusal('Qwen3.8'), '');
  equal(folderRefusal('/abs'), 'Type a folder inside the library folder, not a full path.');
  equal(folderRefusal('C:/x'), 'Type a folder inside the library folder, not a full path.');
  equal(folderRefusal('a//b'), 'A folder can’t start or end with “/”, or hold “//”.');
  equal(folderRefusal('a/../b'), 'A folder can’t be named “.” or “..”.');
  equal(folderRefusal('what?'), 'A name can’t hold < > : " \\ | ? * or a control character.');
  equal(folderRefusal('dots.'), 'A name can’t end with a dot or a space.');
  equal(folderRefusal('con'), '“con” is a name Windows keeps for itself.');
  equal(folderRefusal('nul.txt'), '“nul.txt” is a name Windows keeps for itself.');
  equal(folderRefusal('x'.repeat(256)), 'A name can be 255 characters at most.');
  equal(typedFolder('  styles\\night  '), 'styles/night');
});

test('the path the choices make, as File Explorer writes it, and why it waits', () => {
  deepEqual(destOf('r1', 'loras', 'Flux'), { root: 'r1', path: 'loras/Flux' });
  deepEqual(destOf('r1', 'loras', ''), { root: 'r1', path: 'loras' });
  equal(pathOf(ROOTS[0], { root: 'r1', path: 'loras/Flux' }), 'D:\\ComfyUI\\models\\loras\\Flux');
  equal(pathOf({ label: 'Main' }, { root: 'r1', path: 'loras' }), 'Main / loras');
  equal(waitWords({ size: 306 * 1024 ** 2, host: 'civitai.com', reading: { disagrees: true } }), 'Its file and its page disagree about what it is, so it is waiting. 306 MB from civitai.com.');
  const both = { size: 217 * 1024 ** 2, host: 'civitai.com', reading: { disagrees: true, header: 'lora', service: 'checkpoint' } };
  const label = (k) => ({ lora: 'LoRA', checkpoint: 'Checkpoint' })[k];
  equal(waitWords(both, { label, siteName: 'Civitai' }), 'Its file says LoRA; its Civitai page says Checkpoint. 217 MB from civitai.com.', 'how they disagree, once');
});

test('it starts on the header’s reading, the page’s next in Kind, and answers the folder, the kind and what to remember', async () => {
  testStage();
  const d = { title: 'Neon Signage v6', file: 'neon.safetensors', size: 1024, host: 'civitai.com', kind: 'lora', base: 'Flux', reading: { header: 'lora', service: 'checkpoint', disagrees: true } };
  const answer = chooseFolder(d, { roots: ROOTS, tree: TREE, kinds: KINDS, space: [{ root: 'r1', drive: 'D:', free: 412 * 1024 ** 3 }], siteName: 'Civitai' });
  await settled();
  const dialog = document.querySelector('.stage .dialog');
  equal(dialog.querySelector('.dialog-title').textContent, 'Where should Neon Signage v6 go?');
  equal(dialog.querySelector('.segmented'), null, 'one control for the kind');
  equal(dialog.querySelector('.dialog-line').textContent, 'Its file says LoRA; its Civitai page says Checkpoint. 1 KB from civitai.com.');
  equal(dialog.querySelector('.choose-path-words').textContent, 'D:\\ComfyUI\\models\\loras\\Flux');
  equal(dialog.querySelector('.dialog-summary').textContent, '412 GB free on D:');
  equal(dialog.querySelector('.choose-remember-words').textContent, 'Remember this folder for Flux LoRAs');
  equal(dialog.querySelector('.choose-remember').textContent, 'Remember this folder for Flux LoRAs', 'and no more');
  const kind = dialog.querySelectorAll('.choose-selects .select')[1];
  kind.click();
  const items = [...document.querySelectorAll('.menu .menu-item')];
  deepEqual(items.slice(0, 2).map((i) => i.textContent), ['LoRAloras', 'Checkpointcheckpoints'], 'the header’s reading, then the page’s');
  items[1].click();
  equal(dialog.querySelector('.choose-path-words').textContent, 'D:\\ComfyUI\\models\\checkpoints\\Flux', 'the page’s reading: its kind folder');
  dialog.querySelector('.dialog-action').click();
  deepEqual(await answer, { dest: { root: 'r1', path: 'checkpoints/Flux' }, kind: 'checkpoint', remember: { kind: 'checkpoint', base: 'Flux', folder: { root: 'r1', path: 'checkpoints/Flux' } } });
});

test('New folder… turns the subfolder into a field whose bad name holds the action back', async () => {
  testStage();
  const d = { title: 'X', file: 'x.safetensors', kind: 'lora', base: '' };
  const answer = chooseFolder(d, { roots: ROOTS, tree: TREE, kinds: KINDS });
  await settled();
  const dialog = document.querySelector('.stage .dialog');
  const sub = dialog.querySelector('.choose-sub .select');
  sub.click();
  const items = [...document.querySelectorAll('.menu .menu-item')];
  equal(items.at(-1).textContent, 'New folder…', 'the list ends with New folder…');
  items.at(-1).click();
  const input = dialog.querySelector('.choose-typed input');
  equal(document.activeElement, input, 'focus in the field');
  equal(dialog.querySelector('.dialog-action').getAttribute('aria-disabled'), 'true', 'an empty field names no folder');
  const reason = () => (dialog.querySelector('.choose-typed .field-reason').hidden ? '' : dialog.querySelector('.choose-typed .field-reason').textContent);
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  equal(reason(), 'Type the folder’s name, or choose one from the list.', 'Enter on an empty field says why');
  input.value = 'night?';
  input.dispatchEvent(new Event('input', { bubbles: true }));
  equal(dialog.querySelector('.dialog-action').getAttribute('aria-disabled'), 'true');
  equal(reason(), 'A name can’t hold < > : " \\ | ? * or a control character.', 'the reason under the field as it is typed');
  equal(input.getAttribute('aria-invalid'), 'true');
  input.value = 'night/neon';
  input.dispatchEvent(new Event('input', { bubbles: true }));
  equal(dialog.querySelector('.dialog-action').getAttribute('aria-disabled'), null);
  equal(reason(), '', 'and gone once the name can be used');
  dialog.querySelector('.choose-remember input').click();
  dialog.querySelector('.dialog-action').click();
  deepEqual(await answer, { dest: { root: 'r1', path: 'loras/night/neon' }, kind: 'lora', remember: null });
});

test('Esc in a typed folder goes back to the list, and leaves the dialog open', async () => {
  testStage();
  const answer = chooseFolder({ title: 'X', file: 'x.safetensors', kind: 'lora', base: 'Flux' }, { roots: ROOTS, tree: TREE, kinds: KINDS, space: [{ root: 'r1', drive: 'D:' }] });
  await settled();
  const dialog = document.querySelector('.stage .dialog');
  dialog.querySelector('.choose-sub .select').click();
  [...document.querySelectorAll('.menu .menu-item')].at(-1).click();
  const input = dialog.querySelector('.choose-typed input');
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  equal(dialog.isConnected, true, 'the dialog is still open');
  equal(document.activeElement, dialog.querySelector('.choose-sub .select'), 'focus on the list again');
  dialog.querySelector('.dialog-action').click();
  deepEqual((await answer).dest, { root: 'r1', path: 'loras/Flux' });
});

test('Cancel answers nothing', async () => {
  testStage();
  const answer = chooseFolder({ title: 'X', kind: 'lora' }, { roots: ROOTS, kinds: KINDS });
  await settled();
  document.querySelector('.stage .dialog-cancel').click();
  equal(await answer, null);
});
