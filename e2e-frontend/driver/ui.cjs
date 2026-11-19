// Selectors and actions on the frontend (eino-flow-ui 41b42c99), by role,
// text and placeholder as eino-flow-ui/e2e/*.spec.ts use them.
'use strict'

const { sleep } = require('./harness.cjs')

const frame = (p) => p.locator('.chat-frame').first()
const composer = (p) => p.getByRole('textbox', { name: '消息', exact: true })
const answers = (p) => frame(p).locator('.ai-bubble')
// A row of the conversation list.
const row = (p, text) => p.locator('.swipe-content', { hasText: text }).first()

// open loads the chat page and waits for the list.
async function open(p, path = '/chat') {
  const resp = await p.goto(path)
  await p.getByRole('button', { name: '新建对话' }).waitFor()
  return resp
}

// newChat starts an unsent conversation (a local_ id in the URL).
async function newChat(p) {
  await p.getByRole('button', { name: '新建对话' }).click()
  await p.waitForURL(/\/chat\/c\/local_/)
  await composer(p).waitFor()
}

// send types text and presses Enter once the send button is enabled. The
// composer drops an Enter while the conversation's configuration is still
// loading (ChatInput canSend) and nothing sends it again, so a slow
// agents/registry read left the page on its local_ URL with no request
// ever made (M171).
async function send(p, text) {
  await composer(p).fill(text)
  await p.getByRole('button', { name: '发送消息', disabled: false }).waitFor()
  await composer(p).press('Enter')
}

// sendNew starts a conversation with text and returns its id from the URL.
async function sendNew(p, text) {
  await newChat(p)
  await send(p, text)
  await p.waitForURL((u) => /\/chat\/c\/[^/]+$/.test(u.pathname) && !u.pathname.includes('/local_'), { timeout: 20000 })
  return conversationId(p)
}

function conversationId(p) {
  return new URL(p.url()).pathname.split('/').pop()
}

// answerText is the text of the last assistant bubble's paragraphs.
async function answerText(p) {
  const n = await answers(p).count()
  if (n === 0) return ''
  return (await answers(p).nth(n - 1).locator('p').allInnerTexts()).join('\n').trim()
}

async function waitAnswer(p, text, ms = 20000) {
  await frame(p).getByText(text, { exact: false }).first().waitFor({ timeout: ms })
}

// settled waits until the composer offers send again (the run ended).
async function settled(p, ms = 20000) {
  await frame(p).getByText('Enter发送').waitFor({ timeout: ms })
}

// textCount counts text in the frame's DOM, folded parts included.
async function textCount(p, text) {
  const all = await frame(p).evaluate((e) => e.textContent || '')
  return all.split(text).length - 1
}

async function until(fn, what, ms = 15000) {
  const end = Date.now() + ms
  for (;;) {
    if (await fn()) return
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`)
    await sleep(150)
  }
}

// rowAction opens a list row's actions (right click) and presses one.
async function rowAction(p, text, action) {
  await row(p, text).click({ button: 'right' })
  const track = row(p, text).locator('xpath=..')
  await track.getByRole('button', { name: action, exact: true }).click()
}

// snapshot is what a page shows of a send: the URL, the composer's text,
// whether the send button is enabled and how many answers there are. Each
// field reads for itself, so a wedged page still reports the rest.
async function snapshot(p) {
  const s = {}
  const read = async (key, fn) => {
    try {
      s[key] = await fn()
    } catch (e) {
      s[key] = `<${String(e && e.message ? e.message : e).split('\n')[0]}>`
    }
  }
  await read('url', async () => p.url())
  await read('composer', () => composer(p).inputValue({ timeout: 2000 }))
  await read('send_enabled', () => p.getByRole('button', { name: '发送消息', disabled: false }).count())
  await read('send_disabled', () => p.getByRole('button', { name: '发送消息', disabled: true }).count())
  await read('answers', () => answers(p).count())
  return s
}

// A row's title: the truncated name beside the avatar, whose initial is
// the row's first line of text.
const titleOf = '.font-medium > .truncate'

// rowTitles is every row's title, top to bottom.
async function rowTitles(p) {
  return p.locator('.swipe-content').evaluateAll((es, sel) =>
    es.map((e) => ((e.querySelector(sel) || {}).innerText || '').trim()), titleOf)
}

// rowTitle is one row's title.
async function rowTitle(r) {
  return (await r.locator(titleOf).first().innerText()).trim()
}

// messageAction opens a message's menu (right click on its text) and
// chooses an item: 复制, 编辑 (user) or 重试 (assistant).
async function messageAction(p, text, item) {
  await frame(p).getByText(text).first().click({ button: 'right' })
  await p.getByRole('menu', { name: '消息操作' }).getByRole('menuitem', { name: item, exact: true }).click()
}

// title is the old auto title: the first 15 characters and "...".
const title = (text) => (Array.from(text).length > 15 ? Array.from(text).slice(0, 15).join('') + '...' : text)

module.exports = {
  frame, composer, answers, row, open, newChat, send, sendNew, conversationId, answerText,
  waitAnswer, settled, textCount, until, rowAction, rowTitles, rowTitle, messageAction, title, snapshot,
}
