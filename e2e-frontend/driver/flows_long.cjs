// One conversation used for a long time, the way a person uses it: plain
// turns, a tool card, a question answered, a message queued behind a reply, a
// stop, a regenerate, a reload, a second tab joining a reply in progress, an
// edit that opens a branch and the way back. Every reply is written once and
// the upstream is asked exactly as many times as the script has replies.
// Authority: frontend-contract.md 7.4 (tool cards), 8.3 (follow a run, page
// load resumes), 12 (queue), 13 (question card), verification.md 2.7.
'use strict'

const { marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const LANE = 'long'
const user = (n, what = '') => `T${String(n).padStart(2, '0')} ${what}${marker(LANE)}`
const answer = (n, what = 'done.') => `Answer R${String(n).padStart(2, '0')} ${what}`

// Two questions: the card is submitted by its button. A card of one question
// is submitted by choosing, and that click also reports the page as engaged,
// so the answer can reach the server before the report, which then gets 409
// (the question is no longer pending); ask-answer uses two questions too.
const askArgs = {
  questions: [
    { question: 'Which store?', header: 'Store', multiSelect: false, options: [
      { label: 'Postgres', description: 'Relational, open source' },
      { label: 'SQLite', description: 'Embedded' }] },
    { question: 'Which extras?', header: 'Extras', multiSelect: true, options: [
      { label: 'Backups', description: 'Nightly copies' },
      { label: 'Metrics', description: 'Dashboards' }] },
  ],
}

const prev = (p) => p.getByRole('button', { name: '上一个分支' })
const next = (p) => p.getByRole('button', { name: '下一个分支' })

// once checks text is in the conversation exactly once.
async function once(p, text) {
  const n = await ui.textCount(p, text)
  if (n !== 1) throw new Error(`${JSON.stringify(text)} appears ${n} times`)
}

// partialAfter waits for the text of a reply that is not one of the first
// `before` bubbles: in a long conversation the last bubble is the previous
// turn's whole reply until this turn's own bubble exists, and its text is not
// this turn's partial.
async function partialAfter(p, before, what) {
  let text = ''
  await ui.until(async () => (await ui.answers(p).count()) > before && (text = await ui.answerText(p)).length > 0, what)
  return text
}

// readsOf counts the answers the page got to its "mark read" request. It sends
// one once a run has ended and the page holds the stored ids of the turn.
const readsOf = (t) => t.rec.timeline.filter((e) => e.ev === 'response' && e.method === 'POST' && /\/read$/.test(e.path)).length

// turn sends text and waits for its reply to be written and the run to end.
async function turn(p, text, reply) {
  await ui.send(p, text)
  await ui.waitAnswer(p, reply)
  await ui.settled(p)
  await once(p, reply)
}

// The script, in the order the upstream is asked. A reply that holds at a
// gate is released by the step that waits for it.
const replies = [
  { text: answer(1) },
  { calls: [{ Name: 'TaskStop', Args: JSON.stringify({ task_id: 'nope-123' }) }] },
  { text: answer(2, 'after the tool.') },
  { calls: [{ Name: 'AskUserQuestion', Args: JSON.stringify(askArgs) }] },
  { text: answer(3, 'after the question.') },
  ...Array.from({ length: 9 }, (_, i) => ({ text: answer(4 + i) })),
  { text: answer(13, 'is written slowly.'), chunks: 6, gate: 'g-long13', gate_at: 2 },
  { text: answer(14, 'for the queued note.') },
  { text: answer(15, 'is written until stopped.'), chunks: 6, gate: 'g-long15', gate_at: 3 },
  { text: answer(16) },
  { text: answer(17, 'is the second try.') },
  { text: answer(18, 'is read by two tabs.'), chunks: 6, gate: 'g-long18', gate_at: 3 },
  { text: answer(19, 'is on the edited branch.') },
]

const longMixedSession = {
  name: 'long-mixed-session',
  timeoutMs: 240000,
  expectedErrors: [
    {
      method: 'GET',
      path: '/api/v1/sessions/[^/]+/events',
      status: 404,
      why: 'Switching to a branch whose run has ended probes its event stream once; the old server answers 404 run not found where it has nothing left to replay (frontend-contract 8.2) and the page reads the stored history instead.',
    },
  ],
  async run(t) {
    await control.push(LANE, [...replies, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.newChat(p)
    const first = user(1)
    await t.step('turn 1: plain text opens the conversation', async () => {
      await ui.send(p, first)
      await p.waitForURL((u) => /\/chat\/c\/[^/]+$/.test(u.pathname) && !u.pathname.includes('/local_'), { timeout: 20000 })
      await ui.waitAnswer(p, answer(1))
      await ui.settled(p)
      await once(p, answer(1))
    }, 'POST /api/v1/chat')

    await t.step('turn 2: a tool card, then the reply', async () => {
      await turn(p, user(2), answer(2, 'after the tool.'))
      if ((await ui.textCount(p, 'background task not found')) < 1) throw new Error('the tool card shows no result')
    }, 'POST /api/v1/chat')

    await t.step('turn 3: a question is answered, then the reply', async () => {
      await ui.send(p, user(3))
      const store = ui.frame(p).getByRole('group', { name: /Which store\?/ })
      const extras = ui.frame(p).getByRole('group', { name: /Which extras\?/ })
      await store.waitFor({ timeout: 20000 })
      await store.getByText('Postgres', { exact: true }).click()
      await extras.getByText('Backups', { exact: true }).click()
      const resp = p.waitForResponse((r) => /\/questions\/[^/]+\/answer$/.test(new URL(r.url()).pathname))
      await ui.frame(p).getByRole('button', { name: '提交', exact: true }).click()
      const r = await resp
      if (r.status() !== 200) throw new Error(`answer ${r.status()} ${await r.text()}`)
      await ui.waitAnswer(p, answer(3, 'after the question.'))
      await ui.settled(p)
      await once(p, answer(3, 'after the question.'))
    }, 'POST /api/v1/sessions/x/questions/c/answer')

    await t.step('turns 4 to 12: nine plain turns, each reply once', async () => {
      for (let n = 4; n <= 12; n++) await turn(p, user(n), answer(n))
    }, 'POST /api/v1/chat')

    const note = user(14, 'queued note ')
    await t.step('turn 13: a note sent mid-reply is queued, delivered when the run ends and answered', async () => {
      await ui.send(p, user(13))
      await control.waitReached('g-long13')
      const queued = p.getByRole('region', { name: '排队消息' }).locator('li').filter({ hasText: note })
      await ui.send(p, note)
      await queued.waitFor()
      await control.release('g-long13')
      await ui.waitAnswer(p, answer(13, 'is written slowly.'))
      await ui.waitAnswer(p, answer(14, 'for the queued note.'))
      await ui.settled(p)
      await queued.waitFor({ state: 'detached' })
      await once(p, answer(13, 'is written slowly.'))
      await once(p, answer(14, 'for the queued note.'))
      await once(p, note)
    }, 'POST /api/v1/sessions/x/inbox')

    let partial = ''
    await t.step('turn 15: stopped mid-reply keeps the partial text', async () => {
      const bubbles = await ui.answers(p).count()
      await ui.send(p, user(15))
      await control.waitReached('g-long15')
      partial = await partialAfter(p, bubbles, 'partial text of turn 15')
      const resp = p.waitForResponse((r) => /\/cancel$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST')
      await p.getByRole('button', { name: '停止生成', exact: true }).click()
      if ((await resp).status() !== 200) throw new Error('cancel failed')
      await control.release('g-long15')
      await ui.frame(p).getByText('本轮已停止').first().waitFor()
      const full = answer(15, 'is written until stopped.')
      const got = await ui.answerText(p)
      if (!got.startsWith(partial) || got === full) throw new Error(`after the stop ${JSON.stringify(got)}, partial ${JSON.stringify(partial)}`)
    }, 'POST /api/v1/sessions/x/cancel')

    await t.step('reload: the history is there once, the stopped reply stays stopped', async () => {
      await p.reload()
      // The partial text seen at the first chunk can be one letter, which any
      // text on the page matches: the loaded history is the turn's own text.
      await ui.waitAnswer(p, user(15))
      await ui.until(async () => (await ui.answerText(p)).length > 0, 'the stopped reply after reload')
      if ((await ui.textCount(p, answer(15, 'is written until stopped.'))) > 0) throw new Error('the stopped reply is whole after reload')
      const n = await ui.textCount(p, user(15))
      if (n !== 1) throw new Error(`the stopped turn appears ${n} times after reload`)
    }, 'GET /api/v1/sessions/x/tree')

    await t.step('turn 16 after the stop, then regenerate it', async () => {
      const reads = readsOf(t)
      await turn(p, user(16), answer(16))
      // A retry pressed before the page holds the stored ids of the turn has no
      // stored parent to branch from, and is stored as a plain resend.
      await ui.until(async () => readsOf(t) > reads, 'the page to mark turn 16 read')
      await ui.messageAction(p, answer(16), '重试')
      await ui.waitAnswer(p, answer(17, 'is the second try.'))
      await ui.settled(p)
      await once(p, answer(17, 'is the second try.'))
      const row = ui.answers(p).last().locator('xpath=ancestor::*[contains(@class,"chat-share-message-row")]')
      await row.getByText('2/2', { exact: true }).waitFor({ timeout: 8000 }).catch(async (e) => {
        const rows = await ui.frame(p).locator('.chat-share-message-row').evaluateAll((es) => es.slice(-4).map((x) => (x.innerText || '').replace(/\s+/g, ' ').slice(0, 160)))
        throw new Error(`no 2/2 on the regenerated answer; last rows ${JSON.stringify(rows)}: ${e.message}`)
      })
    }, 'POST /api/v1/chat')

    const b = await t.page()
    await t.step('turn 18: a second tab opened mid-reply follows it to the end', async () => {
      const bubbles = await ui.answers(p).count()
      await ui.send(p, user(18))
      await control.waitReached('g-long18')
      await partialAfter(p, bubbles, 'partial text of turn 18')
      // The branch the first tab is on now, not the one turn 1 ran on: the
      // regenerate moved the conversation to a new branch (a branch is a session).
      await ui.open(b, new URL(p.url()).pathname)
      await ui.until(async () => (await ui.answerText(b)).length > 0, 'partial text on the second tab')
      await control.release('g-long18')
      const full = answer(18, 'is read by two tabs.')
      for (const page of [p, b]) {
        await ui.waitAnswer(page, full)
        await ui.settled(page)
        await once(page, full)
      }
    }, 'GET /api/v1/sessions/x/events')

    const edited = user(16, 'edited ')
    await t.step('edit turn 16: a new branch answers, the way back shows the old one', async () => {
      await ui.messageAction(p, user(16), '编辑')
      await p.getByRole('textbox', { name: '编辑消息内容' }).fill(edited)
      await p.getByRole('button', { name: '确认编辑', exact: true }).click()
      await ui.waitAnswer(p, answer(19, 'is on the edited branch.'))
      await ui.settled(p)
      await once(p, answer(19, 'is on the edited branch.'))
      // The branch pagers come from the stored tree. The page re-reads it after
      // the run ends, and a read that lands late leaves the pager as it was
      // before the edit (a frontend limit, the same on the old server:
      // regenerate and switch-branch fail alike with slow reads), so the way
      // back starts from the stored history.
      await p.reload()
      await ui.waitAnswer(p, answer(19, 'is on the edited branch.'))
      await ui.settled(p)
      // Back on the original turn 16 the conversation shows its first
      // answer (the old system does too); the regenerated answer, and with it
      // turns 17 and 18, is one step on.
      await prev(p).first().click()
      await ui.until(async () => {
        const all = await ui.frame(p).innerText()
        return all.includes(answer(16)) && !all.includes(answer(19, 'is on the edited branch.'))
      }, 'the original turn 16 with its first answer and without the edited branch')
      await next(p).last().click()
      await ui.until(async () => {
        const all = await ui.frame(p).innerText()
        return all.includes(answer(17, 'is the second try.')) && all.includes(answer(18, 'is read by two tabs.'))
      }, 'the regenerated answer with turn 18 after it')
      await next(p).first().click()
      await ui.waitAnswer(p, answer(19, 'is on the edited branch.'))
    }, 'POST /api/v1/chat')

    await t.check('the upstream was asked once per scripted reply', async () => {
      const calls = (await control.requests(LANE)).length
      if (calls !== replies.length) throw new Error(`${calls} upstream calls, want ${replies.length}`)
    })
  },
}

module.exports = [longMixedSession]
