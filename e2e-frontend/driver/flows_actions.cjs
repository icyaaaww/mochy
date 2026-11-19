// Interface paths the other flows do not walk: unpin and the unread mark on
// a list row, a message queued behind a running reply and taken back, and
// the Agent draft saved as a preset. Authority: frontend-contract.md 11.5
// (read and unread), 12.1 and 12.3 (queue, withdraw), 15.1 (pin) and 17.1
// (agents).
'use strict'

const { marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const isPut = (path) => (r) => r.request().method() === 'PUT' && new URL(r.url()).pathname === path

// Pin and unpin move a row above and back below the newer one; the unread
// mark is set and cleared by hand on a row that is not open, and each state
// survives a reload.
const pinAndUnread = {
  name: 'list-pin-unread',
  async run(t) {
    const aText = 'Older topic to pin ' + marker('pinA')
    const bText = 'Newer topic on top ' + marker('pinB')
    await control.push('pinA', [{ text: 'reply to the older one' }, ...spare()])
    await control.push('pinB', [{ text: 'reply to the newer one' }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    const a = ui.title(aText)
    const b = ui.title(bText)
    // The chat stream ends before the activity stream reports the run
    // finished. A row left in that gap is marked unread (the page was no
    // longer on it), so each conversation is left only once its row shows
    // neither running nor unread.
    const quiet = async (title) => {
      await ui.row(p, title).waitFor()
      await ui.until(async () => (await ui.row(p, title).getByRole('status').count()) === 0, `the row ${JSON.stringify(title)} to show no status`)
    }
    const aId = await ui.sendNew(p, aText)
    await ui.waitAnswer(p, 'reply to the older one')
    await ui.settled(p)
    await quiet(a)
    await ui.sendNew(p, bText)
    await ui.waitAnswer(p, 'reply to the newer one')
    await ui.settled(p)
    await quiet(b)
    // The list also holds the rows of flows that ran before on this server (a
    // pinned one among them), so the order asserted is that of this flow's two.
    const order = (first, second) => ui.until(async () => {
      const rows = await ui.rowTitles(p)
      const i = rows.indexOf(first)
      const j = rows.indexOf(second)
      return i >= 0 && j >= 0 && i < j
    }, `${JSON.stringify(first)} above ${JSON.stringify(second)}`)
    await t.step('newest first', () => order(b, a))
    await t.step('pin puts the older one on top', async () => {
      const resp = p.waitForResponse((r) => r.request().method() === 'PATCH')
      await ui.rowAction(p, a, '置顶')
      if ((await resp).status() >= 300) throw new Error('pin failed')
      await order(a, b)
    }, 'PATCH /api/v1/sessions/x')
    await t.step('unpin puts it back by recency, and stays after reload', async () => {
      const resp = p.waitForResponse((r) => r.request().method() === 'PATCH')
      await ui.rowAction(p, a, '取消置顶')
      if ((await resp).status() >= 300) throw new Error('unpin failed')
      await order(b, a)
      await p.reload()
      await order(b, a)
      if ((await ui.row(p, a).getByLabel('已置顶').count()) > 0) throw new Error('the row is still marked pinned')
    }, 'PATCH /api/v1/sessions/x')
    const unread = (title) => ui.row(p, title).getByRole('status', { name: '未读' })
    await t.step('mark unread by hand', async () => {
      if ((await unread(a).count()) > 0) throw new Error('the older row was unread before')
      const resp = p.waitForResponse(isPut(`/api/v1/sessions/${aId}/read`))
      await ui.rowAction(p, a, '标为未读')
      if ((await resp).status() >= 300) throw new Error('mark unread failed')
      await unread(a).waitFor()
    }, 'PUT /api/v1/sessions/x/read')
    await t.step('unread stays after reload, then mark read', async () => {
      await p.reload()
      await unread(a).waitFor()
      const resp = p.waitForResponse(isPut(`/api/v1/sessions/${aId}/read`))
      await ui.rowAction(p, a, '标为已读')
      if ((await resp).status() >= 300) throw new Error('mark read failed')
      await unread(a).waitFor({ state: 'detached' })
      await p.reload()
      await ui.row(p, a).waitFor()
      if ((await unread(a).count()) > 0) throw new Error('the row is unread again after reload')
    }, 'PUT /api/v1/sessions/x/read')
  },
}

// A message sent while a reply is being written waits behind it, outside
// the conversation; taking it back returns its text to the composer and the
// reply goes on without it.
const queueAndWithdraw = {
  name: 'queue-withdraw',
  async run(t) {
    const full = 'Alpha beta gamma delta epsilon zeta.'
    const note = 'queued note, take it back ' + marker('queuew')
    await control.push('queuew', [{ text: full, chunks: 6, gate: 'gqueue', gate_at: 3 }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'queue behind me ' + marker('queuew'))
    await control.waitReached('gqueue')
    const section = p.getByRole('region', { name: '排队消息' })
    await t.step('a message sent mid-reply waits in the queue', async () => {
      const resp = p.waitForResponse((r) => r.request().method() === 'POST' && /\/inbox$/.test(new URL(r.url()).pathname))
      await ui.send(p, note)
      const r = await resp
      if (r.status() !== 201) throw new Error(`queue ${r.status()}`)
      await section.locator('li').filter({ hasText: note }).waitFor()
      // The queue sits inside the frame: the text outside it is the conversation's.
      const queued = (await section.evaluate((e) => e.textContent || '')).split(note).length - 1
      const inConversation = (await ui.textCount(p, note)) - queued
      if (queued !== 1 || inConversation !== 0) throw new Error(`the text is queued ${queued} times and in the conversation ${inConversation} times`)
    }, 'POST /api/v1/sessions/x/inbox')
    await t.step('withdrawing returns it to the composer', async () => {
      const resp = p.waitForResponse((r) => r.request().method() === 'DELETE' && /\/inbox\/\d+$/.test(new URL(r.url()).pathname))
      await p.getByRole('button', { name: '撤回排队消息' }).click()
      if ((await resp).status() !== 200) throw new Error('withdraw failed')
      await ui.until(async () => (await ui.composer(p).inputValue()) === note, 'the composer to hold the withdrawn text')
      await section.locator('li').waitFor({ state: 'detached' })
    }, 'DELETE /api/v1/sessions/x/inbox/x')
    await control.release('gqueue')
    await t.step('the reply finishes without it', async () => {
      await ui.waitAnswer(p, full)
      await ui.settled(p)
      if ((await ui.textCount(p, note)) > 0) throw new Error('the withdrawn message reached the conversation')
      const calls = (await control.requests('queuew')).length
      if (calls !== 1) throw new Error(`${calls} upstream calls, want 1: the withdrawn message started a turn`)
    }, 'POST /api/v1/chat')
  },
}

// The unsaved Agent in the composer is saved under a name; the server holds
// it and the Agent list offers it after a reload.
const saveAgentPreset = {
  name: 'agent-save-preset',
  async run(t) {
    const name = 'E2E Saved Draft'
    const p = await t.page()
    await ui.open(p)
    await ui.newChat(p)
    const responder = p.getByTestId('responder')
    await t.step('save the draft under a name', async () => {
      await responder.waitFor()
      await p.getByTestId('responder').and(p.locator(':enabled')).waitFor()
      await responder.click()
      await p.getByTestId('save-agent-menu').click()
      await p.getByRole('dialog').waitFor()
      await p.getByLabel('名称', { exact: true }).fill(name)
      const resp = p.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/v1/agents')
      await p.getByTestId('confirm-save').click()
      const r = await resp
      if (r.status() >= 300) throw new Error(`save agent ${r.status()} ${await r.text()}`)
      await p.getByRole('dialog').waitFor({ state: 'hidden' })
    }, 'POST /api/v1/agents')
    await t.step('the server holds it', async () => {
      const r = await p.request.get('/api/v1/agents')
      const list = await r.json()
      if (r.status() !== 200 || !JSON.stringify(list).includes(name)) throw new Error(`GET /agents ${r.status()}: ${JSON.stringify(list).slice(0, 300)}`)
    }, 'GET /api/v1/agents')
    await t.step('the Agent list offers it after a reload', async () => {
      await p.reload()
      await p.getByTestId('responder').and(p.locator(':enabled')).waitFor()
      await p.getByTestId('responder').click()
      await p.getByRole('listbox', { name: 'Agent 实例' }).getByText(name).waitFor()
    }, 'GET /api/v1/agents')
  },
}

// A reply is stopped from another tab of the same conversation: both tabs
// end on the stopped state, the partial text stays, the send button is back
// on both, and nothing more is asked of the model. (In multi mode the second
// tab's requests may reach the other instance.)
const twoTabsStop = {
  name: 'two-tabs-stop',
  async run(t) {
    const full = 'Alpha beta gamma delta epsilon zeta.'
    await control.push('tabs', [{ text: full, chunks: 6, gate: 'gtabs', gate_at: 3 }, ...spare()])
    const a = await t.page()
    await ui.open(a)
    await ui.sendNew(a, 'stop me from the other tab ' + marker('tabs'))
    await control.waitReached('gtabs')
    const partial = {}
    await ui.until(async () => (partial.a = await ui.answerText(a)).length > 0, 'partial text on the first tab')
    const b = await t.page()
    await t.step('a second tab opened mid-reply follows it', async () => {
      await ui.open(b, new URL(a.url()).pathname)
      await ui.until(async () => (partial.b = await ui.answerText(b)).length > 0, 'partial text on the second tab')
    }, 'GET /api/v1/sessions/x/events')
    await t.step('stopping on the second tab: cancel 200', async () => {
      const resp = b.waitForResponse((r) => /\/cancel$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST')
      await b.getByRole('button', { name: '停止生成', exact: true }).click()
      const r = await resp
      if (r.status() !== 200) throw new Error(`cancel ${r.status()}`)
    }, 'POST /api/v1/sessions/x/cancel')
    await control.release('gtabs')
    await t.step('both tabs end stopped with the partial text, and offer send again', async () => {
      for (const [name, page] of [['a', a], ['b', b]]) {
        await ui.frame(page).getByText('本轮已停止').first().waitFor()
        await ui.settled(page)
        if ((await page.getByRole('button', { name: '停止生成', exact: true }).count()) > 0) throw new Error(`tab ${name} still offers stop`)
        // A tab may re-read the stored history after the stop; its text is
        // empty for a moment, then it is what the run wrote.
        let got = ''
        await ui.until(async () => (got = await ui.answerText(page)).length > 0, `the stopped reply on tab ${name}`)
        if (got === full || !got.startsWith(partial[name])) throw new Error(`after the stop tab ${name} shows ${JSON.stringify(got)}, had ${JSON.stringify(partial[name])}`)
      }
    }, 'GET /api/v1/sessions/x/events')
    await t.check('the model was asked once', async () => {
      const calls = (await control.requests('tabs')).length
      if (calls !== 1) throw new Error(`${calls} upstream calls, want 1`)
    })
  },
}

module.exports = [pinAndUnread, queueAndWithdraw, saveAgentPreset, twoTabsStop]
