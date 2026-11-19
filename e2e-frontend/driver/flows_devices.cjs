// The devices page: pair a computer by the code its terminal prints, pair
// another by the link it opens, list both, rename one and revoke the other.
// Authority: frontend-contract.md 15.2 (the pairing preview, confirm and
// management calls), the daemon protocol's pair start/poll/finalize, and
// rule MACH-C2-7 (the device flow end to end).
//
// The flow plays the daemon over HTTP: it starts a pairing with a generated
// ed25519 key and signs the finalize, the two steps the browser does not do.
'use strict'

const crypto = require('node:crypto')
const ui = require('./ui.cjs')

// pairMessage is proto.PairMessage: the domain, then each part length-prefixed.
const pairMessage = (pairID, action) => {
  const part = (s) => {
    const b = Buffer.from(s)
    return Buffer.concat([Buffer.from([0]), Buffer.from(String(b.length) + ':'), b])
  }
  return Buffer.concat([Buffer.from('mochy-pair-v1'), part(pairID), part(action)])
}

// startPairing is the daemon's POST /machine/v1/pair/start; it returns the
// server's pairing and the key that signs its finalize.
const startPairing = async (p, hostname) => {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ed25519')
  const raw = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url')
  const resp = await p.request.post('/api/machine/v1/pair/start', {
    data: { public_key: raw.toString('base64'), hostname, os: 'darwin', arch: 'arm64', client_version: 'e2e' },
  })
  if (resp.status() !== 200) throw new Error(`pair/start ${resp.status()} ${await resp.text()}`)
  return { start: await resp.json(), privateKey }
}

// finalizePairing is the daemon's signed finalize, after the page confirmed.
const finalizePairing = async (p, pairing) => {
  const sig = crypto.sign(null, pairMessage(pairing.start.pair_id, 'finalize'), pairing.privateKey)
  const resp = await p.request.post('/api/machine/v1/pair/finalize', {
    data: { pair_id: pairing.start.pair_id, sig: sig.toString('base64') },
  })
  if (resp.status() !== 200) throw new Error(`pair/finalize ${resp.status()} ${await resp.text()}`)
  return (await resp.json()).machine_id
}

const confirmPairing = async (p) => {
  const resp = p.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/v1/machines/pair/confirm')
  await p.getByRole('button', { name: '确认添加' }).click()
  const r = await resp
  if (r.status() !== 200) throw new Error(`pair/confirm ${r.status()} ${await r.text()}`)
}

// added waits for the page's 3s list poll to see the finalized machine.
const added = async (p, id) => {
  await p.getByTestId('pair-added').waitFor({ timeout: 20000 })
  const row = p.locator(`li[data-machine-id="${id}"]`)
  await row.waitFor({ timeout: 20000 })
  return row
}

const devices = {
  name: 'devices',
  async run(t) {
    const codeHost = 'e2e-code-box'
    const linkHost = 'e2e-link-box'
    const p = await t.page()
    await p.goto('/chat/settings/devices')
    await p.getByRole('heading', { name: '我的设备', level: 2 }).waitFor()
    await t.step('no device is paired yet', async () => {
      await p.getByTestId('devices-empty').waitFor()
      if ((await p.locator('li[data-machine-id]').count()) !== 0) throw new Error('a device is listed before pairing')
    }, 'GET /api/v1/machines')

    const byCode = await startPairing(p, codeHost)
    let codeID
    await t.step('pair by the code the terminal prints', async () => {
      await p.getByRole('button', { name: '添加设备' }).click()
      await p.getByLabel('配对码').fill(byCode.start.code)
      await p.getByRole('button', { name: '下一步' }).click()
      await p.locator('dd', { hasText: codeHost }).waitFor()
      await confirmPairing(p)
      codeID = await finalizePairing(p, byCode)
      await added(p, codeID)
    }, 'POST /api/v1/machines/pair/confirm')

    await t.step('pair by the link the terminal opens', async () => {
      const byLink = await startPairing(p, linkHost)
      const token = new URL(byLink.start.verify_url).searchParams.get('pair')
      if (!token) throw new Error(`pair/start returned no link: ${JSON.stringify(byLink.start)}`)
      await p.goto('/chat/settings/devices?pair=' + encodeURIComponent(token))
      await p.getByTestId('pair-link-warning').waitFor()
      await p.locator('dd', { hasText: linkHost }).waitFor()
      await confirmPairing(p)
      const id = await finalizePairing(p, byLink)
      await added(p, id)
    }, 'GET /api/v1/machines/pair')

    await t.step('the list holds both machines', async () => {
      const r = await p.request.get('/api/v1/machines')
      const body = await r.json()
      if (r.status() !== 200 || body.machines.length !== 2) {
        throw new Error(`GET /machines ${r.status()}: ${JSON.stringify(body)}`)
      }
      if ((await p.locator('li[data-machine-id]').count()) !== 2) throw new Error('the page does not list both machines')
    }, 'GET /api/v1/machines')

    await t.step('rename one, and the new name survives a reload', async () => {
      const renamed = 'renamed code box'
      await p.getByRole('button', { name: `重命名 ${codeHost}` }).click()
      await p.locator('input[id^="rename-"]').fill(renamed)
      const resp = p.waitForResponse((r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname === '/api/v1/machines/' + codeID)
      await p.getByRole('button', { name: '保存名称' }).click()
      const r = await resp
      if (r.status() !== 200 || (await r.json()).name !== renamed) throw new Error(`rename ${r.status()}: ${await r.text()}`)
      await p.locator(`li[data-machine-id="${codeID}"]`).getByText(renamed).waitFor()
      await p.reload()
      await p.getByRole('heading', { name: '我的设备', level: 2 }).waitFor()
      await p.locator(`li[data-machine-id="${codeID}"]`).getByText(renamed).waitFor()
    }, 'PATCH /api/v1/machines/x')

    await t.step('revoke the other, and it stays gone after a reload', async () => {
      const linkID = (await (await p.request.get('/api/v1/machines')).json()).machines
        .find((m) => m.hostname === linkHost).id
      await p.getByRole('button', { name: `撤销 ${linkHost}` }).click()
      const resp = p.waitForResponse((r) => r.request().method() === 'DELETE' && new URL(r.url()).pathname === '/api/v1/machines/' + linkID)
      await p.getByTestId('confirm-revoke').click()
      const r = await resp
      if (r.status() !== 204) throw new Error(`revoke ${r.status()}: ${await r.text()}`)
      await p.locator(`li[data-machine-id="${linkID}"]`).waitFor({ state: 'detached' })
      await p.reload()
      await p.getByRole('heading', { name: '我的设备', level: 2 }).waitFor()
      if ((await p.locator(`li[data-machine-id="${linkID}"]`).count()) !== 0) throw new Error('the revoked machine came back after a reload')
      const left = await (await p.request.get('/api/v1/machines')).json()
      if (left.machines.length !== 1 || left.machines[0].id !== codeID) throw new Error(`after revoke ${JSON.stringify(left)}`)
    }, 'DELETE /api/v1/machines/x')
  },
}

module.exports = [devices]