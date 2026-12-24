// Runs on a field in our own world. Everything is in one turn of the page: only what the focus and the typing
// wake of its scripts runs in between.
function (text, origin, type, told, id) {
  const wrong = () => {
    if (String(self.origin) !== origin || this.ownerDocument !== document) return 'origin'
    if (String(this.type || '').toLowerCase() !== type) return 'type'
    return ''
  }
  if (wrong()) return {done: wrong()}
  this.focus()
  if (wrong()) return {done: wrong()}
  if (this.getRootNode().activeElement !== this) return {done: 'focus'}
  // Where a look at the page's fields does not come by itself: a closed shadow root.
  const root = this.getRootNode()
  ;(globalThis.durablebrowsersRoots ??= new Set()).add(root)
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
  try { this.select() } catch {}
  if (this.value !== '' && (this.selectionStart === null || this.selectionEnd - this.selectionStart !== this.value.length)) set.call(this, '')
  let typed = false
  try { typed = document.execCommand('insertText', false, text) } catch {}
  if (!typed) {
    set.call(this, text)
    this.dispatchEvent(new InputEvent('input', {bubbles: true, inputType: 'insertText'}))
    this.dispatchEvent(new Event('change', {bubbles: true}))
  }
  const kept = this.value
  // Dots are no secret, until the page shows the field as text or puts another in its place.
  const texts = [text, kept].filter((t) => t !== '')
  let shown = type !== 'password'
  const look = (again) => {
    const fields = [this, ...document.querySelectorAll('input:not([type=password]), textarea')]
    const now = type !== 'password' || fields.some((f) => f.type !== 'password' && texts.includes(f.value) && f.checkVisibility({visibilityProperty: true}))
    if (now !== shown || again) globalThis[told](`${id} ${(shown = now) ? 'shown' : 'hidden'}`)
  }
  if (type === 'password') {
    const changes = {subtree: true, childList: true, attributes: true, attributeFilter: ['type', 'hidden', 'class', 'style']}
    for (const at of new Set([document, root])) new MutationObserver(() => look(false)).observe(at, changes)
    look(false)
  }
  // Going back may bring the document back with all it holds.
  addEventListener('pageshow', (e) => { if (e.persisted) look(true) })
  return {done: 'ok', kept: kept === text ? null : kept, cut: this.maxLength > 0 && text.length > this.maxLength && kept.length <= this.maxLength}
}
