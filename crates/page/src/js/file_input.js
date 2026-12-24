// The file input that an element is, names or holds, or a word for why there is none to use.
function (count) {
  let el = elementOf(this)
  if (!el.matches('input[type=file]')) {
    if (el.control && el.control.type === 'file') el = el.control
    else {
      const all = el.querySelectorAll('input[type=file]')
      if (all.length !== 1) return all.length ? 'several' : 'none'
      el = all[0]
    }
  }
  if (el.disabled) return 'disabled'
  return count > 1 && !el.multiple && !el.webkitdirectory ? 'single' : el
}
