// What a value is, as text: JSON for an answer ("value", "call"), a literal for a console line ("look").
function (mode, keep) {
  'use strict' // `this` is the value itself, no box around it
  const look = mode === 'look'
  const RAW = Symbol()
  const raw = (text) => look ? {[RAW]: text} : text
  const short = (text, max) => {
    const line = String(text).replace(/\s+/g, ' ').trim()
    return line.length > max ? line.slice(0, max) + '…' : line
  }
  const inputs = {checkbox: 'checkbox', radio: 'radio', button: 'button', submit: 'button', reset: 'button', image: 'button', range: 'slider', number: 'spinbutton', search: 'searchbox'}
  const roles = {
    BUTTON: 'button', SELECT: 'combobox', TEXTAREA: 'textbox', IMG: 'img', LI: 'listitem', UL: 'list', OL: 'list', TABLE: 'table',
    TR: 'row', TD: 'cell', TH: 'columnheader', NAV: 'navigation', MAIN: 'main', FORM: 'form', P: 'paragraph', OPTION: 'option', DIALOG: 'dialog',
  }
  const element = (el) => {
    const tag = el.tagName
    const heading = /^H([1-6])$/.exec(tag)
    let role = el.getAttribute('role') || roles[tag]
    if (!role && tag === 'INPUT') role = inputs[el.type] || 'textbox'
    if (!role && tag === 'A' && el.hasAttribute('href')) role = 'link'
    if (!role && heading) role = 'heading'
    if (!role) {
      role = tag.toLowerCase() + (el.id ? '#' + el.id : '')
      for (const name of [...el.classList].slice(0, 2)) role += '.' + name
    }
    const name = el.getAttribute('aria-label') || el.labels?.[0]?.textContent || el.getAttribute('alt') || el.getAttribute('placeholder') || el.textContent || el.title || ''
    const text = short(name, 60)
    return role + (text ? ' "' + text + '"' : '') + (heading ? ' [level=' + heading[1] + ']' : '')
  }
  const node = (x) => {
    if (x.nodeType === 1) return element(x)
    if (x.nodeType === 9) return 'document ' + x.URL
    return x.nodeName + ' "' + short(x.nodeValue ?? x.textContent ?? '', 60) + '"'
  }
  const error = (x) => x.name + ': ' + x.message
  const kind = (x) => Object.prototype.toString.call(x).slice(8, -1)
  const isNode = (x) => typeof x.nodeType === 'number' && typeof x.nodeName === 'string'

  let left = keep
  const plain = (x, above) => {
    left -= 2
    switch (typeof x) {
      case 'string':
        left -= x.length
        return x.length > keep ? x.slice(0, keep) + '…' : x
      case 'number': return Number.isFinite(x) ? x : raw(String(x))
      case 'bigint': return raw(x + 'n')
      case 'function': return raw('[function ' + x.name + ']')
      case 'symbol': return raw(String(x))
      case 'undefined': return look ? raw('undefined') : x
      case 'boolean': return x
    }
    if (x === null) return x
    if (above.includes(x)) return raw('[circular]')
    if (left < 0 || above.length > 40) return raw('…')
    try {
      const is = kind(x)
      if (is === 'Window') return raw('[Window]')
      if (isNode(x)) return raw(node(x))
      if (x instanceof Error || is === 'Error' || is === 'DOMException') return raw(error(x))
      if (is === 'RegExp') return raw(String(x))
      if (is === 'Promise') return raw('[Promise]')
      if (is === 'ArrayBuffer') return raw('[ArrayBuffer, ' + x.byteLength + ' bytes]')
      if (is === 'String' || is === 'Number' || is === 'Boolean') return plain(x.valueOf(), above)
      const inside = [...above, x]
      if (is === 'Map') return {'[Map]': list([...x], inside)}
      if (is === 'Set') return {'[Set]': list([...x], inside)}
      if (typeof x.toJSON === 'function') return plain(x.toJSON(), inside)
      if (Array.isArray(x) || (typeof x.length === 'number' && typeof x[Symbol.iterator] === 'function')) return list(x, inside)
      const keys = Object.keys(x)
      const name = x.constructor?.name
      if (!keys.length && name && name !== 'Object') return raw('[' + name + ']')
      const out = Object.create(null)
      for (const key of keys) {
        if (left < 0) { out['…'] = keys.length - Object.keys(out).length + ' more'; break }
        left -= key.length
        try { out[key] = plain(x[key], inside) } catch (e) { out[key] = raw('[throws ' + e + ']') }
      }
      return out
    } catch (e) { return raw('[throws ' + e + ']') }
  }
  const list = (x, inside) => {
    const out = []
    for (let i = 0; i < x.length; i++) {
      if (left < 0) { out.push(raw('… ' + (x.length - i) + ' more')); break }
      out.push(plain(x[i], inside))
    }
    return out
  }
  const literal = (x) => {
    if (x === null || typeof x !== 'object') return JSON.stringify(x)
    if (RAW in x) return x[RAW]
    if (Array.isArray(x)) return '[' + x.map(literal).join(', ') + ']'
    return '{' + Object.keys(x).map((k) => (/^[\w$]+$/.test(k) ? k : JSON.stringify(k)) + ': ' + literal(x[k])).join(', ') + '}'
  }
  const say = (x) => {
    if (look) return literal(plain(x, []))
    if (x === undefined) return 'undefined'
    if (typeof x === 'function') return short(x, 300)
    if (typeof x === 'object' && x !== null) {
      try {
        if (isNode(x)) return node(x)
        if (x instanceof Error) return error(x)
      } catch {}
    }
    if (typeof x === 'bigint') return x + 'n'
    if (typeof x === 'symbol' || (typeof x === 'number' && (!Number.isFinite(x) || Object.is(x, -0)))) return Object.is(x, -0) ? '-0' : String(x)
    // A string is cut below, where its whole length is known.
    const text = JSON.stringify(typeof x === 'string' ? x : plain(x, []))
    return text === undefined ? 'undefined' : text
  }
  const show = (x) => {
    const text = say(x)
    return {text: text.slice(0, keep).toWellFormed(), length: text.length}
  }
  if (look) return show(this)
  const value = mode === 'call' ? this() : this
  const waits = value !== null && typeof value === 'object' && typeof value.then === 'function'
  return waits ? Promise.resolve(value).then(show) : show(value)
}
