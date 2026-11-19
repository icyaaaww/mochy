import fs from 'node:fs/promises'
const meta = await (
  await fetch((process.env.CDP_URL || 'http://localhost:9222') + '/json/version')
).json()
const ws = new WebSocket(meta.webSocketDebuggerUrl)
await new Promise((r, j) => {
  ws.onopen = r
  ws.onerror = j
})
let seq = 0
const pending = new Map()
const listeners = []
ws.onmessage = ({ data }) => {
  const x = JSON.parse(data)
  if (x.id) {
    const p = pending.get(x.id)
    pending.delete(x.id)
    x.error ? p?.reject(new Error(JSON.stringify(x.error))) : p?.resolve(x.result)
  } else {
    for (const f of listeners) f(x)
  }
}
export const send = (method, params = {}, sessionId) =>
  new Promise((resolve, reject) => {
    const id = ++seq
    pending.set(id, { resolve, reject })
    ws.send(JSON.stringify({ id, method, params, sessionId }))
  })
const { browserContextId } = await send('Target.createBrowserContext')
const { targetId } = await send('Target.createTarget', { url: 'about:blank', browserContextId })
const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true })
export const cmd = (method, params = {}) => send(method, params, sessionId)
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
export const evaluate = async (expression) => {
  const x = await cmd('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
  if (x.exceptionDetails) throw new Error(JSON.stringify(x.exceptionDetails))
  return x.result.value
}
export const click = async (expression) => {
  const p = await evaluate(
    `(()=>{const e=${expression};if(!e)throw Error('element missing: '+${JSON.stringify(expression)});e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect();return{x:r.x+r.width/2,y:r.y+r.height/2}})()`
  )
  await cmd('Input.dispatchMouseEvent', {
    type: 'mousePressed',
    button: 'left',
    clickCount: 1,
    ...p,
  })
  await cmd('Input.dispatchMouseEvent', {
    type: 'mouseReleased',
    button: 'left',
    clickCount: 1,
    ...p,
  })
}
export const key = async (key) => {
  await cmd('Input.dispatchKeyEvent', {
    type: 'keyDown',
    key,
    code: key,
    windowsVirtualKeyCode: key === 'Enter' ? 13 : undefined,
  })
  await cmd('Input.dispatchKeyEvent', {
    type: 'keyUp',
    key,
    code: key,
    windowsVirtualKeyCode: key === 'Enter' ? 13 : undefined,
  })
}
export const screenshot = async (path) => {
  const x = await cmd('Page.captureScreenshot', { format: 'png' })
  await fs.writeFile(path, Buffer.from(x.data, 'base64'))
}
export const close = async () => {
  await send('Target.disposeBrowserContext', { browserContextId })
  ws.close()
}
export const onEvent = (f) =>
  listeners.push((x) => {
    if (x.sessionId === sessionId) f(x)
  })
await cmd('Page.enable')
await cmd('Runtime.enable')
await cmd('Network.enable')
await cmd('Emulation.setDeviceMetricsOverride', {
  width: 1280,
  height: 900,
  deviceScaleFactor: 1,
  mobile: false,
})
