// Known channel flows (eino-flow-ui #252, backend #161): add a channel from
// a preset, a refused key, and the balance. The preset is DeepSeek; its
// requests reach launch/egress.go, the HTTP proxy every server is given,
// which answers as DeepSeek on api.deepseek.com over plain http. The flows
// type that http address in the form's connection settings before the key,
// so nothing is read before it and nothing reaches the real provider: the
// host still makes it the DeepSeek preset (matched by host alone).
'use strict'

const { control } = require('./harness.cjs')
const ui = require('./ui.cjs')

// The fake's answers (launch/egress.go EgressKey, EgressModels, EgressBalance).
const GOOD_KEY = 'sk-e2e-deepseek-good'
const BAD_KEY = 'sk-e2e-deepseek-refused'
const MODELS = ['e2e-ds-flash', 'e2e-ds-pro']
const BALANCE = '¥79.37'
const BASE = 'http://api.deepseek.com'
const PRESET = 'DeepSeek'

// openPreset goes 渠道 → 添加渠道 → the DeepSeek card and waits for its form.
async function openPreset(p) {
  await p.goto('/chat/settings/channels')
  await p.getByRole('heading', { name: '渠道', level: 2 }).waitFor()
  await p.getByRole('button', { name: '添加渠道', exact: true }).first().click()
  await p.waitForURL(/\/chat\/settings\/channels\/new$/)
  await p.getByRole('button', { name: new RegExp('^' + PRESET) }).first().click()
  await p.waitForURL(/\/chat\/settings\/channels\/new\/deepseek$/)
  await p.getByRole('navigation', { name: '添加渠道的步骤' }).waitFor()
}

// fillBase opens the folded connection settings and types the address.
async function fillBase(p, url) {
  await p.getByRole('button', { name: /查看或修改$/ }).click()
  const base = p.getByLabel('Base URL', { exact: true })
  await base.waitFor()
  await base.fill(url)
}

// The key field of the "API Key" group a known channel leads with (the
// folded connection fields hold another).
const keyField = (p) => p.getByRole('region', { name: 'API Key' }).getByLabel('API Key', { exact: true })
// The line under the key: what checking it found.
const probeLine = (p) => p.locator('p.ms-probe[role=status]')

// saveBar is the page's foot bar: 取消 and 添加 (step 2's manual ID form
// has an 添加 of its own).
const saveBar = (p) => p.getByRole('region', { name: '添加渠道' })

// probeResponse is the next read of the draft channel (600ms after the key).
const probeResponse = (p) => p.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/providers/probe')

// probeSeen fails with what the page and the egress saw.
async function probeSeen(p, e) {
  const line = await probeLine(p).innerText().catch(() => '(no line)')
  throw new Error(`check line ${JSON.stringify(line)}; egress ${JSON.stringify(await control.egress())}: ${e.message}`)
}

const presetAdd = {
  name: 'channel-preset-add',
  async run(t) {
    const p = await t.page()
    await t.step('the picker lists DeepSeek; its page leads with the key', async () => {
      await openPreset(p)
      await p.getByText(PRESET, { exact: true }).first().waitFor()
      await keyField(p).waitFor()
    }, 'GET /api/v1/providers/presets')
    await t.step('the key is checked: usable, with its balance', async () => {
      await fillBase(p, BASE)
      const [r] = await Promise.all([probeResponse(p), keyField(p).fill(GOOD_KEY)])
      if (r.status() !== 200) throw new Error(`probe ${r.status()} ${await r.text()}`)
      await probeLine(p).getByText(`Key 可用 · 余额 ${BALANCE}`).waitFor().catch((e) => probeSeen(p, e))
    }, 'POST /api/v1/providers/probe')
    await t.step('the model list comes back', async () => {
      await p.getByRole('button', { name: new RegExp(`^渠道有 ${MODELS.length} 个模型`) }).click()
      const list = p.getByRole('group', { name: '模型' })
      for (const id of MODELS) await list.getByRole('checkbox', { name: new RegExp(id) }).waitFor()
      await p.getByText(`已选 0/${MODELS.length}`).waitFor()
      await list.getByRole('checkbox', { name: new RegExp(MODELS[0]) }).click()
      await p.getByText(`已选 1/${MODELS.length}`).waitFor()
    }, 'POST /api/v1/providers/probe')
    await t.step('save: the channel page names the preset', async () => {
      const [r] = await Promise.all([
        p.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/v1/providers'),
        saveBar(p).getByRole('button', { name: '添加', exact: true }).click(),
      ])
      if (r.status() >= 300) throw new Error(`POST /providers ${r.status()} ${await r.text()}`)
      const body = await r.json()
      if (body.preset_id !== 'deepseek') throw new Error(`created channel preset_id ${JSON.stringify(body.preset_id)}`)
      await p.waitForURL((u) => /\/chat\/settings\/channels\/[^/]+$/.test(u.pathname) && !u.pathname.endsWith('/new'))
      // named() puts a space where Latin meets Chinese.
      await p.getByRole('status').filter({ hasText: `${PRESET} 已添加` }).first().waitFor()
      const hero = p.locator('.ms-hero')
      await hero.getByText(PRESET, { exact: true }).waitFor()
      await hero.getByText('官方', { exact: true }).waitFor()
      const links = p.getByRole('navigation', { name: '渠道链接' })
      await links.getByRole('link', { name: /控制台/ }).waitFor()
      await links.getByRole('link', { name: /文档/ }).waitFor()
      // The checked model is on the channel (unlinked: no catalog model is it).
      const models = p.locator('section', { has: p.getByRole('heading', { name: '模型 · 1' }) })
      await models.getByRole('button', { name: new RegExp(MODELS[0]) }).waitFor()
    }, 'POST /api/v1/providers')
    await t.step('the channels list shows it as the preset after reload', async () => {
      await p.goto('/chat/settings/channels')
      await p.reload()
      const row = p.locator('.ms-row', { has: p.getByRole('button', { name: PRESET, exact: true }) }).first()
      await row.waitFor()
      await row.getByText('官方', { exact: true }).waitFor()
      await row.getByText(/deepseek\.com · 1 个模型/).waitFor()
    }, 'GET /api/v1/providers')
  },
}

