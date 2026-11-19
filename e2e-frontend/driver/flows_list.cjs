'use strict'

const { marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const sessionList = {
  name: 'session-list',
  async run(t) {
    const xText = 'Quarterly report summary ' + marker('listx')
    const yText = 'Another topic entirely ' + marker('listy')
    const xReply = 'The quarter closed up.'
    await control.push('listx', [{ text: xReply, chunks: 4, gate: 'glist', gate_at: 1 }, ...spare()])
    await control.push('listy', [{ text: 'second topic reply' }, ...spare()])
    const a = await t.page()
    const b = await t.page()
    await ui.open(a)
    await ui.open(b)
    await ui.sendNew(a, xText)
    const xTitle = ui.title(xText)
    const x = ui.row(a, xTitle)
    const running = a.locator('.swipe-content').filter({ has: a.getByRole('status', { name: '运行中' }) }).first()
    await t.step('running indicator while streaming', async () => {
      await control.waitReached('glist')
      await running.waitFor()
    }, 'GET /api/v1/sessions/activity/events')
    // The auto title while streaming is checked on the page that did not
    // send, as it was before eino-flow-ui #269 made the sending page keep the
    // server's title too (useChat updateConversationInfo used to keep 'New
    // Chat' there until the run ended).
    await t.step('auto title while streaming, on a second page without reload', async () => {
      const rb = ui.row(b, xTitle)
      await rb.waitFor({ timeout: 15000 }).catch(async (e) => {
        throw new Error(`second page rows ${JSON.stringify(await ui.rowTitles(b))}, want ${JSON.stringify(xTitle)} while streaming: ${e.message}`)
      })
      await rb.getByRole('status', { name: '运行中' }).waitFor()
    }, 'GET /api/v1/sessions/activity/events')
    await t.step('open another conversation', async () => {
      await ui.sendNew(a, yText)
      await ui.waitAnswer(a, 'second topic reply')
    }, 'POST /api/v1/chat')
    await control.release('glist')
    await t.step('auto title after it ends', async () => {
      await x.waitFor({ timeout: 15000 }).catch(async (e) => {
        throw new Error(`no row titled ${JSON.stringify(xTitle)}; rows ${JSON.stringify(await ui.rowTitles(a))}: ${e.message}`)
      })
    }, 'GET /api/v1/sessions/activity/events')
    await t.step('preview and unread mark after it ends elsewhere', async () => {
      await x.getByRole('status', { name: '未读' }).waitFor({ timeout: 20000 })
      await x.getByText(xReply).waitFor()
      if ((await x.getByRole('status', { name: '运行中' }).count()) > 0) throw new Error('still running')
    }, 'GET /api/v1/sessions/activity/events')
    await t.step('pin moves the entry to the top', async () => {
      const yTitle = ui.title(yText)
      const before = await ui.rowTitles(a)
      if (before[0] === yTitle) throw new Error(`${yTitle} already first: ${JSON.stringify(before)}`)
      const resp = a.waitForResponse((r) => r.request().method() === 'PATCH')
      await ui.rowAction(a, yTitle, '置顶')
      const r = await resp
      if (r.status() >= 300) throw new Error(`pin PATCH ${r.status()}`)
      await ui.row(a, yTitle).getByLabel('已置顶').waitFor()
      await ui.until(async () => (await ui.rowTitles(a))[0] === yTitle, 'the pinned entry first')
      await a.reload()
      await ui.until(async () => (await ui.rowTitles(a))[0] === yTitle, 'the pinned entry first after reload')
    }, 'PATCH /api/v1/sessions/x')
  },
}

const del = {
  name: 'delete',
  expectedErrors: [
    {
      method: 'GET',
      path: '/api/v1/sessions/[^/]+/tasks',
      status: 404,
      why: 'The open session is polled for background tasks once more after the delete removed it. Old and new both answer 404.',
    },
  ],
  async run(t) {
    const text = 'Delete this one please ' + marker('del')
    await control.push('del', [{ text: 'to be deleted' }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    const id = await ui.sendNew(p, text)
    await ui.waitAnswer(p, 'to be deleted')
    await ui.settled(p)
    const name = ui.title(text)
    await t.step('delete from the list', async () => {
      const resp = p.waitForResponse((r) => r.request().method() === 'DELETE')
      await ui.rowAction(p, name, '删除')
      const r = await resp
      if (r.status() >= 300) throw new Error(`DELETE ${r.status()}`)
    }, 'DELETE /api/v1/sessions/x')
    await t.step('gone from the sidebar', () => ui.row(p, name).waitFor({ state: 'detached' }), 'DELETE /api/v1/sessions/x')
    await t.step('gone after reload', async () => {
      const listed = p.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/sessions/activity')
      await ui.open(p, '/chat')
      const r = await listed
      const body = await r.text()
      if (r.status() !== 200 || body.includes(id)) throw new Error(`the reloaded list still holds ${id}: ${r.status()} ${body.slice(0, 300)}`)
      if ((await ui.row(p, name).count()) > 0) throw new Error('the row came back after reload')
    }, 'GET /api/v1/sessions/activity')
    await t.step('GET of it is 404', async () => {
      const r = await p.request.get('/api/v1/sessions/' + id)
      if (r.status() !== 404) throw new Error(`GET deleted session ${r.status()}`)
    }, 'GET /api/v1/sessions/x')
  },
}

module.exports = [sessionList, del]
