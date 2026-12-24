// What our functions in a page share.
const CONTROLS =
  'button,label,input,select,textarea,a[href],summary,[role=switch],[role=checkbox],[role=radio],[role=button],' +
  '[role=link],[role=option],[role=tab],[role=menuitem],[role=menuitemcheckbox],[role=menuitemradio]'
const EDITABLE = '[contenteditable=""],[contenteditable=true],[contenteditable=plaintext-only]'
const elementOf = (n) => (!n || n.nodeType === 1 ? n : n.parentElement || (n.parentNode && n.parentNode.host) || null)
// The one around it as it is drawn: a slotted child is in its slot.
const up = (n) => n.assignedSlot || n.parentElement || (n.parentNode && n.parentNode.host) || null
const within = (n, el) => {
  for (; n; n = up(n)) if (n === el) return true
  return false
}
const hostsOf = (el) => {
  const hosts = []
  for (let r = el.getRootNode(); r && r.host; r = r.host.getRootNode()) hosts.push(r.host)
  return hosts
}
const pause = (ms) => new Promise((r) => setTimeout(r, ms))
// A page that is not drawn draws no frames.
const frames = () =>
  Promise.race([new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))), pause(250)])
const hasArea = (r) => r.width * r.height >= 1
const shown = (el) => !el.checkVisibility || el.checkVisibility({ visibilityProperty: true })
// Its boxes: one a line for a link that wraps; those of its children when it has none itself.
const boxesOf = (el) => {
  if (shown(el)) {
    const own = Array.from(el.getClientRects()).filter(hasArea)
    if (own.length) return own
  }
  const inner = []
  for (const c of Array.from(el.querySelectorAll('*')).slice(0, 30)) {
    if (shown(c)) inner.push(...Array.from(c.getClientRects()).filter(hasArea))
    if (inner.length >= 4) break
  }
  return inner.length ? inner : wordsOf(el)
}
// `display: contents` leaves an element no box, but its text is there.
const wordsOf = (el) => {
  const s = getComputedStyle(el)
  if (s.display !== 'contents' || s.visibility !== 'visible') return []
  const range = el.ownerDocument.createRange()
  range.selectNodeContents(el)
  return Array.from(range.getClientRects()).filter(hasArea)
}
// Moved to where no scrolling leads, as a page does with an input that it draws itself.
const isAway = (el) => {
  const r = el.getBoundingClientRect()
  let [x, y] = [r.right, r.bottom]
  for (let n = up(el); n; n = up(n)) {
    x += n.scrollLeft
    y += n.scrollTop
    if (getComputedStyle(n).direction === 'rtl') x += n.scrollWidth - n.clientWidth
  }
  return x <= 0 || y <= 0
}
// What the pointer meets at a point: asked of the element's own root, which sees into a closed shadow root.
const hitAt = (el, x, y) => el.getRootNode().elementFromPoint(x, y)
const isOff = (el) => el.matches(':disabled') || !!el.closest('[aria-disabled="true"]')
const isPassword = (el) =>
  String(el.type || '').toLowerCase() === 'password' ||
  /\b(current|new)-password\b/i.test((el.getAttribute && el.getAttribute('autocomplete')) || '')
const ids = (list) => (list || '').split(/\s+/).filter(Boolean)
const tiny = (el) => {
  const s = getComputedStyle(el)
  const r = el.getBoundingClientRect()
  return +s.opacity === 0 || r.width <= 2 || r.height <= 2 || /rect\(0/.test(s.clip) || s.clipPath === 'inset(50%)'
}
const TOGGLES = 'input[type=checkbox],input[type=radio],input[type=file],[role=checkbox],[role=radio],[role=switch]'
// The one control beside a toggle that another element draws. Never for a button: the one beside it is another.
const beside = (el) => {
  const p = el.parentElement
  if (!p || !el.matches(TOGGLES)) return null
  const all = Array.from(p.querySelectorAll(CONTROLS)).filter((c) => c !== el && !c.contains(el))
  const outer = all.filter((c) => !all.some((o) => o !== c && o.contains(c)))
  return outer.length === 1 ? outer[0] : null
}
// What stands in for an input that is hidden or moved away: its label, what names it, or the one control beside it.
const standIn = (el) => {
  if (!el.matches('input,select,textarea,' + TOGGLES)) return null
  const doc = el.ownerDocument
  const all = [...Array.from(el.labels || []), ...ids(el.getAttribute('aria-labelledby')).map((id) => doc.getElementById(id))]
  const next = beside(el)
  if (next) all.push(next)
  return all.find((c) => c && !c.contains(doc.body) && boxesOf(c).length && !isAway(c)) || null
}
// The element's own control among what the pointer hits instead of it.
const ownControl = (el, hit) => {
  const t = elementOf(hit)
  if (!t) return null
  const doc = el.ownerDocument
  const ctl = t.closest(CONTROLS) || t
  if (Array.from(el.labels || []).some((l) => l.contains(t))) return ctl
  if (ids(el.getAttribute('aria-labelledby')).some((id) => (doc.getElementById(id) || { contains: () => false }).contains(t)))
    return ctl
  if (el.id && ['aria-labelledby', 'aria-controls', 'for'].some((a) => ids(ctl.getAttribute(a)).includes(el.id))) return ctl
  // A control around it that takes the pointer for all it holds.
  if (ctl !== el && ctl.contains(el) && ctl.matches(CONTROLS)) return ctl
  return tiny(el) && ctl === beside(el) ? ctl : null
}
// Whether a hit is the element: itself, in it as drawn, in its label, or, with a closed shadow root around it, what its host shows in it.
const holds = (el, hit, x, y) => {
  const e = elementOf(hit)
  const label = e && e.closest('label')
  if (label && e !== el && (label === el || label.control === el)) {
    // A link in a label goes elsewhere.
    const own = e.closest('a[href],button')
    return !own || own === el || !label.contains(own)
  }
  if (within(hit, el)) return true
  const hosts = hostsOf(el)
  if (!e || !hosts.some((h) => h.contains(e))) return false
  for (const under of el.getRootNode().elementsFromPoint(x, y)) {
    if (within(under, el)) return true
    if (!hosts.some((h) => h.contains(under))) return false
  }
  return false
}
const cut = (r, by) => {
  const c = {
    left: Math.max(r.left, by.left),
    top: Math.max(r.top, by.top),
    right: Math.min(r.right, by.right),
    bottom: Math.min(r.bottom, by.bottom),
  }
  c.width = Math.max(c.right - c.left, 0)
  c.height = Math.max(c.bottom - c.top, 0)
  return c
}
const view = () => ({ left: 0, top: 0, right: innerWidth, bottom: innerHeight })
// What the boxes around an element leave of one of its own to see.
const seenOf = (el, r) => {
  let c = cut(r, view())
  const root = el.ownerDocument.scrollingElement || el.ownerDocument.documentElement
  for (let a = el; a && a !== root; a = up(a)) {
    const s = getComputedStyle(a)
    if (a !== el && (s.overflowX !== 'visible' || s.overflowY !== 'visible') && a !== el.ownerDocument.body)
      c = cut(c, a.getBoundingClientRect())
    if (s.position === 'fixed') break
  }
  return c
}
// It keeps its place while what is under it scrolls, and leaves room beside it.
const isSticky = (hit, el) => {
  for (let n = elementOf(hit); n && !within(el, n); n = up(n)) {
    if (!/fixed|sticky/.test(getComputedStyle(n).position)) continue
    const r = cut(n.getBoundingClientRect(), view())
    return r.width * r.height < innerWidth * innerHeight * 0.8
  }
  return false
}
