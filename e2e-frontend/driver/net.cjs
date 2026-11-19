// Faults a flow plants in the page's network, and a reader of the chat
// stream for what a page that is gone cannot read. Chromium's
// context.setOffline blocks new requests but leaves an open response
// stream flowing, so a dropped connection is made where the page reads it:
// the body of an event stream errors the way a reset connection does.
'use strict'

// installStreamCut wraps window.fetch before any script of the page runs:
// the body of every text/event-stream response becomes a stream
// window.__cutStreams() can break (the page's reader then rejects with a
// TypeError, the frontend's retryable network error). It also makes
// window.__withholdChat(true) hold the response of POST /api/v1/chat back
// from the page after the request went out and the server answered: the
// page never sees the first frame.
async function installStreamCut(context) {
  await context.addInitScript(() => {
    const orig = window.fetch
    const open = new Set()
    let withhold = false
    window.__cutStreams = () => {
      for (const cut of open) cut()
      open.clear()
    }
    window.__withholdChat = (on) => {
      withhold = on
    }
    window.fetch = async (...args) => {
      const res = await orig(...args)
      const req = args[0]
      const url = String(req && req.url ? req.url : req)
      const method = String((args[1] && args[1].method) || (req && req.method) || 'GET').toUpperCase()
      if (withhold && method === 'POST' && new URL(url, location.href).pathname === '/api/v1/chat') {
        await new Promise(() => {})
      }
      if (!res.body || !(res.headers.get('content-type') || '').includes('text/event-stream')) return res
      const reader = res.body.getReader()
      let cut
      const body = new ReadableStream({
        start(controller) {
          cut = () => {
            controller.error(new TypeError('network error'))
            reader.cancel().catch(() => {})
          }
          open.add(cut)
        },
        async pull(controller) {
          const { done, value } = await reader.read().catch(() => ({ done: true }))
          if (done) {
            open.delete(cut)
            controller.close()
          } else {
            controller.enqueue(value)
          }
        },
        cancel() {
          open.delete(cut)
          return reader.cancel()
        },
      })
      Object.defineProperty(res, 'body', { value: body })
      return res
    }
  })
}

// cutStreams breaks every open event stream of the page.
async function cutStreams(page) {
  await page.evaluate(() => window.__cutStreams())
}

// cookies is the Cookie header the context's pages send, for a request made
// from here as the same user (none when the server grants no cookie).
async function cookies(context) {
  return (await context.cookies()).map((c) => `${c.name}=${c.value}`).join('; ')
}

// readRun posts a chat request from here, outside any page, as the user of
// context, and returns its stream parsed into events as it arrives: next()
// resolves with the next event, or null once the stream ended; close()
// abandons it.
async function readRun(base, context, body) {
  const res = await fetch(`${base}/api/v1/chat`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream', Cookie: await cookies(context) },
    body,
  })
  if (res.status !== 200) throw new Error(`resent chat: ${res.status} ${await res.text()}`)
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ''
  const queue = []
  let ended = false
  const fill = async () => {
    const { done, value } = await reader.read()
    if (done) {
      ended = true
      return
    }
    buf += dec.decode(value, { stream: true }).replace(/\r\n/g, '\n')
    for (let i = buf.indexOf('\n\n'); i >= 0; i = buf.indexOf('\n\n')) {
      const block = buf.slice(0, i)
      buf = buf.slice(i + 2)
      const data = block.split('\n').filter((l) => l.startsWith('data:')).map((l) => l.slice(5).trim()).join('\n')
      if (!data || data === '[DONE]') continue
      try {
        queue.push(JSON.parse(data))
      } catch {
        // a frame that is not an event (a comment, a keepalive) carries no data
      }
    }
  }
  return {
    async next() {
      while (!queue.length && !ended) await fill()
      return queue.shift() || null
    },
    close: () => reader.cancel().catch(() => {}),
  }
}

module.exports = { installStreamCut, cutStreams, cookies, readRun }
