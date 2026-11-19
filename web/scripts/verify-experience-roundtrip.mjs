import assert from 'node:assert/strict'
import fs from 'node:fs'
const target = await (
  await fetch(
    'http://127.0.0.1:9222/json/new?' +
      encodeURIComponent(
        process.env.MOTION_LAB_URL || 'http://127.0.0.1:5411/chat-motion-lab.html'
      ),
    { method: 'PUT' }
  )
).json()
const socket = new WebSocket(target.webSocketDebuggerUrl)
await new Promise((r) => socket.addEventListener('open', r, { once: true }))
const pending = new Map()
let id = 0
const errors = []
socket.onmessage = (e) => {
  const v = JSON.parse(e.data)
  if (v.method === 'Runtime.exceptionThrown') errors.push(v.params.exceptionDetails)
  if (v.id) {
    const p = pending.get(v.id)
    pending.delete(v.id)
    if (p) v.error ? p.reject(v.error) : p.resolve(v.result)
  }
}
const call = (method, params = {}) =>
  new Promise((resolve, reject) => {
    const command = ++id
    const timer = setTimeout(() => {
      pending.delete(command)
      reject(new Error('CDP command timed out: ' + method))
    }, 30000)
    pending.set(command, {
      resolve: (v) => {
        clearTimeout(timer)
        resolve(v)
      },
      reject: (e) => {
        clearTimeout(timer)
        reject(e)
      },
    })
    socket.send(JSON.stringify({ id: command, method, params }))
  })
const evaluate = async (expression) => {
  const r = await call('Runtime.evaluate', {
    expression,
    returnByValue: true,
    awaitPromise: true,
    replMode: true,
  })
  if (r.exceptionDetails) throw Error(JSON.stringify(r.exceptionDetails))
  return r.result.value
}
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const until = async (expr, ms = 15000) => {
  for (let t = 0; t < ms; t += 100) {
    if (await evaluate(expr)) return
    await wait(100)
  }
  throw Error('Timed out: ' + expr)
}
try {
  await call('Runtime.enable')
  await call('Page.enable')
  await call('Page.bringToFront')
  await call('Emulation.setFocusEmulationEnabled', { enabled: true })
  await until(`!!document.querySelector('#scenario')`)
  await evaluate(
    `window.captured=[];window.addEventListener('message',e=>{if(e.data.type==='experience:fixture-event')window.captured.push(e.data.event)});window.oldFrame=document.querySelector('iframe');document.querySelector('#scenario').value='text';document.querySelector('#scenario').dispatchEvent(new Event('change',{bubbles:true}))`
  )
  const ready = `document.querySelector('iframe')!==window.oldFrame&&[...document.querySelectorAll('button')].some(b=>b.textContent==='播放'&&!b.disabled)`
  await until(ready)
  await evaluate(
    `document.querySelector('[aria-label="播放速度"]').value='16';document.querySelector('[aria-label="播放速度"]').dispatchEvent(new Event('change',{bubbles:true}));[...document.querySelectorAll('button')].find(b=>b.textContent==='播放').click()`
  )
  await until(`parseFloat(document.querySelector('output').textContent)>8`)
  await evaluate(`[...document.querySelectorAll('button')].find(b=>b.textContent==='暂停').click()`)
  const fixtureText = await evaluate(
    `document.querySelector('iframe').contentDocument.body.innerText`
  )
  assert(fixtureText.includes('这里是第二轮回复'), 'fixture missing final reply')
  const captured = await evaluate(`window.captured`)
  fs.writeFileSync(
    '/tmp/experience-recording-roundtrip.json',
    JSON.stringify({ schema_version: 1, events: captured })
  )
  await evaluate(
    `window.oldFrame=document.querySelector('iframe');const d=new DataTransfer();d.items.add(new File([JSON.stringify({schema_version:1,events:window.captured})],'capture.json',{type:'application/json'}));const f=document.querySelector('input[type=file]');f.files=d.files;f.dispatchEvent(new Event('change',{bubbles:true}))`
  )
  await until(ready)
  await evaluate(`[...document.querySelectorAll('button')].find(b=>b.textContent==='播放').click()`)
  await until(
    `parseFloat(document.querySelector('output').textContent)>8||!!document.querySelector('[role=alert]')`
  )
  const replay = await evaluate(
    `({text:document.querySelector('iframe').contentDocument.body.innerText,error:document.querySelector('[role=alert]')?.textContent})`
  )
  assert(!replay.error, replay.error)
  assert(
    replay.text.includes('这里是第二轮回复'),
    'imported byte stream did not restore final reply'
  )
  await evaluate(
    `[...document.querySelectorAll('button')].find(b=>b.textContent==='暂停')?.click()`
  )
  await wait(200)
  const paused = await evaluate(`document.querySelector('output').textContent`)
  await wait(350)
  assert.equal(
    await evaluate(`document.querySelector('output').textContent`),
    paused,
    'pause advanced logical clock'
  )
  // Same original recording shifted to hour-long spacing. Seek must process the
  // actual production parser/components at every logical frame without wall-time waits.
  await evaluate(
    `window.longCapture=JSON.parse(JSON.stringify(window.captured));const cutoff=window.longCapture.filter(e=>e.kind==='ui_action'&&e.meta.action==='sendMessage')[1].offset_ms;for(const e of window.longCapture)if(e.offset_ms>=cutoff)e.offset_ms+=3600000;window.oldFrame=document.querySelector('iframe');const d=new DataTransfer();d.items.add(new File([JSON.stringify({schema_version:1,events:window.longCapture})],'hour.json',{type:'application/json'}));const f=document.querySelector('input[type=file]');f.files=d.files;f.dispatchEvent(new Event('change',{bubbles:true}))`
  )
  await until(ready)
  const seekStarted = Date.now()
  await evaluate(
    `document.querySelector('iframe').contentWindow.postMessage({type:'experience:control',seek:3608000},location.origin)`
  )
  await until(
    `parseFloat(document.querySelector('output').textContent)>=3608||!!document.querySelector('[role=alert]')`,
    60000
  )
  const long = await evaluate(
    `({position:document.querySelector('output').textContent,text:document.querySelector('iframe').contentDocument.body.innerText,error:document.querySelector('[role=alert]')?.textContent})`
  )
  assert(!long.error, long.error)
  assert(long.text.includes('这里是第二轮回复'), 'one-hour seek missed final reply')
  assert.equal(errors.length, 0, JSON.stringify(errors))
  console.log(
    JSON.stringify({
      result: 'PASS',
      events: captured.length,
      roundtrip: true,
      pause: true,
      hourSeekMs: Date.now() - seekStarted,
      position: long.position,
    })
  )
} catch (e) {
  console.error(
    JSON.stringify(
      await evaluate(
        `({text:document.body.innerText,frame:document.querySelector('iframe')?.contentDocument.body.innerText})`
      )
    )
  )
  console.error(JSON.stringify(errors))
  throw e
} finally {
  socket.close()
}
