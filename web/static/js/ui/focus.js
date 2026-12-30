// Focus never falls to the page (docs/frontend.md, "Accessibility"): when the
// focused control goes or hides, the one in its place takes it. Its ring
// shows once the keys are used.

// keepFocus runs change, which may remove or hide what has focus inside root,
// then gives focus to what is in its place: the element at the same index
// among root's focusable ones, else the one before, else fallback.
export function keepFocus(root, change, fallback = root) {
  const had = root.contains(document.activeElement) ? document.activeElement : null;
  const before = had ? focusables(root).indexOf(had) : -1;
  change();
  if (!had || (had.isConnected && !had.closest('[hidden], [inert]') && had.checkVisibility?.() !== false && document.activeElement === had)) return;
  const now = focusables(root);
  const next = now[Math.min(before, now.length - 1)] ?? fallback;
  next?.focus?.();
}

// backFromPage gives focus back to returnTo where it fell to the page (a
// press outside a menu or popover on something that takes no focus).
export function backFromPage(returnTo) {
  const fell = !document.activeElement || document.activeElement === document.body;
  if (fell && returnTo?.isConnected) returnTo.focus({ preventScroll: true });
}

export function focusables(root) {
  return [...root.querySelectorAll('button, [href], input, select, textarea, [tabindex]')].filter(
    (el) => !el.disabled && el.tabIndex >= 0 && !el.closest('[hidden], [inert]') && el.checkVisibility?.({ visibilityProperty: true }) !== false,
  );
}

// markKeyless puts is-keyless on doc's root until the first key that isn't
// a modifier alone (Ctrl with the wheel zooms), which takes the focus ring
// off (base.css): before any input Chrome counts focus a script gives as
// seen, so the row the app focuses on opening would show its ring and
// buttons to someone using the pointer. Once a key or the pointer has been used,
// the browser's own rule is right. Heard first, as the stage keeps its keys.
export function markKeyless(doc = document) {
  const root = doc.documentElement;
  root.classList.add('is-keyless');
  const onKey = (ev) => {
    if (['Control', 'Shift', 'Alt', 'AltGraph', 'Meta', 'CapsLock'].includes(ev.key)) return;
    root.classList.remove('is-keyless');
    doc.removeEventListener('keydown', onKey, true);
  };
  doc.addEventListener('keydown', onKey, true);
}
