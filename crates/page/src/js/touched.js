// The texts that an action at an element could take a part of: of the field that it is or is in, and for a
// "copy" or a "drag" of what is selected. A "drag" or a "drop" may meet a field that the element holds too.
function (how) {
  const el = elementOf(this)
  const FIELDS = 'input,textarea,' + EDITABLE
  const fields = new Set(el.matches(FIELDS) ? [el] : [])
  let host = null
  for (let n = el; n && n.isContentEditable; n = n.parentElement) host = n
  if (host) fields.add(host)
  if (how === 'drag' || how === 'drop')
    for (const root of [el, el.shadowRoot]) for (const f of root ? root.querySelectorAll(FIELDS) : []) fields.add(f)
  const texts = []
  for (const f of fields) texts.push(...(typeof f.value === 'string' ? [f.value] : [f.innerText, f.textContent].map(String)))
  // The elements of a frame are out of reach from here, and so is what is selected in a shadow root.
  let beyond = /^(iframe|frame|object|embed)$/.test(el.localName)
  const root = el.getRootNode()
  const at = (root.getSelection ? root : el.ownerDocument).getSelection()
  if (how !== 'key' && how !== 'drop' && at && String(at) !== '') {
    if (!at.isCollapsed) {
      const around = elementOf(at.getRangeAt(0).commonAncestorContainer) || el.ownerDocument.documentElement
      if (how === 'copy' || at.containsNode(el, true) || el.contains(around)) texts.push(around.textContent)
    } else if (how === 'copy' && !fields.size) beyond = true
  }
  return {
    texts,
    beyond,
    field: fields.size > 0,
    lines: Array.from(fields).some((f) => f.localName !== 'input'),
    number: el.type === 'number',
    // An undo is one of the whole document, and the fill was in this one.
    filled: !!globalThis.durablebrowsersRoots,
  }
}
