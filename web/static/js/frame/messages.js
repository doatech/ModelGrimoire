// Messages (docs/design.md, "Components", Messages; docs/frontend.md, "The
// stage"): in the page, at the panel's bottom right, newest at the foot, at
// most three. A problem stays until it is closed, and a fourth waits while
// three problems show; something finished leaves after --message-life, its
// time held while the pointer is over it or focus is in it, and gives its
// place to a fourth. While the stage is open they wait under the scrim,
// inert, their time held, and a new one waits until it closes. A problem is
// read out assertively, the rest politely. A small thing the person did gets
// no message: the control answers.

import { h } from '../core/dom.js';
import { button, iconButton } from '../ui/button.js';
import { focusables, keepFocus } from '../ui/focus.js';
import { stateShape } from '../ui/states.js';

export const MAX = 3;
export const LIFE = 6000; // --message-life
export const FADE = 160; // --duration-base: a message leaving fades out

// createMessages({host, say, sayProblem, stageOpen, onStage, life, home})
//   host: the messages' element in the page
//   say(text), sayProblem(text): the polite and the assertive live regions
//   stageOpen(), onStage(fn): the stage, open now and opening or closing
//   home(): where focus goes when the last message with it goes
// It answers {problem, done, clear, shown, waiting}; problem and done answer
// a function that takes their message away.
export function createMessages({ host, say = () => {}, sayProblem = () => {}, stageOpen = () => false, onStage = () => () => {}, life = LIFE, home = () => null }) {
  host.classList.add('messages');
  host.setAttribute('role', 'region');
  host.setAttribute('aria-label', 'Messages');
  const shown = []; // {node, problem, text, acts, timer, left, started, hover, asking}
  const waiting = [];
  let paused = stageOpen();

  const holding = (m) => m.hover || m.node.contains(document.activeElement);
  const arm = (m) => {
    if (m.problem || paused || m.timer !== null || holding(m)) return;
    m.started = Date.now();
    m.timer = setTimeout(() => dismiss(m), m.left);
  };
  const disarm = (m) => {
    if (m.timer === null) return;
    clearTimeout(m.timer);
    m.timer = null;
    m.left = Math.max(1000, m.left - (Date.now() - m.started));
  };

  function dismiss(m) {
    const i = shown.indexOf(m);
    if (i < 0) return;
    disarm(m);
    shown.splice(i, 1);
    // It fades where it is, taking no more presses; focus in it goes to the
    // message in its place, else to the place's home, never to the page.
    // The home is asked for only then: a place's home() may move focus
    // itself, and focus anywhere else stays where the person put it.
    const toHome = { focus: () => (home() ?? focusables(document.body).find((f) => !host.contains(f)))?.focus() };
    keepFocus(host, () => {
      m.node.classList.add('is-leaving');
      m.node.inert = true;
    }, toHome);
    setTimeout(() => m.node.remove(), FADE);
    pump();
  }

  function place(spec) {
    const m = { spec, problem: spec.problem, text: spec.text, acts: spec.actions.length > 0, timer: null, left: life, started: 0, hover: false, node: null };
    const acts = spec.actions.map((a, k) => button(a.label, {
      kind: m.problem ? (k === 0 ? 'chosen' : 'ghost') : 'pill',
      small: true,
      class: 'message-action',
      // An action that asks first (Link anyway…) answers a promise of
      // whether it went ahead: false keeps the message and its offer, as a
      // dialog's action does; anything else takes it away.
      onclick: () => {
        if (!shown.includes(m) || m.asking) return; // leaving, or asking: it took its press
        const r = a.run();
        if (typeof r?.then !== 'function') {
          if (r !== false) dismiss(m);
          return;
        }
        m.asking = true;
        r.then((v) => v !== false, () => true).then((went) => {
          m.asking = false;
          if (went) dismiss(m);
        });
      },
    }));
    const words = h('span', { class: 'message-text selectable' }, spec.text);
    m.node = m.problem
      ? h('div', { class: 'message message-problem', role: 'alert' },
        stateShape('needs-you'),
        h('div', { class: 'message-body' }, words, h('div', { class: 'message-actions' }, acts)),
        iconButton('close', 'Close', { small: true, onclick: () => dismiss(m) }))
      : h('div', { class: 'message', role: 'status' }, stateShape('done'), words, acts.slice(0, 1));
    m.node.addEventListener('pointerenter', () => {
      m.hover = true;
      disarm(m);
    });
    m.node.addEventListener('pointerleave', () => {
      m.hover = false;
      arm(m);
    });
    m.node.addEventListener('focusin', () => disarm(m));
    m.node.addEventListener('focusout', (ev) => {
      if (!m.node.contains(ev.relatedTarget)) queueMicrotask(() => arm(m));
    });
    shown.push(m);
    host.append(m.node);
    (m.problem ? sayProblem : say)(spec.text);
    arm(m);
  }

  // pump shows what waits while there is room, or a finished one to give
  // its place.
  function pump() {
    while (waiting.length && !paused) {
      if (shown.length >= MAX) {
        const done = shown.find((m) => !m.problem);
        if (!done) return; // three problems: the next waits
        dismiss(done);
        continue;
      }
      place(waiting.shift());
    }
  }

  const add = (spec) => {
    // The same words as one showing, with nothing to press on either,
    // start that one's time again rather than stack a second under it; they
    // are read out again. With an action each is its own: an Undo undoes
    // its own move.
    const same = !spec.actions.length && shown.find((m) => !m.acts && m.text === spec.text && m.problem === spec.problem);
    if (same) {
      disarm(same);
      same.left = life;
      arm(same);
      (spec.problem ? sayProblem : say)(spec.text);
      return () => dismiss(same);
    }
    waiting.push(spec);
    pump();
    // It answers a function that takes it away, waiting or shown, for what
    // the page says while it lasts (the app not answering).
    return () => {
      const i = waiting.indexOf(spec);
      if (i >= 0) waiting.splice(i, 1);
      const m = shown.find((x) => x.spec === spec);
      if (m) dismiss(m);
    };
  };

  const off = onStage((open) => {
    paused = open;
    host.inert = open;
    if (open) shown.forEach(disarm);
    else {
      shown.forEach(arm);
      pump();
    }
  });
  host.inert = paused;

  return {
    // problem shows what went wrong and what can be done: {text, actions:
    // [{label, run}]}, the first chosen (Try again), the rest ghosts.
    problem: ({ text, actions = [] }) => add({ problem: true, text, actions }),
    // done says something finished: {text, action: {label, run}} (Undo,
    // Show).
    done: ({ text, action = null }) => add({ problem: false, text, actions: action ? [action] : [] }),
    clear() {
      waiting.length = 0;
      [...shown].forEach(dismiss);
    },
    get shown() {
      return shown.map((m) => m.text);
    },
    get waiting() {
      return waiting.length;
    },
    stop() {
      off();
      for (const m of shown) disarm(m);
    },
  };
}
