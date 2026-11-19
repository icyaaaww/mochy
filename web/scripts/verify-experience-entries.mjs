// Acceptance, production entry vs Lab entry. One recording drives both:
// - Lab: the recording replays inside the Lab frame (replay transport, frame clock).
// - Production: the real app at /chat/c/<thread> talks over HTTP to a server that
//   answers from the same recording; a person types and sends the recorded messages.
// When both finish, the chat store (messages of the open conversation) and the
// rendered message rows must be identical.
// Usage: dev server on :5411 (VITE_API_BASE_URL=http://localhost:52538), Chrome on :9222,
// port 52538 free.  OUT=<dir> node scripts/verify-experience-entries.mjs
import assert from 'node:assert/strict'
import http from 'node:http'
import { chatState, lab, openPage, wait } from './experience-cdp.mjs'

const OUT = process.env.OUT || '/tmp'
const ORIGIN = process.env.APP_ORIGIN || 'http://127.0.0.1:5411'
const PORT = 52538
const SCENARIO = process.env.SCENARIO || 'text'
const TOLERANCE = 300

const decode = (body = '') => Buffer.from(body, 'base64')
const keyOf = (method, url) => `${method.toUpperCase()} ${new URL(url, 'http://x').pathname}`

/**
 * Answers HTTP from a client recording, with the replay transport's matching:
 * a recorded request is consumed once in order; a standing one (meta.repeat or
 * the client snapshot) answers with the latest value recorded at or before now.
 * Logical time is wall time since start, re-anchored when a recorded chat POST
 * arrives, so a person sending later than recorded still sees the recorded
 * stream pacing. Anything unrecorded is a 404 and is reported.
 */
function recordingServer(bundle) {
  const events = [...bundle.events].sort(
    (a, b) => a.offset_ms - b.offset_ms || a.sequence - b.sequence
  )
  const base = events.find((e) => e.source === 'client')?.offset_ms ?? 0
  const at = (e) => e.offset_ms - base
  const exchanges = []
  const streams = []
  const byConnection = new Map()
  for (const e of events) {
    const meta = e.meta ?? {}
    const repeat = meta.repeat === true
    if (e.kind === 'client_snapshot')
      for (const item of meta.api ?? [])
        exchanges.push({
          key: keyOf(...item.key.split(' ')),
          at: 0,
          repeat: true,
          status: item.status,
          body: decode(item.body),
        })
    if (e.kind === 'api_request') {
      const x = { key: keyOf(meta.method ?? 'GET', meta.url), at: at(e), repeat, used: false }
      exchanges.push(x)
      byConnection.set(e.connection_id, x)
    }
    if (e.kind === 'api_response')
      Object.assign(byConnection.get(e.connection_id), {
        status: meta.status ?? 200,
        body: decode(e.body),
        respondAt: at(e),
      })
    if (e.kind === 'stream_open') {
      const s = {
        key: keyOf(meta.method ?? 'GET', meta.url),
        at: at(e),
        repeat,
        used: false,
        status: 200,
        type: 'text/event-stream',
        respondAt: at(e),
        parts: [],
      }
      streams.push(s)
      byConnection.set(e.connection_id, s)
    }
    if (e.kind === 'stream_response')
      Object.assign(byConnection.get(e.connection_id), {
        status: meta.status ?? 200,
        type: meta.content_type,
        respondAt: at(e),
      })
    if (e.kind === 'stream_chunk' || e.kind === 'stream_end')
      byConnection.get(e.connection_id).parts.push({ at: at(e), event: e })
  }
  let start = Date.now()
  const now = () => Date.now() - start
  const unmatched = []
  const pick = (list, key) => {
    const strict = list.find((x) => !x.repeat && !x.used && x.key === key)
    if (strict) return ((strict.used = true), strict)
    // Real network timing lands near, not exactly on, the recorded instant.
    const standing = list.filter((x) => x.repeat && x.key === key)
    return standing.filter((x) => x.at <= now() + TOLERANCE).at(-1) ?? standing[0]
  }
  const sleepUntil = (time) => wait(Math.max(0, time - now()))
  const handle = async (req, res) => {
    const cors = {
      'Access-Control-Allow-Origin': req.headers.origin || '*',
      'Access-Control-Allow-Credentials': 'true',
      'Access-Control-Allow-Headers': req.headers['access-control-request-headers'] || '*',
      'Access-Control-Allow-Methods': 'GET,POST,PUT,PATCH,DELETE,OPTIONS',
    }
    if (req.method === 'OPTIONS') return res.writeHead(204, cors).end()
    for await (const _ of req);
    const key = keyOf(req.method, req.url)
    const stream = pick(streams, key)
    const exchange = stream ? undefined : pick(exchanges, key)
    if (!stream && !exchange) {
      unmatched.push(key)
      return res
        .writeHead(404, { ...cors, 'Content-Type': 'application/json' })
        .end('{"error":"not recorded"}')
    }
    if (exchange) {
      if (!exchange.repeat) await sleepUntil(exchange.respondAt)
      return res
        .writeHead(exchange.status, { ...cors, 'Content-Type': 'application/json' })
        .end(exchange.body)
    }
    // A person sends when they see the previous reply; the recording sent at its own time.
    if (key === 'POST /api/v1/chat') start = Date.now() - stream.at
    if (!stream.repeat) await sleepUntil(stream.respondAt)
    res.writeHead(stream.status, {
      ...cors,
      'Content-Type': stream.type,
      'Cache-Control': 'no-cache',
    })
    let closed = false
    req.on('close', () => (closed = true))
    for (const { at: time, event } of stream.parts) {
      await sleepUntil(time)
      if (closed) return
      if (event.kind === 'stream_end') return res.end()
      res.write(decode(event.body))
    }
  }
  // `localhost` may resolve to either family.
  const servers = ['127.0.0.1', '::1'].map(() => http.createServer(handle))
  return {
    unmatched,
    reset: () => (start = Date.now()),
    listen: () =>
      Promise.all(
        servers.map(
          (server, i) =>
            new Promise((resolve, reject) =>
              server.once('error', reject).listen(PORT, ['127.0.0.1', '::1'][i], resolve)
            )
        )
      ),
    close: () => servers.forEach((server) => (server.closeAllConnections(), server.close())),
  }
}

