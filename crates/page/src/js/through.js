// On the element that holds a frame: where points of the frame are in the page around it, and whether the
// pointer gets through to them there. `inner` is the place in the element's own box, for a scroll to it.
async function (points, box, need) {
  const el = this
  if (!el.isConnected) return { state: 'gone' }
  const corner = () => {
    const r = el.getBoundingClientRect()
    const s = getComputedStyle(el)
    const kx = r.width / (el.offsetWidth || r.width || 1)
    const ky = r.height / (el.offsetHeight || r.height || 1)
    const left = r.left + (el.clientLeft + parseFloat(s.paddingLeft)) * kx
    const top = r.top + (el.clientTop + parseFloat(s.paddingTop)) * ky
    return { left, top, kx, ky, r }
  }
  if (need.still) {
    const was = corner()
    await frames()
    const now = corner()
    if (Math.abs(was.left - now.left) + Math.abs(was.top - now.top) > 1) return { state: 'moving' }
  }
  const { left, top, kx, ky, r } = corner()
  const inner = (p) => [p[0] - r.left, p[1] - r.top]
  const out = { box: [left + box[0] * kx, top + box[1] * ky, box[2] * kx, box[3] * ky] }
  const places = points.map(([x, y]) => [left + x * kx, top + y * ky])
  const good = []
  let over = null
  for (const p of places) {
    if (p[0] < 0 || p[1] < 0 || p[0] >= innerWidth || p[1] >= innerHeight) continue
    const hit = need.hit ? hitAt(el, p[0], p[1]) : el
    if (hit && within(hit, el)) good.push(p)
    else if (hit && !over) over = [p, hit]
  }
  if (good.length) return { ...out, state: 'ok', points: good }
  if (!over) return { ...out, state: 'outside', points: places.slice(0, 1), inner: inner(places[0]) }
  return { ...out, state: 'covered', points: [over[0]], inner: inner(over[0]), sticky: isSticky(over[1], el) }
}
