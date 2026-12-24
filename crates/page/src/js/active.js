// What has the focus in a document or a shadow root, through the open shadow roots in it.
function () {
  let a = this.activeElement
  while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement
  return a
}
