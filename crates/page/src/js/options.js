// The options a combobox shows: the one that a text means, or with no text the names of all. `loose` takes
// also the only one that begins with it or has it.
function (text, loose) {
  const el = this
  const doc = el.ownerDocument
  const root = el.getRootNode()
  const around = el.closest('[role=combobox]') || el
  const named = [el, around].flatMap((n) => [...ids(n.getAttribute('aria-controls')), ...ids(n.getAttribute('aria-owns'))])
  const seen = (n) => n && boxesOf(n).length > 0
  let lists = named.map((id) => root.getElementById(id) || doc.getElementById(id)).filter(seen)
  if (!lists.length) lists = Array.from(doc.querySelectorAll('[role=listbox],[role=menu]')).filter(seen)
  const find = (n, what) => Array.from(n.querySelectorAll(what)).filter((o) => seen(o) && !isOff(o))
  let options = lists.flatMap((l) => find(l, '[role=option],[role=menuitem],[role=menuitemradio]'))
  if (!options.length) options = lists.flatMap((l) => find(l, 'li'))
  if (!options.length) options = find(doc, '[role=option]')
  const flat = (s) => (s || '').replace(/\s+/g, ' ').trim()
  const label = (o) => flat(o.getAttribute('aria-label') || o.innerText)
  if (text === null) return options.slice(0, 10).map(label)
  const want = flat(text).toLowerCase()
  const names = options.map((o) => [o, label(o).toLowerCase(), flat((o.innerText || '').split('\n')[0]).toLowerCase()])
  const exact = names.find(([o, all, first]) => all === want || first === want || o.getAttribute('data-value') === text)
  if (exact || !loose) return exact ? exact[0] : null
  for (const has of [(n) => n.startsWith(want), (n) => n.includes(want)]) {
    const some = names.filter(([, all]) => has(all))
    if (some.length === 1) return some[0][0]
    if (some.length) return null
  }
  return null
}
