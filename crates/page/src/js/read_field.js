// What a field holds, once the page had its say about it.
async function (settled) {
  if (settled) await frames()
  const own = typeof this.value === 'string'
  return {
    value: own ? this.value : String(this.innerText || ''),
    rich: !own,
    type: this.localName === 'input' ? this.type : '',
    password: isPassword(this),
    most: this.maxLength > 0 ? this.maxLength : 0,
    number: this.type === 'number',
    focused: this.getRootNode().activeElement === this,
  }
}