// The state is final once nothing streams and it stays unchanged for a while.
async function settled(page, win, count) {
  let last = ''
  let since = Date.now()
  for (let t = Date.now(); Date.now() - t < 60000; await wait(200)) {
    const state = await page.evaluate(chatState(win))
    const text = JSON.stringify(state)
    const done =
      state.messages.length >= count && !state.messages.some((m) => m.status === 'streaming')
    if (text !== last) [last, since] = [text, Date.now()]
    else if (done && Date.now() - since > 1500) return state
  }
  throw Error(`state did not settle with ${count} messages: ${last}`)
}

const labPage = await openPage(`${ORIGIN}/chat-motion-lab.html`)
const server = recordingServer({ events: [] })
let production
try {
  // Lab entry: the recording as a client recording, played to its end.
  await labPage.until(`!!document.querySelector('[aria-label="回放模式"]')`)
  const bundle = await labPage.evaluate(`(async()=>{
    const { buildScenario } = await import('/src/features/experience/lab/scenarios.ts')
    return window.bundle = buildScenario(${JSON.stringify(SCENARIO)}).bundle
  })()`)
  const sends = bundle.events
    .filter((e) => e.kind === 'ui_action' && e.meta.action === 'sendMessage')
    .map((e) => e.meta.args)
  const width = await labPage.evaluate(`(()=>{${lab.importBundle('window.bundle')};return 0})()`)
  await labPage.until(lab.ready, 30000, 'Lab ready')
  const frameWidth = await labPage.evaluate(`document.querySelector('iframe').clientWidth`)
  await labPage.evaluate(lab.speed(1))
  await labPage.evaluate(lab.click('播放'))
  const frame = `document.querySelector('iframe').contentWindow`
  const fromLab = await settled(labPage, frame, sends.length * 2)
  assert.equal(await labPage.evaluate(lab.alert), '', 'Lab replay without difference')
  await labPage.screenshot(`${OUT}/fe-b2b-entry-lab.png`)
  void width

  // Production entry: the real app over HTTP against the same recording.
  const live = recordingServer(bundle)
  await live.listen()
  production = await openPage('about:blank')
  await production.call('Storage.clearDataForOrigin', { origin: ORIGIN, storageTypes: 'all' })
  await production.call('Emulation.setDeviceMetricsOverride', {
    width: frameWidth,
    height: 1000,
    deviceScaleFactor: 1,
    mobile: false,
  })
  live.reset()
  await production.call('Page.navigate', { url: `${ORIGIN}${fromLab.route}` })
  await production.until(
    `!!document.querySelector('textarea[aria-label="消息"]')`,
    30000,
    'chat page'
  )
  for (const [i, args] of sends.entries()) {
    await production.until(
      `(()=>{const t=document.querySelector('textarea[aria-label="消息"]');const b=document.querySelector('[aria-label="发送消息"]');return t&&!t.disabled&&b})()`,
      30000,
      'composer ready'
    )
    await production.evaluate(`(()=>{
      const t=document.querySelector('textarea[aria-label="消息"]')
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(t,${JSON.stringify(args[0])})
      t.dispatchEvent(new Event('input',{bubbles:true}))
    })()`)
    await wait(100)
    await production.evaluate(`document.querySelector('[aria-label="发送消息"]').click()`)
    await settled(production, 'window', (i + 1) * 2)
  }
  const fromProduction = await settled(production, 'window', sends.length * 2)
  await production.screenshot(`${OUT}/fe-b2b-entry-production.png`)
  live.close()

  const report = { lab: fromLab, production: fromProduction, unmatched: live.unmatched }
  const { writeFileSync } = await import('node:fs')
  writeFileSync(`${OUT}/fe-b2b-entry-compare.json`, JSON.stringify(report, null, 2))
  assert.deepEqual(fromProduction.messages, fromLab.messages, 'chat store serialization matches')
  assert.deepEqual(fromProduction.rows, fromLab.rows, 'rendered message rows match')
  assert.equal(fromProduction.route, fromLab.route, 'same conversation route')
  assert.deepEqual(production.errors, [], 'no page errors (production)')
  assert.deepEqual(labPage.errors, [], 'no page errors (Lab)')
  console.log(
    JSON.stringify({
      messages: fromLab.messages.length,
      rows: fromLab.rows.length,
      unmatched: live.unmatched,
    })
  )
  console.log('PASS production entry and Lab entry render the same store state and rows')
} finally {
  server.close()
  labPage.close()
  production?.close()
}
