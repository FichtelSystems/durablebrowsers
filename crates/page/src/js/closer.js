// The button that closes what is in the way: the least it could do first.
function () {
  const words = [
    /^(close|dismiss|schlie(ß|ss)en|×|✕|✖|x)$|\bclose\b|schlie(ß|ss)en/i,
    /reject|decline|refuse|ablehnen|only necessary|nur notwendige|no,? thanks|nein|not now|später|later|skip/i,
    /cancel|abbrechen|hide|ausblenden/i,
    /\bok\b|okay|got it|verstanden|accept|akzeptieren|agree|zustimmen|continue|weiter/i,
  ]
  const all = Array.from(this.querySelectorAll('button,[role=button],a[href],input[type=button],input[type=submit]'))
    .filter((b) => boxesOf(b).length && !isOff(b))
    .slice(0, 50)
  const named = (b) => (b.getAttribute('aria-label') || b.title || b.value || b.textContent || '').trim()
  for (const w of words) {
    const b = all.find((b) => named(b).length < 40 && w.test(named(b)))
    if (b) return b
  }
  return null
}
