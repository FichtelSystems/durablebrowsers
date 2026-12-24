// The text of a frame and of its fields; with `drawn` only what is drawn, which takes far longer to tell. Null
// when that is too much to look at.
(drawn) => {
  const texts = []
  let size = 0
  const add = (text) => {
    if (!text || text.length < 2) return
    size += text.length
    texts.push(text)
  }
  const shown = (at) => !drawn || at.checkVisibility({visibilityProperty: true})
  const field = (at) => {
    if (!shown(at)) return
    if (at instanceof HTMLSelectElement) for (const option of at.selectedOptions) add(option.label)
    else if (at instanceof HTMLImageElement) at.naturalWidth || add(at.alt)
    else if (at.value === '') add(at.placeholder)
    // Dots.
    else if (at.type !== 'password') add(at.value)
  }
  // What is written in several elements can be read as one word, and what is in two cells as two.
  const drawnTexts = (root) => {
    const parts = []
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
    let last = null
    let seen = false
    while (walk.nextNode()) {
      const at = walk.currentNode.parentElement ?? root.host
      if (at !== last) seen = !!at && shown(last = at)
      if (seen) parts.push(walk.currentNode.data)
    }
    add(parts.join(''))
    add(parts.join(' '))
  }
  const roots = new Set([document, ...(globalThis.durablebrowsersRoots ?? [])])
  for (const root of roots) {
    if (drawn) drawnTexts(root)
    else add((root.documentElement ?? root).textContent)
    root.querySelectorAll('input, textarea, select, img[alt]').forEach(field)
    const all = root.querySelectorAll('*')
    for (let i = 0; i < all.length; i++) if (all[i].shadowRoot) roots.add(all[i].shadowRoot)
    if (size > 8 << 20) return null
  }
  return texts
}
