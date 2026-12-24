// Whether an element can be acted on, and where: `need` says what the action asks, `at` a point in its box,
// `many` how many places to answer with (what lies over its frame may cover the first).
async function (need, at, many) {
  const el = elementOf(this)
  if (!el || !el.isConnected) return { state: 'gone' }
  if (el.tagName === 'OPTION' && el.closest('select')) return { state: isOff(el) ? 'disabled' : 'option' }
  const drawn = boxesOf(el).length > 0
  let on = el
  if (!drawn || isAway(el)) {
    on = (need.hit || el.matches(TOGGLES) ? standIn(el) : null) || (drawn ? el : null)
    if (!on) return { state: 'hidden' }
  }
  if (need.enabled && isOff(el)) return { state: 'disabled' }
  // A list that is opened and not typed into is read-only as a field.
  const lists = el.matches('[role=combobox],[aria-haspopup=listbox]')
  if (need.editable && /^(INPUT|TEXTAREA)$/.test(el.tagName) && el.readOnly && !lists) return { state: 'readonly' }
  const middle = (r) => [(r.left + r.right) / 2, (r.top + r.bottom) / 2]
  const inView = ([x, y]) => x >= 0 && y >= 0 && x < innerWidth && y < innerHeight
  if (need.still) {
    const was = boxesOf(on)[0]
    await pause(30)
    await frames()
    const now = boxesOf(on)[0]
    if (!now) return { state: 'hidden' }
    const [a, b] = [middle(was || now), middle(now)]
    if (!was || Math.abs(a[0] - b[0]) + Math.abs(a[1] - b[1]) > 1) return { state: 'moving' }
  }
  const link = el.closest('a[href]')
  const see = (on) => {
    const boxes = boxesOf(on).slice(0, 8)
    if (!boxes.length) return { state: 'hidden' }
    const first = boxes[0]
    const out = {
      box: [first.left, first.top, first.width, first.height],
      link: link ? String(link.href) : '',
      draggable: !!el.closest('[draggable=true],a[href],img'),
    }
    let points = []
    if (at) {
      if (at.x < 0 || at.y < 0 || at.x >= first.width || at.y >= first.height) return { ...out, state: 'beside' }
      points = [[first.left + at.x, first.top + at.y]]
    } else {
      const seen = boxes.map((r) => seenOf(on, r)).filter(hasArea)
      if (need.part && seen.length) {
        const [r] = seen
        const parts = [0.5, 0.1, 0.9, 0.3, 0.7].map((f) => [(r.left + r.right) / 2, r.top + f * r.height])
        return { ...out, state: 'ok', points: parts.slice(0, many) }
      }
      if (need.thumb && el.matches('input[type=range]')) {
        // The knob, not the middle, is what a drag takes hold of.
        const [min, max] = [+(el.min || 0), +(el.max || 100)]
        const part = max > min ? (el.value - min) / (max - min) : 0
        const way = getComputedStyle(el).direction === 'rtl' ? 1 - part : part
        if (first.width >= first.height) points.push([first.left + 8 + way * (first.width - 16), middle(first)[1]])
      }
      points.push(...boxes.map(middle))
      points.push(...seen.map(middle))
      for (const r of seen)
        for (const fy of [0.5, 0.2, 0.8])
          for (const fx of [0.5, 0.2, 0.8, 0.05, 0.95]) points.push([r.left + fx * r.width, r.top + fy * r.height])
    }
    if (!need.hit) return { ...out, state: inView(points[0]) ? 'ok' : 'outside', points: points.slice(0, 1) }
    const good = []
    let over = null
    let via = false
    for (const p of points.filter(inView)) {
      const hit = hitAt(on, p[0], p[1])
      if (!hit) continue
      if (holds(on, hit, p[0], p[1])) good.push(p)
      else if (!over) over = [p, hit]
      if (good.length >= many) break
    }
    if (!good.length && over && on === el && ownControl(el, over[1])) {
      good.push(over[0])
      via = true
    }
    if (good.length) return { ...out, state: 'ok', points: good, via: via || on !== el }
    if (!over || !(at || boxes.some((r) => hasArea(seenOf(on, r))))) return { ...out, state: 'outside', points: points.slice(0, 1) }
    const [p, hit] = over
    if (within(on, elementOf(hit)) && getComputedStyle(on).pointerEvents === 'none') return { ...out, state: 'untouchable' }
    return { ...out, state: 'covered', points: [p], sticky: isSticky(hit, on) }
  }
  const own = see(on)
  // One that is kept for screen readers has a point somewhere, and its label is what is seen.
  if (need.hit && !at && own.state !== 'ok' && on === el && el.matches(TOGGLES) && tiny(el)) {
    const other = standIn(el)
    const by = other && see(other)
    if (by && by.state === 'ok') return by
  }
  return own
}
