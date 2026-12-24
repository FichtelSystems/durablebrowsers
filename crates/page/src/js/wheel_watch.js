// Notes the next turn of the wheel that reaches the page, and whether the page kept it for itself.
function () {
  const seen = { seen: false, taken: false }
  globalThis.wheel = seen
  const win = (this.ownerDocument || this).defaultView
  win.addEventListener('wheel', (e) => ((seen.seen = true), (seen.taken = e.defaultPrevented)), { once: true })
}
