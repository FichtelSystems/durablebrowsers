// Whether the options that `choose.js` chose still are, once the page had its say.
async function () {
  await frames()
  return (globalThis.picked || []).every((o) => o.selected || !o.isConnected)
}
