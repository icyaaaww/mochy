// Multi-instance chaos flows: during a streaming reply one instance is
// killed (SIGKILL, a crash) or drained (SIGTERM). The instance that
// admitted the chat holds the run, and the proxy hands requests out in
// turn, so a fixed instance name would hit the holder only by luck. Each
// signal therefore runs once against the holder and once against the peer,
// found from the X-E2E-Instance header of the chat response.
//
// The two replies differ, so the page shows which of them it ended with, and
// the upstream's request count says how many model calls that took:
//   KILL the holder: the survivor takes the run over, 2 calls, the page
//     ends with the second reply. The first attempt's partial text may stay
//     folded as interrupted output (interrupted-output.md), its full text
//     never appears.
//   TERM the holder: the drain lets the round finish (1 call, the first
//     reply), or the grace runs out and the survivor takes over (2 calls,
//     the second reply); never the other pairing.
//   either signal at the peer: the run is untouched, 1 call, first reply.
'use strict'

const { CONTROL, marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const FIRST = 'One two three four five six seven eight nine ten.'
const SECOND = 'Alpha beta gamma delta epsilon zeta eta theta iota kappa.'

// streamCut declares that a stream open on the signalled instance is cut
// (the browser sees an incomplete chunked body) and the page reconnects.
const streamCut = (path, why) => ({ method: 'GET', path, status: 0, failure: 'net::ERR_INCOMPLETE_CHUNKED_ENCODING', why })
const killedStreams = [
  streamCut('/api/v1/preferences/events', 'SIGKILL cuts the preferences stream if it was open on the killed instance; the page reconnects to the other.'),
  streamCut('/api/v1/sessions/activity/events', 'SIGKILL cuts the activity stream if it was open on the killed instance; the page reconnects to the other.'),
]
const killedChat = {
  method: 'POST',
  path: '/api/v1/chat',
  status: 0,
  failure: 'net::ERR_INCOMPLETE_CHUNKED_ENCODING',
  why: 'The killed holder was streaming the chat response; the page follows the run on the survivor.',
}
const drainedChat = {
  method: 'POST',
  path: '/api/v1/chat',
  status: 0,
  failure: 'net::ERR_INCOMPLETE_CHUNKED_ENCODING',
  why: 'Drain closes the streams still open on the holder when it stops (wire.Runtime.Drain); the reply was complete and the page reads the rest from the events stream.',
}
const declared = {
  KILL: { holder: [...killedStreams, killedChat], peer: killedStreams },
  TERM: { holder: [drainedChat], peer: [] },
}

const outcomes = {
  KILL: { holder: [{ calls: 2, text: SECOND }], peer: [{ calls: 1, text: FIRST }] },
  TERM: { holder: [{ calls: 1, text: FIRST }, { calls: 2, text: SECOND }], peer: [{ calls: 1, text: FIRST }] },
}

const instances = {
  async list() {
    const r = await fetch(`${CONTROL}/instances`)
    if (r.status !== 200) throw new Error(`instances ${r.status}`)
    return r.json()
  },
  async signal(instance, signal) {
    const r = await fetch(`${CONTROL}/signal`, { method: 'POST', body: JSON.stringify({ instance, signal }) })
    if (r.status !== 204) throw new Error(`signal ${signal} ${instance}: ${r.status} ${await r.text()}`)
  },
  async restart(instance) {
    const r = await fetch(`${CONTROL}/restart`, { method: 'POST', body: JSON.stringify({ instance }) })
    if (r.status !== 204) throw new Error(`restart ${instance}: ${r.status} ${await r.text()}`)
  },
  // allUp restarts what is down (a restart of a running instance is a
  // no-op, and one still draining is restarted once it has exited) until
  // the proxy routes to every instance.
  async allUp() {
    await ui.until(async () => {
      const { names, ready } = await instances.list()
      for (const name of names.filter((n) => !ready[n])) await instances.restart(name)
      return names.every((n) => ready[n])
    }, 'every instance ready at the proxy', 90000)
  },
}

// holderOf is the instance that answered the chat POST, which is where the
// run is admitted and held.
function holderOf(rec) {
  const r = rec.timeline.find((e) => e.ev === 'response' && e.method === 'POST' && e.path === '/api/v1/chat')
  if (!r || !r.instance) throw new Error('the chat response carries no instance header')
  return r.instance
}

// chaos builds the flow that sends sig to the holder or the peer mid-reply.
function chaos(sig, role) {
  const lane = `chaos-${sig.toLowerCase()}-${role}`
  const gate = `g-${lane}`
  const acceptable = outcomes[sig][role]
  return {
    name: lane,
    modes: ['multi'],
    expectedErrors: declared[sig][role],
    async run(t) {
      await t.step('both instances up', () => instances.allUp())
      // The first reply holds mid-stream; the second serves a takeover.
      await control.push(lane, [{ text: FIRST, chunks: 8, gate, gate_at: 3 }, { text: SECOND, chunks: 8 }, ...spare()])
      const p = await t.page()
      await ui.open(p)
      // The lane leads the prompt, so each flow's auto title is distinct.
      const prompt = `${lane} ${marker(lane)}`
      await ui.sendNew(p, prompt)
      let partial = ''
      await t.step('partial text before the signal', async () => {
        await control.waitReached(gate)
        await ui.until(async () => (partial = await ui.answerText(p)).length > 0, 'partial text')
      }, 'POST /api/v1/chat')
      const held = holderOf(t.rec)
      const target = role === 'holder' ? held : (await instances.list()).names.find((n) => n !== held)
      await t.step(`${sig} the ${role}`, async () => {
        await instances.signal(target, sig)
        // A drained instance leaves the proxy's rotation; the gate is
        // released after that, inside the drain grace, so the holder can end its round.
        if (sig === 'TERM') await ui.until(async () => !(await instances.list()).ready[target], `${target} to leave the proxy`)
      })
      await control.release(gate)
      let done
      await t.check('reply finishes with one of the expected texts', async () => {
        await ui.until(async () => {
          const got = await ui.answerText(p)
          done = acceptable.find((o) => o.text === got)
          return done !== undefined
        }, `a reply in ${JSON.stringify(acceptable.map((o) => o.text))} (killed ${target}, holder ${held}; last ${JSON.stringify(partial)})`, 40000)
        await ui.settled(p, 20000)
      }, 'GET /api/v1/sessions/x/stream')
      if (!done) return
      const other = done.text === SECOND ? FIRST : SECOND
      await t.check('text appears once, the other reply never completes', async () => {
        const n = await ui.textCount(p, done.text)
        const m = await ui.textCount(p, other)
        if (n !== 1 || m !== 0) throw new Error(`${JSON.stringify(done.text)} appears ${n} times, ${JSON.stringify(other)} ${m} times`)
      }, 'GET /api/v1/sessions/x/stream')
      await t.check('after reload: once, finished', async () => {
        await p.reload()
        await ui.waitAnswer(p, done.text, 20000)
        const n = await ui.textCount(p, done.text)
        if (n !== 1) throw new Error(`after reload the text appears ${n} times`)
      }, 'GET /api/v1/sessions/x/tree')
      await t.check('list shows it finished', async () => {
        const r = ui.row(p, ui.title(prompt))
        await r.waitFor({ timeout: 10000 })
        await ui.until(async () => (await r.getByRole('status', { name: '运行中' }).count()) === 0, 'the row to stop running', 15000)
      }, 'GET /api/v1/sessions')
      // Last, so a model call made late would be counted too.
      await t.check(`upstream calls: ${done.calls} (${done.calls === 2 ? 'the survivor took the run over' : 'the run was not taken over'})`, async () => {
        const calls = (await control.requests(lane)).length
        if (calls !== done.calls) throw new Error(`${calls} upstream calls, want ${done.calls} for a reply of ${JSON.stringify(done.text)} (${sig} on ${target}, holder ${held})`)
      })
    },
  }
}

module.exports = [chaos('KILL', 'holder'), chaos('KILL', 'peer'), chaos('TERM', 'holder'), chaos('TERM', 'peer')]
