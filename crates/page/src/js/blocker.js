// What is in the way at a point of an element: the dialog, banner or other part of the page it belongs to.
function (x, y) {
  const el = elementOf(this)
  const modal = Array.from(el.ownerDocument.querySelectorAll('dialog:modal')).pop()
  if (modal && !modal.contains(el)) return modal
  const t = elementOf(hitAt(el, x, y))
  if (!t || within(t, el)) return null
  const part = t.closest(
    'dialog,[role=dialog],[role=alertdialog],[aria-modal=true],[role=banner],[role=region],[role=navigation],[role=menu],[role=listbox],[role=tooltip],header,footer,nav,aside',
  )
  if (part && !part.contains(el)) return part
  const control = t.closest(CONTROLS)
  return control && !control.contains(el) ? control : t
}