const presetRefused = {
  name: 'channel-preset-refused',
  async run(t) {
    const p = await t.page()
    await openPreset(p)
    await t.step('a refused key shows the refusal', async () => {
      await fillBase(p, BASE)
      const [r] = await Promise.all([probeResponse(p), keyField(p).fill(BAD_KEY)])
      if (r.status() !== 200) throw new Error(`probe ${r.status()} ${await r.text()}`)
      await probeLine(p).getByText(`${PRESET} 拒绝了这个 Key，检查是否复制完整，或去控制台重新创建。`).waitFor()
        .catch((e) => probeSeen(p, e))
      if ((await p.getByRole('button', { name: /^渠道有 \d+ 个模型/ }).count()) > 0) throw new Error('a refused key still offers its models')
    }, 'POST /api/v1/providers/probe')
    await t.step('the channel answered 401 to the key', async () => {
      const seen = (await control.egress()).filter((x) => x.host === 'api.deepseek.com' && !x.keyed)
      if (!seen.length || seen.some((x) => x.status !== 401)) throw new Error(`egress ${JSON.stringify(seen)}`)
    }, 'POST /api/v1/providers/probe')
    await t.step('cancel adds nothing', async () => {
      const before = (await (await p.request.get('/api/v1/providers')).json()).length
      await saveBar(p).getByRole('button', { name: '取消', exact: true }).click()
      await p.waitForURL(/\/chat\/settings\/channels\/new$/)
      const after = (await (await p.request.get('/api/v1/providers')).json()).length
      if (after !== before) throw new Error(`providers ${before} -> ${after}`)
    }, 'GET /api/v1/providers')
  },
}

const balance = {
  name: 'channel-balance',
  async run(t) {
    const p = await t.page()
    const name = 'DeepSeek Balance'
    await t.step('a DeepSeek channel with a key', async () => {
      await p.goto('/chat/settings/channels') // the page's session, which p.request shares
      await p.getByRole('heading', { name: '渠道', level: 2 }).waitFor()
      const r = await p.request.post('/api/v1/providers', { data: {
        id: 'e2e-ds-balance', name, enabled: true, execution_mode: 'server', base_url: BASE,
        api_key: GOOD_KEY, supported_formats: ['openai'], endpoints: {} } })
      if (r.status() >= 300) throw new Error(`POST /providers ${r.status()} ${await r.text()}`)
    }, 'POST /api/v1/providers')
    const row = p.locator('.ms-row', { has: p.getByRole('button', { name, exact: true }) }).first()
    await t.step('the list shows its balance beside the switch', async () => {
      await p.goto('/chat/settings/channels')
      await row.waitFor()
      await row.getByLabel(`余额 ${BALANCE}`, { exact: true }).waitFor()
    }, 'GET /api/v1/providers/x/balance')
    await t.step('the channel page shows the balance card', async () => {
      await row.getByRole('button', { name, exact: true }).click()
      const card = p.getByRole('region', { name: '余额' })
      await card.getByText('账户余额', { exact: true }).waitFor()
      await card.getByText(BALANCE, { exact: true }).waitFor()
      await card.getByText(`来自 ${PRESET} · 刚刚更新`).waitFor()
    }, 'GET /api/v1/providers/x/balance')
    await t.step('refresh reads it again with the stored key', async () => {
      const before = (await control.egress()).filter((x) => x.path === '/user/balance' && x.keyed).length
      const [r] = await Promise.all([
        p.waitForResponse((r) => /\/api\/v1\/providers\/[^/]+\/balance$/.test(new URL(r.url()).pathname)),
        p.getByRole('button', { name: '刷新余额' }).click(),
      ])
      if (r.status() !== 200) throw new Error(`balance ${r.status()} ${await r.text()}`)
      await p.getByRole('region', { name: '余额' }).getByText(BALANCE, { exact: true }).waitFor()
      await ui.until(async () => (await control.egress()).filter((x) => x.path === '/user/balance' && x.keyed).length > before,
        'a keyed balance read at the channel')
    }, 'GET /api/v1/providers/x/balance')
  },
}

module.exports = [presetAdd, presetRefused, balance]
