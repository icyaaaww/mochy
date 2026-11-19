const fs = require('node:fs')
async function connect() {
  const tabs = await (await fetch('http://localhost:9222/json/list')).json()
  const t = tabs.find((t) => t.url.startsWith('http://127.0.0.1:5197'))
  if (!t) throw Error('Open the local 5197 preview in Chrome first')
  const ws = new WebSocket(t.webSocketDebuggerUrl)
  await new Promise((r) => (ws.onopen = r))
  let id = 0
  const pending = new Map()
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (m.id) {
      const p = pending.get(m.id)
      pending.delete(m.id)
      m.error ? p.reject(m.error) : p.resolve(m.result)
    }
  }
  const call = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const n = ++id
      pending.set(n, { resolve, reject })
      ws.send(JSON.stringify({ id: n, method, params }))
    })
  const ev = async (expression) => {
    const r = await call('Runtime.evaluate', {
      expression,
      returnByValue: true,
      awaitPromise: true,
    })
    if (r.exceptionDetails) throw Error(JSON.stringify(r.exceptionDetails))
    return r.result.value
  }
  const wait = (ms) => new Promise((r) => setTimeout(r, ms))
  const viewport = (width, height = 1000) =>
    call('Emulation.setDeviceMetricsOverride', {
      width,
      height,
      deviceScaleFactor: 1,
      mobile: false,
    })
  const nav = async (path) => {
    await call('Page.navigate', { url: 'http://127.0.0.1:5197' + path })
    await wait(1200)
    await ev('document.fonts.ready')
  }
  const shot = async (path) => {
    const r = await call('Page.captureScreenshot', { format: 'png' })
    fs.writeFileSync(path, Buffer.from(r.data, 'base64'))
  }
  await call('Page.enable')
  await call('Page.bringToFront')
  const close = async () => {
    try {
      // Zero dimensions also release metrics left by an earlier CDP session.
      await call('Emulation.setDeviceMetricsOverride', {
        width: 0,
        height: 0,
        deviceScaleFactor: 0,
        mobile: false,
      })
      await call('Emulation.clearDeviceMetricsOverride')
      await call('Emulation.resetPageScaleFactor')
      await call('Emulation.setEmulatedMedia', { features: [] })
    } finally {
      ws.close()
    }
  }
  return { call, ev, wait, viewport, nav, shot, close }
}
module.exports = { connect }
