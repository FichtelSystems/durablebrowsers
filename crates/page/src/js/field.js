// The field that an element is, names or holds. `typed` asks for one that takes text.
function (typed) {
  const el = elementOf(this)
  const real = (n) =>
    n &&
    n.matches('input:not([type=hidden]),textarea,select,' + EDITABLE) &&
    !(typed && n.matches('select,[type=checkbox],[type=radio],[type=button],[type=submit],[type=reset],[type=image],[type=file]'))
  if (real(el)) return el
  if (el.isContentEditable) return el.closest(EDITABLE)
  if (!typed && el.matches(TOGGLES + ',[role=menuitemcheckbox],[role=menuitemradio],[aria-pressed]')) return el
  if (real(el.control)) return el.control
  const inside = Array.from(el.querySelectorAll('*')).filter((n) => real(n) && (boxesOf(n).length || standIn(n)))
  return inside.length === 1 ? inside[0] : null
}
