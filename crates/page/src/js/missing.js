// The first field of a disabled button's form that is still to be filled in.
function () {
  const el = elementOf(this)
  const form = el.form || el.closest('form,fieldset,[role=form]')
  if (!form) return null
  return Array.from(form.querySelectorAll('input:invalid,select:invalid,textarea:invalid')).find((f) => boxesOf(f).length && !isOff(f)) || null
}
