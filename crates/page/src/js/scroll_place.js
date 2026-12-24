// Scrolls what is around a frame so that a point of its box comes to a part of the view's height.
function (y, part) {
  let n = this.parentElement
  const root = document.scrollingElement || document.documentElement
  for (; n && n !== root; n = n.parentElement)
    if (/(auto|scroll)/.test(getComputedStyle(n).overflowY) && n.scrollHeight > n.clientHeight) break
  const box = n && n !== root ? n.getBoundingClientRect() : { top: 0, height: innerHeight }
  ;(n || root).scrollBy({ top: this.getBoundingClientRect().top + y - (box.top + box.height * part), behavior: 'instant' })
}
