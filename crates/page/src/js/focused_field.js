// The field that has the focus now, in the document of an element.
function () {
  let a = this.ownerDocument.activeElement
  while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement
  const text = 'textarea,input:not([type=checkbox]):not([type=radio]):not([type=button]):not([type=submit]):not([type=file])'
  return a && (a.matches(text) || a.isContentEditable) ? a : null
}
