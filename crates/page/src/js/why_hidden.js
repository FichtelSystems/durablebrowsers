// Why an element is not to be seen.
function () {
  const el = elementOf(this)
  const cut = (s) => (s.length > 40 ? s.slice(0, 40) + '…' : s)
  const tag = (n) => (n === el ? 'it' : '<' + n.localName + (n.id ? ' id="' + cut(n.id) + '"' : '') + '> around it')
  for (let n = el; n; n = up(n)) {
    if (n.localName === 'details' && !n.open && n !== el) return 'the details around it are closed'
    if (getComputedStyle(n).display === 'none') return tag(n) + ' has display: none'
    if (getComputedStyle(n).visibility !== 'visible' && (!up(n) || getComputedStyle(up(n)).visibility === 'visible'))
      return tag(n) + ' has visibility: ' + getComputedStyle(n).visibility
  }
  return 'it has no size'
}
