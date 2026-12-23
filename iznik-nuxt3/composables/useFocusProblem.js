/**
 * A button refused because something is missing: take the member to it. Scrolls the field into
 * view, then focuses it, which also makes a screen reader say which field it is.
 */
export function focusProblem(el) {
  if (!el) return

  el.scrollIntoView?.({ block: 'center' })
  el.focus?.({ preventScroll: true })
}
