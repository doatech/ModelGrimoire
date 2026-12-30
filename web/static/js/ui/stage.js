// The one stage (docs/frontend.md, "The stage"): Search, every dialog and
// the picture large are shown in one modal <dialog>, one at a time, one
// opened from another taking its place while the one under it waits. The
// page behind is inert, its ::backdrop the scrim, focus is held in what is
// on top and given back where it was when the stage closes. A dialog or
// Search fades in with the scrim (motion.css), usable at once; what it shows
// is gone from the stage at once, the last but the picture large fading out
// with the scrim where it was (motion.js, leave). Level 1 (menus, popovers, tooltips) are popovers, put
// inside the stage while it is open, else in the page's layers host. A key
// held down presses no button of what its first press opened.

import { focusables } from './focus.js';
import { leave } from './motion.js';

let stage = null;
let host = null;
const stack = []; // {content, returnTo, focusIn, onClose}
const listeners = new Set();
const closers = new Set();
let stop = () => {};
// What the browser presses for Enter or Space.
const PRESSED = 'button, input[type="checkbox"], input[type="radio"]';

// initStage takes the stage's <dialog> and the layers' host. It answers a
// function that lets go of both (a test's page).
export function initStage(dialogEl, hostEl) {
  stop();
  stage = dialogEl;
  host = hostEl;
  // Esc closes what is on top; the stage stays open while others wait.
  const onCancel = (ev) => {
    ev.preventDefault();
    dismissTop();
  };
  // A click on the scrim is Esc: the press and the release both outside
  // what is on top, with no menu open (that click only closes the menu, as
  // Esc would). A press in a field and a release outside closes nothing.
  let pressedOut = false;
  const onDown = (ev) => {
    pressedOut = stage.open && outside(ev) && !stage.querySelector('.menu:popover-open, .popover:popover-open');
  };
  const onClick = (ev) => {
    const was = pressedOut;
    pressedOut = false;
    if (was && outside(ev)) dismissTop();
  };
  // Tab goes round what is on top, never out to the browser's own parts.
  // Keys pressed on the stage don't reach the frame's keys.
  const onKey = (ev) => {
    // Esc is heard here rather than as the dialog's cancel, which Chrome
    // holds back when Esc comes twice with nothing pressed between.
    if (ev.key === 'Escape' && !ev.defaultPrevented) {
      ev.preventDefault();
      dismissTop();
    }
    if (ev.key === 'Tab' && !ev.defaultPrevented) {
      const top = stack.at(-1)?.content;
      const f = top ? focusables(top) : [];
      if (f.length) {
        const i = f.indexOf(document.activeElement);
        if (ev.shiftKey && i <= 0) {
          ev.preventDefault();
          f.at(-1).focus();
        } else if (!ev.shiftKey && (i === f.length - 1 || i < 0)) {
          ev.preventDefault();
          f[0].focus();
        }
      }
    }
    ev.stopPropagation();
  };
  // A key held down presses once. The Enter or Space that opens a dialog, a
  // menu, a popover or a sheet goes on repeating with focus on a button of
  // what it opened, and the browser's press for a repeat would answer what
  // the first one asked: it is held back, for the whole page and heard
  // first. A handler that acts on a keydown itself (a menu's item, a
  // dialog's field) leaves a repeat alone in the same way.
  const onHeld = (ev) => {
    if (ev.repeat && (ev.key === 'Enter' || ev.key === ' ') && ev.target.matches?.(PRESSED)) ev.preventDefault();
  };
  stage.addEventListener('cancel', onCancel);
  addEventListener('pointerdown', onDown, true);
  addEventListener('keydown', onHeld, true);
  stage.addEventListener('click', onClick);
  stage.addEventListener('keydown', onKey);
  const was = stage;
  stop = () => {
    was.removeEventListener('cancel', onCancel);
    removeEventListener('pointerdown', onDown, true);
    removeEventListener('keydown', onHeld, true);
    was.removeEventListener('click', onClick);
    was.removeEventListener('keydown', onKey);
    while (stack.length) close(stack.at(-1));
    if (stage === was) stage = host = null;
    stop = () => {};
  };
  return stop;
}

// layerHost is where a popover goes now: inside the stage while it is open,
// as the page outside is inert.
export const layerHost = () => (stage?.open ? stage : host ?? document.body);

export const stageOpen = () => stack.length > 0;

