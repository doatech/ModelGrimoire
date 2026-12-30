import { createActions, keyWords } from '../core/actions.js';
import { equal, test, throws } from './runner.js';

test('an action runs by its id, once registered, and only where it is allowed', async () => {
  const a = createActions();
  let ran = null;
  const off = a.add({ id: 'x.go', title: 'Go', say: (ctx) => `Go ${ctx.n}`, run: (ctx) => (ran = ctx.n) });
  equal(await a.run('x.go', { n: 3 }), true);
  equal(ran, 3);
  equal(a.words(a.get('x.go'), { n: 2 }), 'Go 2');
  equal(await a.run('x.go', { n: 4, only: ['y'] }), false, 'first run offers only its own');
  equal(await a.run('nothing'), false);
  throws(() => a.add({ id: 'x.go', title: 'Again', run() {} }), 'an id is one action');
  off();
  equal(a.get('x.go'), null, 'taken away');
});

test('a key is written as Windows’ menus write it', () => {
  equal(keyWords('Control+F'), 'Ctrl+F');
  equal(keyWords('Alt+ArrowLeft'), 'Alt+←');
  equal(keyWords('Shift+F10'), 'Shift+F10');
  equal(keyWords('Delete'), 'Delete');
  equal(keyWords('Escape'), 'Esc');
  equal(keyWords('Shift+F10 ContextMenu'), 'Shift+F10', 'of several, the first');
  equal(keyWords(''), '');
});
