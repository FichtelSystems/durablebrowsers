// Selects all that a field holds, so that typed text replaces it, or puts the caret behind it.
function (all) {
  if (typeof this.select === 'function') {
    if (all) return this.select()
    // An email or a number field has no places in its text.
    try {
      this.setSelectionRange(this.value.length, this.value.length)
    } catch {}
    return
  }
  const doc = this.ownerDocument
  const range = doc.createRange()
  range.selectNodeContents(this)
  if (!all) range.collapse(false)
  const selection = doc.getSelection()
  selection.removeAllRanges()
  selection.addRange(range)
}