// onStage hears the stage open and close (messages wait under the scrim).
export function onStage(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

const tell = () => {
  for (const fn of [...listeners]) fn(stack.length > 0);
};

// beforeStage(fn) has fn run as the stage first opens, before what has
// focus is taken as where to give it back: a sheet that is out is put away
// first, as Esc would, so focus comes back to what opened it.
export function beforeStage(fn) {
  closers.add(fn);
  return () => closers.delete(fn);
}

// show puts content on the stage, over whatever is there. leaving is
// told just before it goes, while it is still where it was. focus is the
// element to focus first, else the first that takes it. It answers close().
export function show(content, { focus = null, leaving = () => {}, onClose = () => {}, returnTo } = {}) {
  if (!stage) throw new Error('stage: initStage first');
  const first = stack.length === 0;
  if (first) for (const fn of [...closers]) fn();
  returnTo ??= document.activeElement;
  const below = stack.at(-1);
  if (below) {
    below.focusIn = document.activeElement;
    below.content.hidden = true;
  }
  const entry = { content, returnTo, around: ancestors(returnTo), leaving, onClose };
  stack.push(entry);
  stage.append(content);
  if (first) {
    stage.showModal();
    // What floats in the page closes: the page is inert behind the stage.
    for (const p of host?.querySelectorAll(':popover-open') ?? []) p.hidePopover();
    tell();
  }
  fit(content);
  focusWhenDrawn(entry, focus ?? focusables(content)[0]);
  return () => close(entry);
}

// focusWhenDrawn focuses el. A stage opened again soon after it closed can
// be left a few frames with no box (Chrome), and a focus then is lost: it is
// given again each frame until it takes, while the entry is on top and
// nothing else took focus meanwhile.
function focusWhenDrawn(entry, el, frames = 30) {
  el?.focus();
  const was = document.activeElement;
  if (!el || was === el || frames === 0) return;
  requestAnimationFrame(() => {
    if (stack.at(-1) === entry && el.isConnected && document.activeElement === was) focusWhenDrawn(entry, el, frames - 1);
  });
}

// One too tall to sit 96 below the panel's top sits 64 clear.
function fit(content) {
  stage.classList.toggle('is-tall', 104 + content.offsetHeight > innerHeight - 64);
}

// ancestors lists what el sat in when the stage opened, nearest first, so
// focus can be given to the one in its place if el has gone by its close.
function ancestors(el) {
  const up = [];
  for (let p = el?.parentElement; p && p !== document.body; p = p.parentElement) up.push(p);
  return up;
}

// giveBack returns focus to what opened the dialog; one its answer hid
// hands it to the nearest control still shown, and one its answer took away
// (a list or sidebar drawn again without it) to the first control shown in
// the nearest of what held it that is still in the page: never the page.
function giveBack(el, around = ancestors(el)) {
  if (!el) return;
  if (el.isConnected) {
    el.focus({ preventScroll: true });
    if (document.activeElement === el) return;
  }
  for (const p of el.isConnected ? ancestors(el) : around.filter((a) => a.isConnected)) {
    const shown = focusables(p)[0];
    if (shown) return shown.focus({ preventScroll: true });
  }
}

function close(entry) {
  const i = stack.indexOf(entry);
  if (i < 0) return;
  stack.splice(i, 1);
  entry.leaving();
  // The last to go fades out with its scrim; one going back to the one under
  // it goes at once, and so does the picture large, which came at once.
  if (stack.length === 0 && !entry.content.matches('.picture-large')) leave(entry.content, { scrim: getComputedStyle(stage, '::backdrop').backgroundColor });
  else entry.content.remove();
  if (stack.length === 0) {
    stage.classList.remove('is-tall');
    stage.close();
    tell();
    giveBack(entry.returnTo, entry.around);
  } else if (i === stack.length) {
    const back = stack.at(-1);
    back.content.hidden = false;
    fit(back.content);
    // Where focus was, or the control nearest it when that can't take it
    // now; one gone, the first there.
    if (back.focusIn?.isConnected) giveBack(back.focusIn);
    if (!back.content.contains(document.activeElement)) focusables(back.content)[0]?.focus();
  }
  entry.onClose();
}

// outside: the pointer on the scrim, not on what is on top or a popover.
function outside(ev) {
  const top = stack.at(-1)?.content;
  if (!top || ev.target !== stage) return false;
  const r = top.getBoundingClientRect();
  return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
}

// dismissTop is Esc and a click on the scrim: it closes what is on top
// unless that holds it back, by preventDefault on the 'dismiss' event it is
// sent.
export function dismissTop() {
  const top = stack.at(-1);
  if (top && top.content.dispatchEvent(new Event('dismiss', { cancelable: true }))) close(top);
}

export function closeTop() {
  const top = stack.at(-1);
  if (top) close(top);
}
