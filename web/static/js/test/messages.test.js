import { h } from '../core/dom.js';
import { createMessages, FADE, LIFE, MAX } from '../frame/messages.js';
import { atEnd, equal, fakeClock, settled, test } from './runner.js';

// The messages' host in a page of the test's, with a stage that opens and
// closes when the test says, and what the live regions were told.
function messages() {
  const host = h('div');
  const home = h('button', null, 'The list');
  document.body.append(home, host);
  let open = false;
  const hear = new Set();
  const said = [];
  const m = createMessages({
    host,
    say: (t) => said.push(`polite: ${t}`),
    sayProblem: (t) => said.push(`assertive: ${t}`),
    stageOpen: () => open,
    onStage: (fn) => (hear.add(fn), () => hear.delete(fn)),
    home: () => home,
  });
  const stage = (on) => {
    open = on;
    for (const fn of hear) fn(on);
  };
  const done = atEnd(() => {
    m.stop();
    host.remove();
    home.remove();
  });
  const live = () => [...host.querySelectorAll('.message:not(.is-leaving)')];
  return { m, host, home, stage, said, live, done };
}

test('a problem stays until it is closed; something finished leaves after its time', async () => {
  const clock = fakeClock();
  const { m, said, live, done } = messages();
  m.problem({ text: 'Neon Noir couldn’t be moved. Another app has the file open.', actions: [{ label: 'Try again', run: () => {} }, { label: 'Show the model', run: () => {} }] });
  m.done({ text: 'Moved 2 models to loras / SDXL / styles.', action: { label: 'Undo', run: () => {} } });
  equal(live().length, 2);
  const [problem, finished] = live();
  equal(problem.getAttribute('role'), 'alert');
  equal(finished.getAttribute('role'), 'status');
  equal([...problem.querySelectorAll('.message-action')].map((b) => b.className.match(/button-(\w+)/)[1]).join(), 'chosen,ghost', 'Try again chosen, the rest ghosts');
  equal(said.join(' / '), 'assertive: Neon Noir couldn’t be moved. Another app has the file open. / polite: Moved 2 models to loras / SDXL / styles.');
  await clock.advance(LIFE - 1);
  equal(live().length, 2, 'not yet');
  await clock.advance(1);
  equal(m.shown.join(), 'Neon Noir couldn’t be moved. Another app has the file open.', 'the finished one went');
  equal(finished.classList.contains('is-leaving'), true, 'it fades out');
  await clock.advance(FADE);
  equal(finished.isConnected, false, 'and is gone');
  await clock.advance(60000);
  equal(live().length, 1, 'the problem stays');
  problem.querySelector('.icon-button').click();
  equal(m.shown.length, 0, 'until it is closed');
  done();
});

test('a finished message waits while the pointer is over it or focus is in it', async () => {
  const clock = fakeClock();
  const { m, live, done } = messages();
  m.done({ text: '12 downloads finished.', action: { label: 'Show', run: () => {} } });
  const [el] = live();
  await clock.advance(LIFE - 1000);
  el.dispatchEvent(new PointerEvent('pointerenter'));
  await clock.advance(LIFE * 3);
  equal(m.shown.length, 1, 'held while the pointer is over it');
  el.dispatchEvent(new PointerEvent('pointerleave'));
  await clock.advance(999);
  equal(m.shown.length, 1, 'the time it had left runs on');
  await clock.advance(1);
  equal(m.shown.length, 0);

  m.done({ text: 'Moved 1 model.', action: { label: 'Undo', run: () => {} } });
  const undo = live()[0].querySelector('.message-action');
  undo.focus();
  await clock.advance(LIFE * 2);
  equal(m.shown.length, 1, 'held while focus is in it');
  done();
});

test('at most three: a fourth takes a finished one’s place, and waits while three problems show', async () => {
  const clock = fakeClock();
  const { m, done } = messages();
  m.problem({ text: 'p1' });
  m.done({ text: 'd1' });
  m.problem({ text: 'p2' });
  m.problem({ text: 'p3' });
  equal(m.shown.join(), 'p1,p2,p3', 'the finished one gave its place');
  equal(MAX, 3);
  m.problem({ text: 'p4' });
  equal(m.shown.join(), 'p1,p2,p3', 'a fourth problem waits');
  equal(m.waiting, 1);
  await clock.advance(LIFE * 2);
  equal(m.shown.join(), 'p1,p2,p3', 'a problem is never pushed out');
  m.clear();
  equal(m.shown.length, 0);
  equal(m.waiting, 0);
  done();
});

