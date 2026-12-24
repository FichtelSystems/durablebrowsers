// The control that takes the pointer for an element at a point.
function (x, y) {
  const el = elementOf(this)
  if (!boxesOf(el).length) return standIn(el)
  const t = elementOf(hitAt(el, x, y))
  return t && ownControl(el, t)
}
