// Minimal CDP client for the experience verification scripts (Chrome on :9222).
export async function openPage(url) {
  const target = await (
    await fetch('http://127.0.0.1:9222/json/new?' + encodeURIComponent(url), { method: 'PUT' })
  ).json()
  const socket = new WebSocket(target.webSocketDebuggerUrl)
  await new Promise((r) => socket.addEventListener('open', r, { once: true }))
  const pending = new Map()
  const errors = []
  const requests = []
  let id = 0
  socket.onmessage = (e) => {
    const v = JSON.parse(e.data)
    if (v.method === 'Runtime.exceptionThrown') errors.push(v.params.exceptionDetails)
    if (v.method === 'Network.requestWillBeSent')
      requests.push({ method: v.params.request.method, url: v.params.request.url })
    if (v.id) {
      const p = pending.get(v.id)
      pending.delete(v.id)
      if (p) v.error ? p.reject(new Error(JSON.stringify(v.error))) : p.resolve(v.result)
    }
  }
  const call = (method, params = {}, ms = 120000) =>
    new Promise((resolve, reject) => {
      const command = ++id
      const timer = setTimeout(() => {
        pending.delete(command)
        reject(new Error('CDP command timed out: ' + method))
      }, ms)
      pending.set(command, {
        resolve: (v) => (clearTimeout(timer), resolve(v)),
        reject: (e) => (clearTimeout(timer), reject(e)),
      })
      socket.send(JSON.stringify({ id: command, method, params }))
    })
  // Expression may be async (an IIFE); its promise is awaited.
  const evaluate = async (expression) => {
    const r = await call('Runtime.evaluate', {
      expression,
      returnByValue: true,
      awaitPromise: true,
    })
    if (r.exceptionDetails) throw Error(JSON.stringify(r.exceptionDetails))
    return r.result.value
  }
  const until = async (expression, ms = 20000, label = expression) => {
    for (let t = 0; t < ms; t += 100) {
      if (await evaluate(expression)) return
      await wait(100)
    }
    throw Error('Timed out: ' + label)
  }
  const viewport = (width) =>
    call('Emulation.setDeviceMetricsOverride', {
      width,
      height: width <= 390 ? 844 : 1000,
      deviceScaleFactor: 1,
      mobile: width <= 390,
    })
  const screenshot = async (file) => {
    const { writeFileSync } = await import('node:fs')
    const shot = await call('Page.captureScreenshot', { format: 'png' })
    writeFileSync(file, Buffer.from(shot.data, 'base64'))
  }
  await call('Runtime.enable')
  await call('Network.enable')
  await call('Page.enable')
  await call('Page.bringToFront')
  await call('Emulation.setFocusEmulationEnabled', { enabled: true })
  return {
    call,
    evaluate,
    until,
    viewport,
    screenshot,
    errors,
    requests,
    // Closes the tab, not only the debugger connection.
    close: async () => {
      socket.close()
      await fetch(`http://127.0.0.1:9222/json/close/${target.id}`).catch(() => {})
    },
  }
}

export const wait = (ms) => new Promise((r) => setTimeout(r, ms))

// Page-side helpers for the Lab (string snippets evaluated in the page).
export const lab = {
  // The play/pause toggle is enabled once the current frame is ready.
  ready: `document.querySelector('iframe')!==window.oldFrame&&[...document.querySelectorAll('button')].some(b=>['播放','暂停'].includes(b.textContent.trim())&&!b.disabled)`,
  markFrame: `window.oldFrame=document.querySelector('iframe')`,
  click: (text) =>
    `[...document.querySelectorAll('button')].find(b=>b.textContent.trim()===${JSON.stringify(text)})?.click()`,
  speed: (rate) =>
    `(()=>{const s=document.querySelector('[aria-label="播放速度"]');s.value=${JSON.stringify(String(rate))};s.dispatchEvent(new Event('change',{bubbles:true}))})()`,
  seek: (ms) =>
    `(()=>{const s=document.querySelector('[aria-label="定位时间"]');s.value=${JSON.stringify(String(ms))};s.dispatchEvent(new Event('change',{bubbles:true}))})()`,
  position: `parseFloat(document.querySelector('output').textContent)`,
  importBundle: (expression) =>
    `(()=>{window.oldFrame=document.querySelector('iframe');const d=new DataTransfer();d.items.add(new File([JSON.stringify(${expression})],'case.json',{type:'application/json'}));const f=document.querySelector('input[type=file]');f.files=d.files;f.dispatchEvent(new Event('change',{bubbles:true}))})()`,
  alert: `document.querySelector('[role=alert]')?.textContent||''`,
  frameDoc: `document.querySelector('iframe').contentDocument`,
}

/**
 * The chat state a person sees, from any window running the real app: the
 * chat store's messages of the open conversation, reduced to what renders, and
 * the rendered message rows. Ids, timestamps and durations are left out.
 */
export const chatState = (win) => `(()=>{
  const w=${win};const d=w.document;
  const app=d.querySelector('#app').__vue_app__;
  const pinia=app.config.globalProperties.$pinia;
  const chat=pinia.state.value.chat;
  const id=chat.activeConversationId;
  const messages=(chat.messages[id]||[]).filter(m=>!m.hidden).map(m=>({role:m.role,content:m.content,status:m.status,reasoning:m.reasoning_content||'',tools:(m.tool_calls||[]).map(t=>({name:t.name,status:t.status,args:t.args,error:t.error||"",result:t.result}))}));
  const rows=[...d.querySelectorAll('.chat-share-message-row')].map(e=>e.innerText.replace(/\\s+/g,' ').trim());
  return {conversation:id,route:app.config.globalProperties.$router.currentRoute.value.fullPath,messages,rows};
})()`
