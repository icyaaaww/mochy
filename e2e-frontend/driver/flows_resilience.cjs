// A reply outlives the page that was reading it. The page loses its network
// mid-reply, is closed mid-reply, or is gone before it saw the run start;
// the run goes on, the reply is written once, and a page that looks later
// (or the same page, back online) shows it once. Authority:
// frontend-contract.md 5.4 (a resent runId does not run twice), 8.3 (the
// follower reconnects and converges on the stored history).
'use strict'

const { BASE, marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')
const net = require('./net.cjs')

const FULL = 'One two three four five six seven eight nine ten.'

// waitStored waits until the stored history of session id holds text, which
// the server writes when the round has finished: a reply that ended with no
// page reading it.
async function waitStored(context, id, text) {
  await ui.until(async () => {
    const res = await fetch(`${BASE}/api/v1/sessions/${id}`, { headers: { Cookie: await net.cookies(context) } })
    return res.status === 200 && JSON.stringify(await res.json()).includes(text)
  }, `the stored history of ${id} to hold ${JSON.stringify(text)}`, 30000)
}

// onceAndFinished checks what every one of these flows ends on: the reply
// on screen once, the composer offering send again, the list not showing the
// entry as running, and the upstream asked once.
async function onceAndFinished(t, p, lane, prompt) {
  await t.check('the reply shows once and the run is over', async () => {
    await ui.waitAnswer(p, FULL, 30000)
    await ui.settled(p, 20000)
    const n = await ui.textCount(p, FULL)
    if (n !== 1) throw new Error(`the reply appears ${n} times`)
  }, 'GET /api/v1/sessions/x/tree')
  await t.check('the list does not show it running', async () => {
    const r = ui.row(p, ui.title(prompt))
    await r.waitFor({ timeout: 10000 })
    await ui.until(async () => (await r.getByRole('status', { name: '运行中' }).count()) === 0, 'the row to stop running', 15000)
  }, 'GET /api/v1/sessions/activity')
  await t.check('one upstream call', async () => {
    const calls = (await control.requests(lane)).length
    if (calls !== 1) throw new Error(`${calls} upstream calls, want 1`)
  })
}

const failedResumes = (rec, id) =>
  rec.timeline.filter((e) => e.ev === 'failed' && e.path.startsWith(`/api/v1/sessions/${id}/events`)).length

// The network goes while the reply is half written. Every read fails, the
// open streams are cut, and the page keeps trying to resume, showing what it
// has. The reply ends while the page is offline; when the network is back
// the page shows the whole of it, once. The cut stream is made in the page
// (net.cjs): Chromium's offline mode does not end a response already open.
const offlineMidStream = {
  name: 'offline-mid-stream',
  expectedErrors: [
    {
      method: 'GET',
      path: '/api/v1/.*',
      status: 0,
      failure: 'net::ERR_INTERNET_DISCONNECTED',
      why: 'The flow takes the network away on purpose; every read the page makes while it is away fails, and the page retries them.',
    },
  ],
  async run(t) {
    const lane = 'offline'
    const gate = 'g-offline'
    await control.push(lane, [{ text: FULL, chunks: 8, gate, gate_at: 3 }, ...spare()])
    await net.installStreamCut(t.context)
    const p = await t.page()
    await ui.open(p)
    const prompt = 'go offline ' + marker(lane)
    const id = await ui.sendNew(p, prompt)
    let partial = ''
    await t.step('partial text before the outage', async () => {
      await control.waitReached(gate)
      await ui.until(async () => (partial = await ui.answerText(p)).length > 0, 'partial text')
    }, 'POST /api/v1/chat')
    // The frontend fetches highlight.js and KaTeX, scripts and stylesheets,
    // from a CDN when the page is first idle or a message is first rendered,
    // whichever comes first (main.ts whenIdle, md-editor's MdPreview mount).
    // A fetch still pending when the network goes fails like the reads do,
    // and it is not a request to the server, so the page goes offline only
    // after all four have loaded.
    await t.step('the CDN scripts and stylesheets have loaded', () =>
      p.waitForFunction(() => window.hljs && window.katex &&
        ['md-editor-hlCss', 'md-editor-katexCss'].every((id) => document.getElementById(id)?.sheet)))
    await t.step('the page keeps trying to resume while offline', async () => {
      await t.context.setOffline(true)
      await net.cutStreams(p)
      await ui.until(async () => failedResumes(t.rec, id) >= 2, 'two failed attempts to resume the run', 30000)
    }, 'GET /api/v1/sessions/x/events')
    await t.step('what was shown stays', async () => {
      const got = await ui.answerText(p)
      if (!got.startsWith(partial) || got === FULL) throw new Error(`while offline the page shows ${JSON.stringify(got)}, had ${JSON.stringify(partial)}`)
    })
    await t.step('the reply ends with nobody reading it', async () => {
      await control.release(gate)
      await waitStored(t.context, id, FULL)
    })
    await t.step('the network is back', () => t.context.setOffline(false))
    await onceAndFinished(t, p, lane, prompt)
    await t.check('once after reload', async () => {
      await p.reload()
      await ui.waitAnswer(p, FULL)
      const n = await ui.textCount(p, FULL)
      if (n !== 1) throw new Error(`after reload the reply appears ${n} times`)
    }, 'GET /api/v1/sessions/x/tree')
  },
}

// The page is closed with the reply half written. The run is the server's:
// it finishes, and a page opened afterwards shows the reply once.
const closeMidStream = {
  name: 'close-mid-stream',
  async run(t) {
    const lane = 'closemid'
    const gate = 'g-closemid'
    await control.push(lane, [{ text: FULL, chunks: 8, gate, gate_at: 3 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    const prompt = 'close me ' + marker(lane)
    const id = await ui.sendNew(p, prompt)
    await t.step('partial text, then the page is closed', async () => {
      await control.waitReached(gate)
      await ui.until(async () => (await ui.answerText(p)).length > 0, 'partial text')
      await p.close()
    }, 'POST /api/v1/chat')
    await t.step('the reply ends with nobody reading it', async () => {
      await control.release(gate)
      await waitStored(t.context, id, FULL)
    })
    const q = await t.page()
    await ui.open(q, '/chat/c/' + id)
    await onceAndFinished(t, q, lane, prompt)
  },
}

// The page is gone before it saw the run start: the server took the request
// and answered, the page never read the answer. Sending the same request
// again (same runId, byte for byte: the frontend resends what it froze) joins
// the run that is already there; the model is not asked twice.
const closeBeforeStart = {
  name: 'close-before-start',
  async run(t) {
    const lane = 'closestart'
    const gate = 'g-closestart'
    await control.push(lane, [{ text: FULL, chunks: 4, gate, gate_at: 0 }, ...spare()])
    await net.installStreamCut(t.context)
    const p = await t.page()
    let posted = null
    p.on('request', (q) => {
      if (q.method() === 'POST' && new URL(q.url()).pathname === '/api/v1/chat') posted = q.postData()
    })
    await ui.open(p)
    await p.evaluate(() => window.__withholdChat(true))
    await ui.newChat(p)
    const prompt = 'gone early ' + marker(lane)
    await ui.send(p, prompt)
    await t.step('the server took the run, the page saw nothing', async () => {
      await control.waitReached(gate)
      if (!posted || !JSON.parse(posted).runId) throw new Error(`the chat request carries no runId: ${posted}`)
      if (!/\/local_/.test(p.url())) throw new Error(`the page left its local conversation: ${p.url()}`)
      await p.close()
    }, 'POST /api/v1/chat')
    let run
    let id
    await t.step('the same request joins the run', async () => {
      run = await net.readRun(BASE, t.context, posted)
      const first = await run.next()
      if (!first || first.type !== 'RUN_STARTED') throw new Error(`first event of the resent request: ${JSON.stringify(first)}`)
      id = first.sessionId || first.threadId
      if (!id) throw new Error(`RUN_STARTED names no session: ${JSON.stringify(first)}`)
    }, 'POST /api/v1/chat')
    await t.step('the resent request streams the one reply', async () => {
      await control.release(gate)
      let text = ''
      for (let ev = await run.next(); ev; ev = await run.next()) {
        if (ev.type === 'TEXT_MESSAGE_CONTENT') text += ev.delta
        if (ev.type === 'RUN_ERROR') throw new Error(`run error: ${JSON.stringify(ev)}`)
        if (ev.type === 'RUN_FINISHED') break
      }
      await run.close()
      if (text !== FULL) throw new Error(`streamed ${JSON.stringify(text)}`)
    }, 'POST /api/v1/chat')
    const q = await t.page()
    await ui.open(q, '/chat/c/' + id)
    await onceAndFinished(t, q, lane, prompt)
  },
}

module.exports = [offlineMidStream, closeMidStream, closeBeforeStart]
