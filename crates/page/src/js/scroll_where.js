// Where the box is that scrolls an element in a direction: the nearest one that can still move that way, else
// the nearest that scrolls at all, else the page. The `first` look chooses it, the later ones read the same.
// `by` scrolls it, for a page that swallows the wheel.
function (dir, first, by) {
  const doc = this.ownerDocument || document
  const root = doc.scrollingElement || doc.documentElement
  const upright = dir === 'up' || dir === 'down'
  const back = dir === 'up' || dir === 'left'
  const read = (n) =>
    upright
      ? { at: Math.round(n.scrollTop), max: Math.round(n.scrollHeight - n.clientHeight), page: n === root }
      : { at: Math.round(n.scrollLeft), max: Math.round(n.scrollWidth - n.clientWidth), page: n === root }
  if (first) {
    const boxes = []
    for (let n = this.nodeType === 1 ? this : root; n && n !== root; n = up(n)) {
      const s = getComputedStyle(n)
      if (/(auto|scroll|overlay)/.test(upright ? s.overflowY : s.overflowX) && read(n).max > 0) boxes.push(n)
    }
    boxes.push(root)
    const moves = (s) => (back ? s.at > 0 : s.at < s.max)
    globalThis.scrolls = boxes.find((n) => moves(read(n))) || boxes[0]
  }
  if (by) globalThis.scrolls.scrollBy({ [upright ? 'top' : 'left']: by, behavior: 'instant' })
  return read(globalThis.scrolls)
}
