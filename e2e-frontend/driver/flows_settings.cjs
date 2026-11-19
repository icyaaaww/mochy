'use strict'

const ui = require('./ui.cjs')

const MODEL = 'difftest-model'
const MODEL_NAME = 'Difftest Model'
const CHANNEL = 'e2e'

// section opens one settings section (since 17c9a448 the old 模型与 Agent
// page is split into 渠道, 模型 and Agent) and waits for its heading.
async function section(p, path, heading) {
  await p.goto('/chat/settings/' + path)
  await p.getByRole('heading', { name: heading, level: 2 }).waitFor()
}

// modelRow is the models list row of the deploy model.
const modelRow = (p) => p.locator('.ms-row', { hasText: MODEL_NAME }).first()

const models = {
  name: 'settings-models',
  async run(t) {
    const p = await t.page()
    await t.step('models page lists the deploy model and the channel it sends through', async () => {
      await section(p, 'models', '模型')
      await modelRow(p).waitFor()
      // The row's second line names the channels that can send it now.
      await modelRow(p).locator('.ms-row-sub').getByText(CHANNEL, { exact: true }).waitFor()
    }, 'GET /api/v1/models')
  },
}

// The deploy channel is an official channel: GET /providers lists only the
// user's channels (the builtin defaults when there are none) and GET
// /providers/official the deploy's, which the 渠道 page shows enabled, first
// and without a switch (9fe5a2d provider_handler.go listOfficial).
const providers = {
  name: 'settings-providers',
  async run(t) {
    const p = await t.page()
    await t.step('channels page lists the deploy channel as an enabled official channel', async () => {
      await section(p, 'channels', '渠道')
      const enabled = p.locator('section', { has: p.getByRole('heading', { name: '已启用 · 按顺序尝试' }) })
      const row = enabled.locator('.ms-row', { has: p.getByRole('button', { name: CHANNEL, exact: true }) }).first()
      await row.waitFor().catch(async (e) => {
        throw new Error(`no enabled channel ${JSON.stringify(CHANNEL)}; the group shows ${JSON.stringify(await enabled.innerText())}: ${e.message}`)
      })
      if ((await row.getByRole('switch').count()) > 0) throw new Error(`${CHANNEL} has a switch: listed as a user channel, not official`)
      await row.getByText('1 个模型').waitFor()
    }, 'GET /api/v1/providers/official')
    await t.step('the user channel list does not hold the deploy channel', async () => {
      const r = await p.request.get('/api/v1/providers')
      const ids = (await r.json()).map((x) => x.id)
      if (r.status() !== 200 || ids.includes(CHANNEL)) throw new Error(`GET /providers ${r.status()} ids ${JSON.stringify(ids)}`)
    }, 'GET /api/v1/providers')
  },
}

const renameModel = {
  name: 'settings-model-rename',
  async run(t) {
    const p = await t.page()
    const renamed = MODEL_NAME + ' Renamed'
    const name = p.getByRole('textbox', { name: '名称', exact: true })
    let putSeen = ''
    await section(p, 'models', '模型')
    await t.step('edit the model name', async () => {
      await modelRow(p).locator('.ms-row-hit').click()
      await p.waitForURL(new RegExp('/chat/settings/models/' + MODEL + '$'))
      await name.fill(renamed)
      const resp = p.waitForResponse((r) => r.request().method() === 'PUT' && /\/api\/v1\/models\//.test(r.url()))
      await p.getByRole('button', { name: '保存', exact: true }).click()
      const r = await resp
      putSeen = `PUT ${new URL(r.url()).pathname} ${r.request().postData()} -> ${r.status()} ${(await r.text()).slice(0, 300)}`
      if (r.status() >= 300) throw new Error(putSeen)
    }, 'PUT /api/v1/models/x')
    await t.step('the name persists across reload', async () => {
      await p.reload()
      await ui.until(async () => (await name.inputValue().catch(() => '')) === renamed, 'the renamed model after reload')
        .catch(async (e) => {
          const r = await p.request.get('/api/v1/models')
          const m = (await r.json()).find((x) => x.id === MODEL)
          throw new Error(`renamed model not shown after reload; ${putSeen}; then GET /api/v1/models has ${JSON.stringify(m)}: ${e.message}`)
        })
      await section(p, 'models', '模型')
      await p.locator('.ms-row', { hasText: renamed }).first().waitFor()
    }, 'GET /api/v1/models')
  },
}
const memory = {
  name: 'settings-memory',
  async run(t) {
    const a = await t.page()
    const b = await t.page()
    const sw = (p) => p.getByRole('switch', { name: 'Agent 记忆' })
    const state = async (p) => (await sw(p).getAttribute('aria-checked')) === 'true'
    await a.goto('/chat/settings')
    await b.goto('/chat/settings')
    await sw(a).waitFor()
    await sw(b).waitFor()
    const before = await state(a)
    await t.step('toggle persists', async () => {
      const resp = a.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/api/v1/preferences'))
      await sw(a).click()
      const r = await resp
      if (r.status() >= 300) throw new Error(`PUT preferences ${r.status()}`)
      await ui.until(async () => (await state(a)) !== before, 'the switch to flip')
    }, 'PUT /api/v1/preferences')
    await t.step('second page follows through the preferences stream', () =>
      ui.until(async () => (await state(b)) !== before, 'the second page to flip'), 'GET /api/v1/preferences/events')
    await t.step('survives reload', async () => {
      await a.reload()
      await sw(a).waitFor()
      await ui.until(async () => (await state(a)) !== before, 'the flipped state after reload')
    }, 'GET /api/v1/preferences')
  },
}

const agents = {
  name: 'settings-agents',
  async run(t) {
    const p = await t.page()
    const name = 'E2E Preset Agent'
    await section(p, 'agents', 'Agent')
    await t.step('save an agent', async () => {
      const r = await p.request.post('/api/v1/agents', { data: { name, system_prompt: 'be brief', model: MODEL } })
      if (r.status() >= 300) throw new Error(`POST agent ${r.status()} ${await r.text()}`)
    }, 'POST /api/v1/agents')
    await t.step('agents page lists it', async () => {
      await section(p, 'agents', 'Agent')
      await p.getByText(name).first().waitFor()
    }, 'GET /api/v1/agents')
  },
}

module.exports = [models, providers, memory, agents, renameModel]