test('the same words with nothing to press start their time again; each Undo is its own', async () => {
  const clock = fakeClock();
  const { m, said, done } = messages();
  m.done({ text: 'Settings saved.' });
  await clock.advance(LIFE - 1000);
  m.done({ text: 'Settings saved.' });
  equal(m.shown.length, 1, 'not stacked');
  equal(said.filter((s) => s.endsWith('Settings saved.')).length, 2, 'read out again');
  await clock.advance(LIFE - 1);
  equal(m.shown.length, 1, 'its time started again');
  await clock.advance(1);
  equal(m.shown.length, 0);
  const undone = [];
  m.done({ text: 'Moved 1 model.', action: { label: 'Undo', run: () => undone.push(1) } });
  m.done({ text: 'Moved 1 model.', action: { label: 'Undo', run: () => undone.push(2) } });
  equal(m.shown.length, 2, 'two moves, two Undos');
  done();
});

test('under the stage messages are inert and wait, their time held; a new one waits until it closes', async () => {
  const clock = fakeClock();
  const { m, host, stage, done } = messages();
  m.done({ text: 'd1' });
  await clock.advance(LIFE - 2000);
  stage(true);
  equal(host.inert, true);
  m.done({ text: 'd2' });
  equal(m.shown.join(), 'd1', 'd2 waits');
  await clock.advance(LIFE * 2);
  equal(m.shown.join(), 'd1', 'd1’s time held');
  stage(false);
  equal(host.inert, false);
  equal(m.shown.join(), 'd1,d2');
  await clock.advance(2000);
  equal(m.shown.join(), 'd2', 'd1 had 2 s left');
  done();
});

test('the last message closed with focus hands it to the place, never the page', async () => {
  fakeClock();
  const { m, home, live, done } = messages();
  m.problem({ text: 'p1', actions: [{ label: 'Try again', run: () => {} }] });
  m.problem({ text: 'p2' });
  const [first, second] = live();
  first.querySelector('.icon-button').focus();
  first.querySelector('.icon-button').click();
  equal(second.contains(document.activeElement), true, 'to the message in its place');
  second.querySelector('.icon-button').click();
  equal(document.activeElement, home, 'then to the place');
  done();
});

test('a message leaving leaves focus outside it where it is: the place’s home isn’t asked', async () => {
  const clock = fakeClock();
  const host = h('div');
  const field = h('input', { type: 'text' });
  const row = h('button', null, 'A row');
  document.body.append(field, row, host);
  let asked = 0;
  // A place's home() may focus its list as it answers.
  const m = createMessages({ host, home: () => (asked++, row.focus(), row) });
  const done = atEnd(() => {
    m.stop();
    host.remove();
    field.remove();
    row.remove();
  });
  m.done({ text: 'tiny.safetensors is downloaded.' });
  field.focus();
  await clock.advance(LIFE);
  equal(m.shown.length, 0, 'it went');
  equal(document.activeElement, field, 'focus stays in the field being typed in');
  equal(asked, 0, 'the home wasn’t asked for');
  done();
});

test('an action that asks first keeps its message when the person said no, and takes it away when they went ahead', async () => {
  fakeClock();
  const { m, live, done } = messages();
  let answer = null;
  const ran = [];
  m.problem({ text: 'The file at that link isn’t this file.', actions: [{ label: 'Link anyway…', run: () => (ran.push('asked'), new Promise((r) => (answer = r))) }] });
  const b = live()[0].querySelector('.message-action');
  b.click();
  b.click();
  equal(ran.join(), 'asked', 'asked once while asking');
  equal(m.shown.length, 1, 'it stays while it asks');
  answer(false);
  await settled();
  equal(m.shown.length, 1, 'Cancel keeps the message and its offer');
  b.click();
  answer(true);
  await settled();
  equal(m.shown.length, 0, 'gone once it went ahead');
  done();
});

test('a message can be taken away by what showed it, waiting or shown', () => {
  fakeClock();
  const { m, done } = messages();
  const away = m.problem({ text: 'Model Grimoire isn’t responding. Check that it’s still running.' });
  equal(m.shown.length, 1);
  away();
  equal(m.shown.length, 0, 'taken away');
  const keep = [m.problem({ text: 'p1' }), m.problem({ text: 'p2' }), m.problem({ text: 'p3' })];
  const later = m.problem({ text: 'p4' });
  equal(m.waiting, 1, 'a fourth problem waits');
  later();
  equal(m.waiting, 0, 'and goes from the wait');
  keep.forEach((f) => f());
  equal(m.shown.length, 0);
  done();
});

test('an action runs once and takes its message away', () => {
  fakeClock();
  const { m, live, done } = messages();
  const ran = [];
  m.problem({ text: 'p', actions: [{ label: 'Try again', run: () => ran.push('again') }] });
  const b = live()[0].querySelector('.message-action');
  b.click();
  b.click();
  equal(ran.join(), 'again', 'once: the message is gone and takes no presses');
  equal(m.shown.length, 0);
  done();
});
