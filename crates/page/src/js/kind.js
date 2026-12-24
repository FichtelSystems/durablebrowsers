// How a field takes a value.
function () {
  const el = this
  const role = el.getAttribute('role') || ''
  const type = el.localName === 'input' ? el.type : ''
  const is = (kind, more) => ({ kind, type, gone: !el.isConnected, on: false, radio: false, typed: false, ...more })
  if (el.localName === 'select') return is('select')
  if (type === 'checkbox' || type === 'radio') return is('toggle', { on: el.checked, radio: type === 'radio' })
  if (type === 'file') return is('file')
  if (/^(date|time|datetime-local|month|week|color|range)$/.test(type)) return is('set')
  if (/^(button|submit|reset|image)$/.test(type)) return is('other')
  if (/^(switch|checkbox|radio|menuitemcheckbox|menuitemradio)$/.test(role))
    return is('toggle', { on: el.getAttribute('aria-checked') === 'true', radio: /radio/.test(role) })
  if (el.hasAttribute('aria-pressed')) return is('toggle', { on: el.getAttribute('aria-pressed') === 'true' })
  const typed = (el.matches('input,textarea') && !el.readOnly) || el.isContentEditable
  const lists =
    role === 'combobox' ||
    /^(list|both)$/.test(el.getAttribute('aria-autocomplete') || '') ||
    el.getAttribute('aria-haspopup') === 'listbox' ||
    (typed && !!el.closest('[role=combobox]'))
  // A search box suggests: what is typed counts, and to pick a suggestion would send it.
  const searches =
    type === 'search' ||
    el.enterKeyHint === 'search' ||
    /^(q|query|search)$/i.test(el.getAttribute('name') || '') ||
    !!el.closest('[role=search],search')
  if (lists && !(typed && searches)) return is('combo', { typed })
  return is(typed || el.matches('input,textarea') ? 'text' : 'other')
}
