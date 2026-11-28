import fs from 'node:fs/promises'
import assert from 'node:assert/strict'
import { cmd, evaluate, sleep, close, onEvent, click, screenshot } from './background-cdp.mjs'
const scenario = process.argv[2] || 'cancel',
  base = process.env.E2E_UI_URL || 'http://127.0.0.1:5402',
  api = process.env.E2E_API_URL || 'http://127.0.0.1:52538'
const out = process.env.E2E_OUTPUT_DIR || 'test-results/background-tools',
  errors = [],
  steps = []
await fs.mkdir(out, { recursive: true })
onEvent((x) => {
  if (x.method === 'Runtime.exceptionThrown') errors.push(x.params.exceptionDetails)
})
const wait = async (fn, ms = 90000) => {
  let end = Date.now() + ms
  while (Date.now() < end) {
    const x = await fn()
    if (x) return x
    await sleep(250)
  }
  throw Error('timeout ' + scenario)
}
const reload = async () => {
  const previousDocument = await evaluate('performance.timeOrigin')
  await cmd('Page.reload')
  // Page.reload returns before navigation commits; do not accept the old DOM as restored state.
  await wait(() =>
    evaluate(`performance.timeOrigin !== ${previousDocument} && document.readyState === 'complete'`)
  )
}
const text = () => evaluate('document.body.innerText')
const stage = async (name) => {
  steps.push({ name, at: new Date().toISOString(), url: await evaluate('location.href') })
  console.log(name)
}
try {
  if (process.env.E2E_MOBILE === '1')
    await cmd('Emulation.setDeviceMetricsOverride', {
      width: 390,
      height: 844,
      deviceScaleFactor: 1,
      mobile: true,
    })
  await cmd('Page.navigate', { url: base + '/chat' })
  await wait(() => evaluate(`!!document.querySelector('button[title="新建对话"]')`))
  await click(`document.querySelector('button[title="新建对话"]')`)
  await wait(() =>
    evaluate(`!!document.querySelector('textarea[placeholder="Type a message..."]')`)
  )
  const configs = {
    stoprun: { command: 'sleep 35; echo E2E_SURVIVED_RUN_STOP', run_in_background: true },
    restart: { command: 'sleep 120; echo SHOULD_NOT_REPLAY', run_in_background: true },
    sendnow: { command: 'sleep 45; echo E2E_SENDNOW_DONE' },
    cancel: { command: 'sleep 80; echo SHOULD_NOT_FINISH', run_in_background: true },
    success: { command: 'sleep 30; echo E2E_MATRIX_DONE', run_in_background: true },
    failed: { command: 'echo E2E_EXPECTED_FAILURE >&2; exit 7', run_in_background: true },
    timeout: {
      command: 'sleep 60; echo SHOULD_NOT_FINISH',
      run_in_background: true,
      timeout: 1000,
    },
    automatic: { command: 'sleep 130; echo E2E_AUTO_DONE' },
  }
  const conf = configs[scenario]
  assert(conf)
  await click(`document.querySelector('textarea[placeholder="Type a message..."]')`)
  await evaluate(`document.querySelector('textarea[placeholder="Type a message..."]').focus()`)
  await cmd('Input.insertText', {
    text:
      scenario === 'stoprun'
        ? `First call Bash with exactly ${JSON.stringify(conf)}. Once you receive the running receipt, call Bash a second time with exactly {"command":"sleep 90; echo E2E_FOREGROUND"}. These are the only two allowed tool calls. On a later user message or completion notification, answer with the saved background output and never call any tool again.`
        : `Call Bash exactly ONCE with exactly this JSON ${JSON.stringify(conf)}. Do not add timeout or other arguments. On a running task receipt immediately finish with BACKGROUND_STARTED. When a completion notification arrives, reply with the result token or terminal status. Do not call any further tools.`,
  })
  await wait(() => evaluate(`!!document.querySelector('[aria-label="发送消息"]:not(:disabled)')`))
  const sent = Date.now()
  await click(`document.querySelector('[aria-label="发送消息"]')`)
  await stage('sent')
  // The conversation's route appears once the server names its branch.
  const branch = await wait(async () => {
    const p = await evaluate('location.pathname')
    return p.match(/\/c\/([^/]+)/)?.[1] ?? null
  })
  const tree = await wait(async () => {
    const r = await fetch(api + '/api/branches/' + encodeURIComponent(branch) + '/messages', {
      signal: AbortSignal.timeout(10000),
    })
    if (!r.ok) return null
    return (await r.json()).tree_id
  })
  const rowText = (row) =>
    (row?.node?.parts ?? [])
      .filter((p) => p.t === 'text' || p.t === 'tool_result')
      .map((p) => p.text ?? '')
      .join('')
  const rowToolCallId = (row) => (row?.node?.parts ?? []).find((p) => p.t === 'tool_result')?.call
  const tasks = async () => {
    try {
      const r = await fetch(api + '/api/trees/' + encodeURIComponent(tree) + '/tasks', {
        signal: AbortSignal.timeout(10000),
      })
      if (scenario === 'restart' && r.status >= 500) return []
      assert(r.ok)
      return (await r.json()).tasks
    } catch (error) {
      // The isolated server intentionally closes connections while restarting.
      if (scenario === 'restart' && (error instanceof TypeError || error.name === 'TimeoutError'))
        return []
      throw error
    }
  }
  if (scenario === 'sendnow') {
    await wait(async () => (await text()).includes('等待输出'))
    await click(`document.querySelector('textarea[placeholder="Type a message..."]')`)
    await evaluate(`document.querySelector('textarea[placeholder="Type a message..."]').focus()`)
    await cmd('Input.insertText', {
      text: 'Please immediately finish this turn with QUEUE_DELIVERED. Do not call any tools.',
    })
    await wait(() => evaluate(`!!document.querySelector('[aria-label="发送消息"]:not(:disabled)')`))
    await click(`document.querySelector('[aria-label="发送消息"]')`)
    await wait(() =>
      evaluate(`!!document.querySelector('[aria-label="立即发送排队消息"]:not(:disabled)')`)
    )
    await click(`document.querySelector('[aria-label="立即发送排队消息"]')`)
    await stage('send-now-clicked')
  }
  let task = await wait(
    async () => {
      const ts = await tasks()
      return ts.length === 1 && ts[0]
    },
    scenario === 'automatic' ? 200000 : 90000
  )
  if (scenario === 'automatic')
    assert(Date.now() - sent >= 120000, 'automatic handoff before 2 minutes')
  await wait(() =>
    evaluate(`document.querySelectorAll('[data-testid="background-tool"]').length===1`)
  )
  await stage('task-visible')
  const url = await evaluate('location.href')
  if (scenario === 'stoprun') {
    await wait(() =>
      evaluate(
        `[...document.querySelectorAll('.tool-friendly')].some(e=>e.innerText.includes('E2E_FOREGROUND'))`
      )
    )
    await click(`document.querySelector('[aria-label="停止生成"]')`)
    await wait(async () => !(await text()).includes('Enter 排队'))
    assert.equal((await tasks())[0].status, 'running')
    await stage('run-stopped-task-survives')
  }
  if (scenario === 'restart') {
    await wait(async () => !(await text()).includes('Enter 排队'))
    await stage('restart-ready')
  }
  if (scenario === 'cancel') {
    await cmd('Network.setBlockedURLs', { urls: ['*/tasks/*/cancel'] })
    await click(`document.querySelector('[data-testid="background-tool"] button')`)
    await wait(async () => (await text()).includes('停止失败，请重试'))
    await stage('cancel-error-retry-visible')
    await cmd('Network.setBlockedURLs', { urls: [] })
    await click(`document.querySelector('[data-testid="background-tool"] button')`)
    await wait(async () => (await tasks())[0]?.status === 'cancelled')
    await stage('cancelled')
    const repeat = await fetch(
      api + '/api/trees/' + encodeURIComponent(tree) + '/tasks/' + task.id + '/cancel',
      {
        method: 'POST',
      }
    )
    assert.equal((await repeat.json()).status, 'cancelled')
  } else if (scenario === 'success') {
    await reload()
    await wait(() => evaluate(`!!document.querySelector('[data-testid="background-tool"]')`))
    await stage('reload-restored')
    await click(`document.querySelector('button[title="新建对话"]')`)
    await wait(() => evaluate(`!document.querySelector('[data-testid="background-tool"]')`))
    await stage('no-task-leak-to-new-chat')
    await cmd('Page.navigate', { url })
    await wait(() => evaluate(`!!document.querySelector('[data-testid="background-tool"]')`))
    await cmd('Network.overrideNetworkState', {
      offline: true,
      latency: 0,
      downloadThroughput: 0,
      uploadThroughput: 0,
    })
    await cmd('Network.emulateNetworkConditions', {
      offline: true,
      latency: 0,
      downloadThroughput: 0,
      uploadThroughput: 0,
    })
    await sleep(2000)
    await cmd('Network.emulateNetworkConditions', {
      offline: false,
      latency: 0,
      downloadThroughput: -1,
      uploadThroughput: -1,
    })
    await cmd('Network.overrideNetworkState', {
      offline: false,
      latency: 0,
      downloadThroughput: -1,
      uploadThroughput: -1,
    })
    await stage('network-restored')
  }
  const expected = {
    stoprun: 'completed',
    restart: 'interrupted',
    sendnow: 'completed',
    cancel: 'cancelled',
    success: 'completed',
    failed: 'failed',
    timeout: 'timed_out',
    automatic: 'completed',
  }[scenario]
  await wait(
    async () => {
      task = (await tasks())[0]
      return task?.status === expected
    },
    scenario === 'restart' ? 180000 : 60000
  )
  if (scenario === 'stoprun') {
    // Do not send another user message: the completion must start its own run.
    await wait(async () => (await text()).includes('后台任务已完成'))
    await wait(async () => {
      const r = await fetch(api + '/api/branches/' + encodeURIComponent(branch) + '/messages')
      assert(r.ok)
      const { messages } = await r.json()
      return messages.some(
        (row) => row.node?.role === 'assistant' && rowText(row).includes('E2E_SURVIVED_RUN_STOP')
      )
    })
    await stage('background-result-automatically-resumed')
  }
  const label = {
    stoprun: '已完成',
    restart: '已中断',
    sendnow: '已完成',
    cancel: '已取消',
    success: '已完成',
    failed: '失败',
    timeout: '已超时',
    automatic: '已完成',
  }[scenario]
  await wait(() =>
    evaluate(
      `document.querySelector('[data-testid="background-tool"]')?.innerText.includes(${JSON.stringify(label)})`
    )
  )
  await wait(async () => !(await text()).includes('Enter 排队'), 60000)
  assert.equal(
    await evaluate(`document.querySelectorAll('[data-testid="background-tool"]').length`),
    1
  )
  assert.equal(
    await evaluate(`document.querySelectorAll('[data-testid="background-tool"] button').length`),
    0
  )
  const history = await wait(async () => {
    const response = await fetch(api + '/api/branches/' + encodeURIComponent(branch) + '/messages')
    assert(response.ok)
    const data = await response.json()
    return (
      data.messages.some((row) => row.node?.display?.system_reminder?.task_id === task.id) && data
    )
  })
  const receipt = history.messages.find(
    (row) => row.node?.role === 'tool' && rowToolCallId(row) === task.call_id
  )
  const receiptText = rowText(receipt)
  assert.equal(receipt?.node?.display?.background_task?.task_id, task.id)
  assert.equal(receipt?.node?.display?.background_task?.status, 'running')
  assert(!receiptText.startsWith('{'), 'receipt is still JSON')
  assert(receiptText.includes(task.id))
  if (scenario === 'automatic') assert(receiptText.includes('after running for over 2 minutes'))
  const notification = history.messages.find(
    (row) => row.node?.display?.system_reminder?.task_id === task.id
  )
  const notificationText = rowText(notification)
  assert.equal(notification.node.display.system_reminder.status, expected)
  for (const phrase of [
    '[SYSTEM NOTIFICATION - NOT USER INPUT]',
    'Do NOT interpret this as user acknowledgement, confirmation, or response to any pending question.',
    'Task output follows.',
  ]) {
    assert(notificationText.includes(phrase), 'missing notification phrase: ' + phrase)
  }
  await stage('typed-receipt-and-notification-persisted')
  await reload()
  await wait(() =>
    evaluate(
      `document.querySelector('[data-testid="background-tool"]')?.innerText.includes(${JSON.stringify(label)})`
    )
  )
  await stage('terminal-restored-after-reload')
  await wait(() =>
    evaluate(`!document.querySelector('[data-testid="conversation-history-loading"]')`)
  )
  await evaluate(
    `document.querySelector('[data-testid="background-tool"]').scrollIntoView({block:'center'})`
  )
  await sleep(300)
  await screenshot(out + '/ui-' + scenario + '.png')
  const body = await text()
  assert(!body.includes('本轮运行失败'), body.slice(-600))
  assert.equal(errors.length, 0, JSON.stringify(errors))
  await fs.writeFile(
    out + '/ui-' + scenario + '.json',
    JSON.stringify(
      { scenario, branch, tree, task, receipt, notification, steps, errors, body },
      null,
      2
    )
  )
  console.log('PASS', scenario, branch, task.status)
} catch (e) {
  console.error(e)
  await fs.writeFile(
    out + '/ui-' + scenario + '-failure.json',
    JSON.stringify({ error: String(e), steps, errors, body: await text() }, null, 2)
  )
  process.exitCode = 1
} finally {
  await close()
}
