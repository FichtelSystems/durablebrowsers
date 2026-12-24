// Sets an input that takes no typing (a date, a colour, a range), as the browser's own picker does, and says
// what the browser made of the value, before the page had its say.
function (value) {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
  this.focus()
  set.call(this, value)
  const took = this.value
  this.dispatchEvent(new Event('input', { bubbles: true, composed: true }))
  this.dispatchEvent(new Event('change', { bubbles: true }))
  return took
}
