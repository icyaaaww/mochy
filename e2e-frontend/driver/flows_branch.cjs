'use strict'

const { marker, control, spare } = require('./harness.cjs')
const ui = require('./ui.cjs')

const prev = (p) => p.getByRole('button', { name: '上一个分支' })
const next = (p) => p.getByRole('button', { name: '下一个分支' })

// shows waits until the frame shows every text in want and none in not.
async function shows(p, want, not) {
  await ui.until(async () => {
    const all = await ui.frame(p).innerText()
    return want.every((w) => all.includes(w)) && not.every((n) => !all.includes(n))
  }, `the branch with ${JSON.stringify(want)}`)
}

const switchBranch = {
  name: 'switch-branch',
  async run(t) {
    const q1 = 'original question ' + marker('edit')
    const q2 = 'edited question ' + marker('edit')
    await control.push('edit', [{ text: 'First answer A' }, { text: 'Edited answer B' }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, q1)
    await ui.waitAnswer(p, 'First answer A')
    await ui.settled(p)
    await t.step('edit the first user message', async () => {
      await ui.messageAction(p, q1, '编辑')
      await p.getByRole('textbox', { name: '编辑消息内容' }).fill(q2)
      await p.getByRole('button', { name: '确认编辑', exact: true }).click()
      await ui.waitAnswer(p, 'Edited answer B')
      await ui.settled(p)
    }, 'POST /api/v1/chat')
    await t.step('2/2 appears', () => ui.frame(p).getByText('2/2', { exact: true }).first().waitFor(), 'GET /api/v1/sessions/x/tree')
    await t.step('switching shows each branch', async () => {
      await prev(p).first().click()
      await shows(p, [q1, 'First answer A', '1/2'], ['Edited answer B'])
      await next(p).first().click()
      await shows(p, [q2, 'Edited answer B', '2/2'], ['First answer A'])
    }, 'GET /api/v1/sessions/x/leaf')
    await t.step('branches survive reload', async () => {
      await p.reload()
      await ui.frame(p).getByText('2/2', { exact: true }).first().waitFor()
      await prev(p).first().click()
      await shows(p, [q1, 'First answer A'], ['Edited answer B'])
    }, 'GET /api/v1/sessions/x/tree')
  },
}

const regenerate = {
  name: 'regenerate',
  async run(t) {
    await control.push('regen', [{ text: 'Answer one' }, { text: 'Answer two' }, ...spare()])
    const p = await t.page()
    await ui.open(p)
    await ui.sendNew(p, 'regenerate me ' + marker('regen'))
    await ui.waitAnswer(p, 'Answer one')
    await ui.settled(p)
    await t.step('regenerate the answer', async () => {
      await ui.messageAction(p, 'Answer one', '重试')
      await ui.waitAnswer(p, 'Answer two')
      await ui.settled(p)
    }, 'POST /api/v1/chat')
    await t.step('2/2 on the assistant', async () => {
      await ui.answers(p).last().locator('xpath=ancestor::*[contains(@class,"chat-share-message-row")]')
        .getByText('2/2', { exact: true }).waitFor()
    }, 'GET /api/v1/sessions/x/tree')
    await t.step('both answers reachable', async () => {
      await prev(p).last().click()
      await shows(p, ['Answer one', '1/2'], ['Answer two'])
      await next(p).last().click()
      await shows(p, ['Answer two', '2/2'], ['Answer one'])
    }, 'GET /api/v1/sessions/x/leaf')
  },
}

module.exports = [switchBranch, regenerate]
