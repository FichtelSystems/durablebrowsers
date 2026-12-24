// What takes the focus for an element: itself, its label's control, the first in it that does, or what it is in.
function () {
  const el = elementOf(this)
  const all = 'input,textarea,select,button,a[href],summary,iframe,[tabindex],' + EDITABLE
  const takes = (n) => n && n.matches(all) && !n.matches(':disabled') && shown(n)
  if (takes(el)) return el
  if (el.isContentEditable) return el.closest(EDITABLE)
  if (takes(el.control)) return el.control
  return Array.from(el.querySelectorAll(all)).find(takes) || el.closest(all)
}
