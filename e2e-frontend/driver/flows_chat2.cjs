'use strict'

const { marker, control, sleep, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const cont = {
  name: 'continue',
  async run(t) {
    const first = 'Truncated first half'
    const second = 'and the second half.'
    await control.push('cont', [{ text: first, chunks: 2, finish_reason: 'length' }, { text: second, chunks: 2 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'continue me ' + marker('cont'))
    const button = p.getByRole('button', { name: '继续运行', exact: true })
    await t.step('truncated reply shows the continue button', async () => {
      // The truncated text may fold under "已中断的输出" as soon as it lands,
      // so it is waited for in the DOM, not on screen.
      await ui.frame(p).getByText(first).first().waitFor({ state: 'attached', timeout: 20000 })
      await button.waitFor()
    }, 'POST /api/v1/chat')
    await t.step('continue appends without repeating the partial text', async () => {
      const resp = p.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/chat' && r.request().method() === 'POST')
      await button.click()
      const r = await resp
      if (r.status() !== 200) throw new Error(`continue POST ${r.status()}`)
      await ui.waitAnswer(p, second)
      await ui.settled(p)
      const last = await ui.answerText(p)
      if (last.includes(first)) throw new Error(`continued reply repeats the partial text: ${JSON.stringify(last)}`)
      const n = await ui.textCount(p, first)
      if (n !== 1) throw new Error(`partial text appears ${n} times`)
    }, 'POST /api/v1/chat')
  },
}

const askArgs = {
  questions: [
    { question: 'Which DB?', header: 'Database', multiSelect: false, options: [
      { label: 'Postgres', description: 'Relational, open source' },
      { label: 'MySQL', description: 'Relational, widely hosted' }] },
    { question: 'Which features?', header: 'Features', multiSelect: true, options: [
      { label: 'Auth', description: 'Sign-in and accounts' },
      { label: 'Billing', description: 'Plans and invoices' }] },
  ],
}

const ask = {
  name: 'ask-answer',
  async run(t) {
    await control.push('ask', [
      { calls: [{ Name: 'AskUserQuestion', Args: JSON.stringify(askArgs) }] },
      { text: 'Postgres with auth and billing' },
      ...spare(),
    ])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'ask me ' + marker('ask'))
    const db = ui.frame(p).getByRole('group', { name: /Which DB\?/ })
    const features = ui.frame(p).getByRole('group', { name: /Which features\?/ })
    await t.step('question card shows both prompts', async () => {
      await db.waitFor({ timeout: 20000 })
      await features.waitFor()
    }, 'GET /api/v1/sessions/x/questions')
    await t.step('answering posts 200', async () => {
      // The inputs are visually hidden; their labels take the click.
      await db.getByText('Postgres', { exact: true }).click()
      await features.getByText('Auth', { exact: true }).click()
      await features.getByText('Billing', { exact: true }).click()
      const resp = p.waitForResponse((r) => /\/questions\/[^/]+\/answer$/.test(new URL(r.url()).pathname))
      await ui.frame(p).getByRole('button', { name: '提交', exact: true }).click()
      const r = await resp
      if (r.status() !== 200) throw new Error(`answer ${r.status()} ${await r.text()}`)
    }, 'POST /api/v1/sessions/x/questions/c/answer')
    await t.step('the card settles', async () => {
      await ui.frame(p).getByRole('button', { name: '提交', exact: true }).waitFor({ state: 'detached', timeout: 15000 })
      await ui.waitAnswer(p, 'Postgres with auth and billing')
    }, 'GET /api/v1/sessions/x/events')
    await t.step('the next upstream request carries the answer', async () => {
      const reqs = await control.waitRequests('ask', 2)
      const tool = reqs[1].messages.find((m) => m.role === 'tool')
      if (!tool || !tool.text.includes('Postgres') || !tool.text.includes('Billing')) {
        throw new Error(`second request's tool message: ${JSON.stringify(tool)}`)
      }
    }, 'POST /api/v1/sessions/x/questions/c/answer')
  },
}

// A reply that thinks is named by how long it thought (eino-flow-ui #264,
// backend #163): the thought streams, the reply holds at a gate for about
// two seconds, and the folded thought reads "思考 N 秒" with N the measured
// time, the same after reload (extra._reasoning_ms).
const THINK_HOLD_MS = 2000
const reasoningDuration = {
  name: 'reasoning-duration',
  async run(t) {
    const answer = 'Thought it through.'
    await control.push('think', [{ reasoning: 'Weighing the options first.', text: answer, gate: 'gthink', gate_at: 0 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'think first ' + marker('think'))
    const label = () => ui.frame(p).locator('.reasoning-section').getByText(/^思考 \d+ 秒$/).first()
    let shown = ''
    await t.step('the thought streams before the reply', async () => {
      await control.waitReached('gthink')
      await ui.frame(p).getByText('Weighing the options first.').first().waitFor({ state: 'attached' })
      await sleep(THINK_HOLD_MS)
      await control.release('gthink')
    }, 'POST /api/v1/chat')
    await t.step('the folded thought names its time', async () => {
      await ui.waitAnswer(p, answer)
      await ui.settled(p)
      await label().waitFor().catch(async (e) => {
        const all = await ui.frame(p).locator('.reasoning-section').allInnerTexts()
        throw new Error(`reasoning section ${JSON.stringify(all)}: ${e.message}`)
      })
      shown = (await label().innerText()).trim()
      const s = Number(/\d+/.exec(shown)[0])
      if (s < THINK_HOLD_MS / 1000 || s > THINK_HOLD_MS / 1000 + 2) throw new Error(`${JSON.stringify(shown)} for a ~${THINK_HOLD_MS}ms thought`)
    }, 'GET /api/v1/sessions/x/stream')
    await t.step('the same time after reload', async () => {
      await p.reload()
      await ui.waitAnswer(p, answer)
      await label().waitFor()
      const again = (await label().innerText()).trim()
      if (again !== shown) throw new Error(`after reload ${JSON.stringify(again)}, before ${JSON.stringify(shown)}`)
    }, 'GET /api/v1/sessions/x/tree')
  },
}

module.exports = [cont, ask, reasoningDuration]
