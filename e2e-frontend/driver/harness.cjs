// Shared pieces of the browser driver: the upstream control client, the
// per-flow recorder of failed requests, console and page errors and
// rejected stream events, and the step runner.
'use strict'

const BASE = process.env.E2E_BASE
const CONTROL = process.env.E2E_CONTROL

const marker = (lane) => `[[lane:${lane}]]`

// The lanes the running flow pushed replies to, so a failed flow's diag can
// say what the upstream was asked (run.cjs clears it per flow).
const lanes = []

// Upstream control (launch/control.go).
const control = {
  async push(lane, replies) {
    lanes.push(lane)
    const r = await fetch(`${CONTROL}/push`, { method: 'POST', body: JSON.stringify({ lane, replies }) })
    if (r.status !== 204) throw new Error(`push ${lane}: ${r.status} ${await r.text()}`)
  },
  async release(gate) {
    const r = await fetch(`${CONTROL}/release`, { method: 'POST', body: JSON.stringify({ gate }) })
    if (r.status !== 204) throw new Error(`release ${gate}: ${r.status}`)
  },
  async waitReached(gate, ms = 20000) {
    const end = Date.now() + ms
    while (Date.now() < end) {
      if ((await fetch(`${CONTROL}/reached?gate=${gate}`)).status === 204) return
      await sleep(100)
    }
    throw new Error(`upstream never reached gate ${gate}`)
  },
  async requests(lane) {
    return (await fetch(`${CONTROL}/requests?lane=${encodeURIComponent(lane)}`)).json()
  },
  // egress is what the servers sent out through the fake egress proxy
  // (launch/egress.go): [{method, host, path, keyed, status}].
  async egress() {
    return (await fetch(`${CONTROL}/egress`)).json()
  },
  async waitRequests(lane, n, ms = 20000) {
    const end = Date.now() + ms
    for (;;) {
      const got = await control.requests(lane)
      if (got.length >= n) return got
      if (Date.now() > end) throw new Error(`lane ${lane}: ${got.length} upstream requests, want ${n}`)
      await sleep(150)
    }
  },
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

// Spare replies absorb calls the flow does not script (a retry, a title).
const spare = (n = 2) => Array.from({ length: n }, () => ({ text: 'spare reply' }))

// "Failed to load resource" repeats a response the recorder already holds.
const consoleNoise = /^Failed to load resource:/

// E2E_CAPTURE=1 records, per flow, the session reads' responses and every
// chunk of the activity and run streams as the page received them, in
// arrival order (rec.frames, written by run.cjs next to driver.json).
const CAPTURE = process.env.E2E_CAPTURE === '1'
const captured = /\/api\/v1\/(sessions|chat)/
const uncaptured = /\/(inbox|tasks|machine|questions)$/

async function capture(rec, page) {
  const push = (kind, url, body) => rec.frames.push({ ms: Date.now() - rec.t0, kind, url, body })
  // Streams are read through fetch; a tee of each body reports its chunks.
  // Both are awaited: a page that loads before the binding and the script are
  // in place calls a function that is not there yet (a page error).
  await page.exposeFunction('__e2eFrame', (url, chunk) => push('chunk', url, chunk))
  await page.addInitScript(() => {
    const orig = window.fetch
    window.fetch = async (...args) => {
      const res = await orig(...args)
      const url = String(args[0] && args[0].url ? args[0].url : args[0])
      const type = res.headers.get('content-type') || ''
      if (res.body && type.includes('text/event-stream')) {
        const reader = res.clone().body.getReader()
        const dec = new TextDecoder()
        void (async () => {
          for (;;) {
            const { done, value } = await reader.read().catch(() => ({ done: true }))
            if (done) return window.__e2eFrame(url, '<end>')
            const text = dec.decode(value, { stream: true })
            if (text.trim() !== ': keepalive' && text.trim()) window.__e2eFrame(url, text)
          }
        })()
      }
      return res
    }
  })
  page.on('request', (q) => {
    const u = new URL(q.url())
    if (captured.test(u.pathname) && !uncaptured.test(u.pathname)) push('request', q.method() + ' ' + u.pathname, '')
  })
  page.on('response', async (r) => {
    const u = new URL(r.url())
    if (!captured.test(u.pathname) || uncaptured.test(u.pathname)) return
    if ((r.headers()['content-type'] || '').includes('event-stream')) return
    const at = Date.now() - rec.t0
    const body = await r.text().catch(() => '')
    rec.frames.push({ ms: at, kind: 'response', url: r.request().method() + ' ' + u.pathname, status: r.status(), body })
  })
}

// What a flow may see go wrong without failing. A request answered 4xx/5xx
// or failed outright, a stream event the frontend rejected and an uncaught
// page error all fail the flow unless a declaration covers the request:
// {method, path (a regex for the pathname), status (0: the request failed
// without a response, then failure is its errorText), why}. A flow adds its
// own in flow.expectedErrors. The list may only shrink (the pinned copy in
// expected_errors_test.go makes a change show). Not listed: a request the
// page aborts itself on reload or navigation (net::ERR_ABORTED).
const BASELINE_ERRORS = [
  {
    method: 'GET',
    path: '/api/v1/machines',
    status: 404,
    why: 'The deployment has no machines (old: machines.enabled=false; new: single form, no registry), and the frontend asks on every page. Old and new both answer 404.',
  },
]

// Recorder collects one flow's evidence from every page of its context.
class Recorder {
  constructor(expected = []) {
    this.t0 = Date.now()
    this.frames = []
    this.requests = []
    this.console = []
    this.pageErrors = []
    this.rejected = []
    this.expected = expected.map((e) => ({ ...e, re: new RegExp(`^${e.path}$`) }))
    this.pending = []
    this.timeline = [] // the page's /api requests and what came of them, in order
  }

  // trace notes an /api request event; ms counts from the flow's start.
  trace(ev, method, url, extra = {}) {
    const u = new URL(url)
    if (u.pathname.startsWith('/api/')) this.timeline.push({ ms: Date.now() - this.t0, ev, method, path: u.pathname + u.search, ...extra })
  }

  // declared: some declaration covers a request that ended with status
  // (0 for one that failed, then with errorText failure).
  declared(method, pathname, status, failure) {
    return this.expected.some((e) => e.method === method && e.re.test(pathname) && e.status === status && (status !== 0 || e.failure === failure))
  }

  // undeclared lists what the flow saw go wrong that no declaration covers.
  undeclared() {
    const out = []
    for (const r of this.requests) if (!r.expected) out.push(`${r.method} ${r.path} -> ${r.status || r.failure}`)
    for (const e of this.rejected) out.push(`rejected event ${e.type}: ${e.sample.slice(0, 100)}`)
    for (const e of this.pageErrors) out.push(`page error: ${e.split('\n')[0]}`)
    return out
  }

  // attach starts listening to page; with E2E_CAPTURE=1 it resolves once the
  // capture hooks are installed, so await it before the page navigates.
  async attach(page) {
    if (CAPTURE) await capture(this, page)
    page.on('pageerror', (e) => this.pageErrors.push(String(e && e.stack ? e.stack : e).slice(0, 800)))
    page.on('console', (m) => this.onConsole(m))
    page.on('request', (q) => this.trace('request', q.method(), q.url()))
    page.on('response', (r) => {
      this.trace('response', r.request().method(), r.url(), { status: r.status(), instance: r.headers()['x-e2e-instance'] })
      if (r.status() >= 200 && r.status() < 400) return
      this.pending.push(this.onBadResponse(r))
    })
    page.on('requestfailed', (q) => {
      const failure = (q.failure() && q.failure().errorText) || 'failed'
      this.trace('failed', q.method(), q.url(), { failure })
      // A stream the page closes on navigation or reload is not a failure.
      if (failure === 'net::ERR_ABORTED') return
      const u = new URL(q.url())
      this.requests.push({ method: q.method(), path: u.pathname + u.search, status: 0, failure, expected: this.declared(q.method(), u.pathname, 0, failure) })
    })
  }

  async onBadResponse(r) {
    const q = r.request()
    const u = new URL(r.url())
    let body = ''
    try {
      body = (await r.text()).slice(0, 300)
    } catch {
      body = ''
    }
    const entry = { method: q.method(), path: u.pathname + u.search, status: r.status(), body }
    entry.expected = this.declared(entry.method, u.pathname, entry.status)
    this.requests.push(entry)
  }

  onConsole(m) {
    const type = m.type()
    if (type !== 'error' && type !== 'warning') return
    const text = m.text()
    if (CAPTURE && text.startsWith('[sbdbg]')) {
      this.frames.push({ ms: Date.now() - this.t0, kind: 'log', url: '', body: text })
      return
    }
    if (consoleNoise.test(text)) return
    this.console.push({ type, text: text.slice(0, 600) })
    const inv = /\[AG-UI SSE\] Ignore invalid payload:\s*(\S+)\s*([\s\S]*)/.exec(text)
    if (inv) {
      const t = /"type"\s*:\s*"([A-Z_]+)"/.exec(inv[2])
      this.rejected.push({ type: t ? t[1] : '', sample: (inv[1] + ' ' + inv[2]).slice(0, 300) })
    }
  }

  async settle() {
    await Promise.allSettled(this.pending)
  }
}

module.exports = { CAPTURE, BASE, CONTROL, marker, control, lanes, sleep, spare, Recorder, BASELINE_ERRORS }
