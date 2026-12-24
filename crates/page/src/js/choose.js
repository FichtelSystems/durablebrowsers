// Chooses options of a select by value or label, as a person does: the others are left, input and change are
// sent. On an option it chooses that one. It answers before a page that change loads can take its place.
function (want) {
  const select = this.closest('select')
  if (!select) return { wrong: 'no select' }
  const options = Array.from(select.options)
  const label = (o) => o.label.trim()
  const same = (o, w) => label(o).toLowerCase() === w.trim().toLowerCase()
  const pick = want ? [] : [this]
  for (const w of want || []) {
    const o = options.find((o) => o.value === w) || options.find((o) => label(o) === w.trim()) || options.find((o) => same(o, w))
    if (!o) return { wrong: 'no option', want: w, have: options.slice(0, 30).map(label) }
    if (o.disabled || (o.parentElement.localName === 'optgroup' && o.parentElement.disabled)) return { wrong: 'disabled', want: label(o) }
    if (!pick.includes(o)) pick.push(o)
  }
  if (pick.length > 1 && !select.multiple) return { wrong: 'single' }
  const chosen = pick.map(label)
  for (const o of options) o.selected = pick.includes(o)
  globalThis.picked = pick
  select.dispatchEvent(new Event('input', { bubbles: true, composed: true }))
  select.dispatchEvent(new Event('change', { bubbles: true }))
  return { chosen }
}
