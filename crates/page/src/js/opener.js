// The control that shows what a hidden element is in.
function () {
  const el = elementOf(this)
  const doc = el.ownerDocument
  const usable = (b) => b && boxesOf(b).length && !within(el, b)
  for (let n = el; n && n !== doc.body; n = up(n)) {
    if (n.localName === 'details' && !n.open) {
      const s = n.querySelector('summary')
      if (usable(s)) return s
    }
    if (n.id) {
      const id = CSS.escape(n.id)
      const b = Array.from(
        doc.querySelectorAll(`[aria-controls~="${id}"],[data-bs-target="#${id}"],[data-target="#${id}"],[popovertarget="${id}"],a[href="#${id}"]`),
      ).find(usable)
      if (b) return b
    }
    const by = ids(n.getAttribute('aria-labelledby')).map((id) => doc.getElementById(id)).find((b) => b && b.matches('button,[role=button],[role=tab]') && usable(b))
    if (by) return by
    const before = n.previousElementSibling
    const b = before && (before.matches('[aria-expanded=false],[aria-haspopup]') ? before : before.querySelector('[aria-expanded=false],[aria-haspopup]'))
    if (usable(b)) return b
  }
  return null
}
