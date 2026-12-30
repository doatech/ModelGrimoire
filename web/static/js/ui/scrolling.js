// A pane's scrollbar thumb shows while it scrolls (docs/design.md, "Motion"):
// the wheel shows it through :hover, but a key, a drag of the thumb or a
// jump to the cursor scrolls a pane the pointer may not be over. Each pane
// that scrolls is is-scrolling until it has rested a moment.

export const REST = 600;

// showScrolling marks the panes that scroll under target; it returns a
// function that stops.
export function showScrolling(target = globalThis.document, rest = REST) {
  const timers = new Map();
  const onScroll = (ev) => {
    const el = ev.target;
    if (!(el instanceof Element)) return;
    clearTimeout(timers.get(el));
    el.classList.add('is-scrolling');
    timers.set(
      el,
      setTimeout(() => {
        timers.delete(el);
        el.classList.remove('is-scrolling');
      }, rest),
    );
  };
  target.addEventListener('scroll', onScroll, { capture: true, passive: true });
  return () => {
    target.removeEventListener('scroll', onScroll, { capture: true });
    for (const [el, t] of timers) {
      clearTimeout(t);
      el.classList.remove('is-scrolling');
    }
    timers.clear();
  };
}
