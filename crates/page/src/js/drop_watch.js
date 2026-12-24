// What a drag did to what was dragged and to its target, when `onto` says that one was noted. The `first`
// look keeps how they were, a later one compares: the rest of the page may change by itself.
function (first, onto) {
  const el = elementOf(this)
  const doc = el.ownerDocument
  const VALUED = 'input,select,textarea,[aria-valuenow]'
  const sum = () => {
    let h = 0
    let n = 0
    const w = doc.createTreeWalker(doc.documentElement, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT)
    for (let x = w.currentNode; x && n < 200000; x = w.nextNode(), n++) {
      const s = x.nodeType === 3 ? x.data : x.nodeName
      for (let i = 0; i < s.length; i++) h = (Math.imul(h, 31) + s.charCodeAt(i)) | 0
      h = (Math.imul(h, 31) + 7) | 0
    }
    return h
  }
  const value = (e) => (e.type === 'password' ? '' : (e.getAttribute('aria-valuenow') ?? String(e.value ?? '')))
  const valuesOf = (list) => list.slice(0, 500).map(value).join('\n')
  const all = () => valuesOf(Array.from(doc.querySelectorAll(VALUED)))
  const own = (e) => valuesOf([e.closest(VALUED), ...e.querySelectorAll(VALUED)].filter(Boolean))
  const place = (e) => {
    const r = e.getBoundingClientRect()
    const p = e.parentElement ? e.parentElement.getBoundingClientRect() : { left: 0, top: 0 }
    return [Math.round(r.left - p.left), Math.round(r.top - p.top)]
  }
  const keep = (e) => ({
    e,
    parent: e.parentElement,
    siblings: e.parentElement ? Array.from(e.parentElement.children) : [e],
    near: [e.previousElementSibling, e.nextElementSibling].filter(Boolean).map((n) => [n, place(n)]),
    place: place(e),
    values: own(e),
    count: e.childElementCount,
  })
  // Its order among those that were beside it, whatever came or went between them.
  const sorted = (was) => {
    if (!was.e.isConnected) return false
    if (was.e.parentElement !== was.parent) return true
    const known = new Set(was.siblings)
    const now = was.parent ? Array.from(was.parent.children).filter((c) => known.has(c)) : [was.e]
    const still = new Set(now)
    return now.indexOf(was.e) !== was.siblings.filter((c) => still.has(c)).indexOf(was.e)
  }
  const way = (e, from) => {
    const to = place(e)
    return `${to[0] - from[0]},${to[1] - from[1]}`
  }
  // It went another way than what is beside it: a page that is laid out anew moves them together.
  const moved = (was) => {
    if (!was.e.isConnected) return false
    const went = way(was.e, was.place)
    return went !== '0,0' && was.near.every(([n, from]) => n.parentElement !== was.parent || way(n, from) !== went)
  }
  if (first) {
    const target = onto ? globalThis.onto : null
    const was = { dropped: false, sum: sum(), all: all(), source: keep(el), target: target && target !== el ? keep(target) : null }
    globalThis.drop = was
    doc.defaultView.addEventListener('drop', () => (was.dropped = true), { capture: true, once: true })
    return null
  }
  const was = globalThis.drop
  if (!was) return null
  const { source, target } = was
  const slider = el.closest('input[type=range],[aria-valuenow]')
  const there = target && target.e.isConnected
  return {
    dropped: was.dropped,
    valued: el.isConnected && own(el) !== source.values,
    value: slider ? value(slider) : '',
    sorted: sorted(source),
    moved: moved(source),
    place: el.isConnected ? place(el) : [],
    filled: !!there && (sorted(target) || target.e.childElementCount !== target.count || own(target.e) !== target.values),
    gone: !el.isConnected,
    changed: sum() !== was.sum || all() !== was.all,
  }
}
