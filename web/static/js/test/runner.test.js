import { atEnd, equal, test, until } from './runner.js';

test('until waits for what it is asked; a wait that runs out fails, saying what it waited for', async () => {
  let asked = 0;
  await until(() => ++asked > 2);
  equal(asked, 3);
  const err = await until(() => false, 'the plan of the picks', 20).catch((e) => e);
  equal(err.message, 'timed out waiting for the plan of the picks');
});

// A test's leftovers are taken down when it ends (#289): the first of each
// pair leaves them, the second finds them gone.
let tookDown = 0;
test('a test may leave its mount to atEnd, which runs once', () => {
  const done = atEnd(() => tookDown++);
  done();
  atEnd(() => tookDown++);
});

test('what the test before left is taken down, each part once', () => {
  equal(tookDown, 2);
});
