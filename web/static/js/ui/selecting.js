// Selecting doesn't fight the screen (docs/design.md, "Visual language"):
// a drag that ends selecting text in a .selectable container isn't
// also a click on what it ended on, a link or a clickable row.

const DRAG = 4;

// keepSelecting holds back such a click; it returns a function that stops.
export function keepSelecting(target = globalThis.document) {
  let down = null;
  const onDown = (ev) => {
    down = { x: ev.clientX, y: ev.clientY };
  };
  const onClick = (ev) => {
    const d = down;
    down = null;
    if (!d || ev.detail === 0 || getSelection().isCollapsed) return;
    if (Math.hypot(ev.clientX - d.x, ev.clientY - d.y) < DRAG) return;
    if (!ev.target.closest?.('.selectable')) return;
    ev.preventDefault();
    ev.stopPropagation();
  };
  target.addEventListener('pointerdown', onDown, true);
  target.addEventListener('click', onClick, true);
  return () => {
    target.removeEventListener('pointerdown', onDown, true);
    target.removeEventListener('click', onClick, true);
  };
}
