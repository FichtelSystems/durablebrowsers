// Brings an element, or what stands in for it, into view inside everything that scrolls around it.
function (block) {
  const el = elementOf(this)
  const on = boxesOf(el).length && !isAway(el) ? el : standIn(el) || el
  // Text alone, without a box of its own, comes into view with what it is in.
  const it = shown(on) && on.getClientRects().length ? on : on.querySelector('*') || (boxesOf(on).length && up(on)) || on
  it.scrollIntoView({ block, inline: 'nearest', behavior: 'instant' })
}
