'use strict'

const { marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const STREAMED = 'Alpha beta gamma delta epsilon zeta.'

const load = {
  name: 'load',
  async run(t) {
    const p = await t.page()
    await t.step('index 200', async () => {
      const resp = await p.goto('/')
      if (!resp || resp.status() !== 200) throw new Error(`index status ${resp && resp.status()}`)
    }, 'GET /')
    await t.step('health 200 with version', async () => {
      const r = await p.request.get('/api/health')
      const body = await r.json().catch(() => ({}))
      if (r.status() !== 200 || !body.version) throw new Error(`health ${r.status()} ${JSON.stringify(body)}`)
    }, 'GET /api/health')
    await t.step('sidebar renders', async () => {
      await p.getByRole('heading', { name: '消息', level: 2 }).waitFor()
      await p.getByRole('button', { name: '新建对话' }).waitFor()
      await p.getByRole('textbox', { name: '搜索对话' }).waitFor()
    }, 'GET /')
  },
}

const newConversation = {
  name: 'new-conversation',
  async run(t) {
    await control.push('newc', [{ text: 'first reply' }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await t.step('new chat is local', () => ui.newChat(p))
    await t.step('first send creates a thread and the URL changes', async () => {
      await ui.send(p, 'start a thread ' + marker('newc'))
      await p.waitForURL((u) => !u.pathname.includes('/local_') && /\/chat\/c\/[^/]+$/.test(u.pathname), { timeout: 20000 })
    }, 'POST /api/v1/chat')
    await t.step('thread exists on the server', async () => {
      const r = await p.request.get('/api/v1/sessions/' + ui.conversationId(p))
      if (r.status() !== 200) throw new Error(`GET session ${r.status()}`)
    }, 'GET /api/v1/sessions/x')
  },
}

const stream = {
  name: 'send-stream',
  async run(t) {
    await control.push('stream', [{ text: STREAMED, chunks: 6 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'stream please ' + marker('stream'))
    const seen = new Set()
    await t.step('reply grows in at least two steps', async () => {
      await ui.until(async () => {
        const s = await ui.answerText(p)
        if (s && s !== STREAMED && STREAMED.startsWith(s)) seen.add(s)
        return s === STREAMED
      }, 'the full streamed text', 20000)
      if (seen.size < 2) throw new Error(`saw ${seen.size} partial states: ${JSON.stringify([...seen])}`)
    }, 'POST /api/v1/chat')
    await t.step('ends with the exact text', async () => {
      await ui.settled(p)
      const s = await ui.answerText(p)
      if (s !== STREAMED) throw new Error(`final text ${JSON.stringify(s)}`)
    }, 'POST /api/v1/chat')
    await t.step('still there after reload', async () => {
      await p.reload()
      await ui.waitAnswer(p, STREAMED)
      const s = await ui.answerText(p)
      if (s !== STREAMED) throw new Error(`after reload ${JSON.stringify(s)}`)
    }, 'GET /api/v1/sessions/x/tree')
  },
}

const stop = {
  name: 'stop',
  async run(t) {
    const full = 'Partial words here then more after the gate'
    await control.push('stop', [{ text: full, chunks: 6, gate: 'gstop', gate_at: 3 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'stop me ' + marker('stop'))
    let partial = ''
    await t.step('gated reply shows partial text', async () => {
      await control.waitReached('gstop')
      await ui.until(async () => (partial = await ui.answerText(p)).length > 0, 'partial text')
    }, 'POST /api/v1/chat')
    await t.step('stop button: cancel 200', async () => {
      const resp = p.waitForResponse((r) => /\/cancel$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST')
      await p.getByRole('button', { name: '停止生成', exact: true }).click()
      const r = await resp
      if (r.status() !== 200) throw new Error(`cancel ${r.status()}`)
    }, 'POST /api/v1/sessions/x/cancel')
    await control.release('gstop')
    await t.step('partial text stays and the stopped state shows', async () => {
      await ui.frame(p).getByText('本轮已停止').first().waitFor()
      const s = await ui.answerText(p)
      if (!s.startsWith(partial) || s === full) throw new Error(`after stop ${JSON.stringify(s)}, partial ${JSON.stringify(partial)}`)
    }, 'POST /api/v1/sessions/x/cancel')
    await t.step('still stopped after reload', async () => {
      await p.reload()
      // partial can be one letter, which any text on the page matches: wait
      // for the loaded history (the turn's own text), then the reply.
      await ui.waitAnswer(p, 'stop me ')
      await ui.until(async () => (await ui.answerText(p)).length > 0, 'the stopped reply after reload')
      if ((await ui.textCount(p, full)) > 0) throw new Error('the full text appeared after reload')
    }, 'GET /api/v1/sessions/x/tree')
  },
}

module.exports = [load, newConversation, stream, stop, ...require('./flows_chat2.cjs')]
