const assert = require('node:assert/strict')
const fs = require('node:fs')

async function main() {
  const origin = process.env.ASYNC_DEMO_ORIGIN || 'http://127.0.0.1:5397'
  const target = await (
    await fetch(
      `http://127.0.0.1:9222/json/new?${encodeURIComponent(origin + '/dev/async-tools-demo')}`,
      { method: 'PUT' }
    )
  ).json()
  const socket = new WebSocket(target.webSocketDebuggerUrl)
  await new Promise((resolve) => socket.addEventListener('open', resolve, { once: true }))
  let sequence = 0
  const pending = new Map()
  const errors = []
  socket.onmessage = (event) => {
    const message = JSON.parse(event.data)
    if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails)
    if (!message.id) return
    const request = pending.get(message.id)
    pending.delete(message.id)
    if (message.error) request.reject(message.error)
    else request.resolve(message.result)
  }
  const call = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const id = ++sequence
      pending.set(id, { resolve, reject })
      socket.send(JSON.stringify({ id, method, params }))
    })
  const evaluate = async (expression) => {
    const result = await call('Runtime.evaluate', {
      expression,
      returnByValue: true,
      awaitPromise: true,
    })
    if (result.exceptionDetails) throw Error(JSON.stringify(result.exceptionDetails))
    return result.result.value
  }
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
  const until = async (expression, timeout = 60000) => {
    const started = Date.now()
    while (Date.now() - started < timeout) {
      if (await evaluate(expression)) return
      await wait(250)
    }
    throw Error(`Timed out: ${expression}\n${await evaluate('document.body.innerText')}`)
  }
  const click = (label) =>
    evaluate(
      `(() => { const button = [...document.querySelectorAll('button')].find(button => button.textContent.trim() === ${JSON.stringify(label)}); if (!button || button.disabled) throw Error('Button unavailable'); button.click(); return true })()`
    )
  const reload = async () => {
    const token = String(Date.now())
    const script = await call('Page.addScriptToEvaluateOnNewDocument', {
      source: `window.__asyncDemoDocument = ${JSON.stringify(token)}`,
    })
    await call('Page.reload', { ignoreCache: true })
    await until(`window.__asyncDemoDocument === ${JSON.stringify(token)}`)
    await call('Page.removeScriptToEvaluateOnNewDocument', { identifier: script.identifier })
  }
  const cards = `document.querySelectorAll('[data-testid="background-tool"]')`
  const resumed = `(async () => { const tree = new URL(location.href).searchParams.get('tree'); const history = await (await fetch('http://127.0.0.1:52538/api/v1/sessions/' + tree + '/tree')).json(); const last = history.messages?.at(-1); return last?.role === 'assistant' && last.content?.includes('后台任务执行完成') })()`
  try {
    await call('Runtime.enable')
    await call('Network.enable')
    await call('Page.enable')
    await call('Emulation.setDeviceMetricsOverride', {
      width: 1280,
      height: 900,
      deviceScaleFactor: 1,
      mobile: false,
    })
    await until(`document.body.innerText.includes('普通异步工具 · 本地演示')`)
    await click('主动后台（30 秒）')
    await until(`${cards}.length === 1 && document.body.innerText.includes('后台任务仍在运行')`)
    console.log('PASS explicit background receipt and idle banner')
    await click('继续对话')
    await until(
      `document.body.innerText.includes('42') && document.body.innerText.includes('后台任务仍在运行')`
    )
    console.log('PASS independent conversation while background task runs')
    await call('Network.emulateNetworkConditions', {
      offline: true,
      latency: 0,
      downloadThroughput: -1,
      uploadThroughput: -1,
    })
    await wait(1500)
    await call('Network.emulateNetworkConditions', {
      offline: false,
      latency: 0,
      downloadThroughput: -1,
      uploadThroughput: -1,
    })
    await reload()
    await until(`${cards}.length === 1`)
    console.log('PASS disconnected and refreshed task card restored')
    await until(
      `${cards}[0]?.innerText.includes('已完成') && document.body.innerText.includes('后台任务执行完成')`
    )
    await until(resumed)
    console.log('PASS final task state and resumed model reply')
    await until(
      `![...document.querySelectorAll('button')].find(button => button.textContent.trim() === '2 分钟自动转后台')?.disabled`
    )
    await click('2 分钟自动转后台')
    await until(`${cards}.length === 2`, 180000)
    const tasks = await evaluate(
      `(async () => { const tree = new URL(location.href).searchParams.get('tree'); return (await (await fetch('http://127.0.0.1:52538/api/v1/sessions/' + tree + '/tasks')).json()).tasks })()`
    )
    const automatic = tasks[tasks.length - 1]
    assert.ok(
      Date.parse(automatic.created_at) - Date.parse(automatic.started_at) >= 119000,
      'auto transfer must wait 2 minutes'
    )
    console.log('PASS automatic background after 2 minutes')
    await until(`${cards}[1]?.innerText.includes('已完成')`)
    await until(resumed)
    await until(
      `![...document.querySelectorAll('button')].find(button => button.textContent.trim() === '启动可取消任务')?.disabled`
    )
    await click('启动可取消任务')
    await until(`${cards}.length === 3 && ${cards}[2]?.innerText.includes('后台运行中')`)
    await reload()
    await until(`${cards}.length === 3 && ${cards}[2]?.querySelector('button')`)
    await evaluate(`${cards}[2].querySelector('button').click()`)
    await until(`${cards}[2]?.innerText.includes('已取消')`)
    console.log('PASS cancellation after refresh')
    const screenshot = await call('Page.captureScreenshot', { format: 'png' })
    fs.writeFileSync('/tmp/async-tools-demo.png', Buffer.from(screenshot.data, 'base64'))
    assert.deepEqual(errors, [], 'browser runtime exceptions')
    console.log('PASS no browser runtime exceptions')
    console.log(await evaluate('location.href'))
  } finally {
    await call('Emulation.clearDeviceMetricsOverride')
    socket.close()
  }
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
