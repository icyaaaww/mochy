// A working day in the cloud space: make a folder, put a folder tree into it
// with the upload-folder button, put the same tree in again, look at a file,
// get its download, delete the folder, and find the list right after a
// reload. Authority: frontend-contract.md 17.2 (cloud space: the listing,
// upload-plan, signed PUTs, download-url, content, folders).
//
// Single-instance new-server modes only (flow.modes): the old server mounts the
// cloud space routes only with an object store behind it (storage.blob_url,
// signed upload URLs the harness has no store for), and the new-server instances of
// multi mode each keep their own blob root, so an upload that reaches one
// is not in the listing the other answers. There is no old baseline for
// this flow.
'use strict'

const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const ui = require('./ui.cjs')

const api = (p) => (r) => new URL(r.url()).pathname === p

const cloudSpace = {
  name: 'cloud-space',
  modes: ['sqlite', 'pg'],
  async run(t) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'e2e-cloud-'))
    const tree = path.join(dir, 'notes')
    fs.mkdirSync(path.join(tree, 'sub'), { recursive: true })
    fs.writeFileSync(path.join(tree, 'a.txt'), 'alpha text\n')
    fs.writeFileSync(path.join(tree, 'sub', 'b.txt'), 'bravo text\n')
    try {
      const p = await t.page()
      await ui.open(p)
      const file = (name) => p.getByRole('button').filter({ hasText: name }).first()
      await t.step('open the cloud space', async () => {
        await p.getByRole('button', { name: '云空间' }).first().click()
        await p.getByRole('heading', { name: '云空间', level: 2 }).waitFor()
        await p.getByText('No files yet').waitFor()
      }, 'GET /api/v1/cloud-space/files')
      await t.step('create a folder and go into it', async () => {
        await p.getByRole('button', { name: '新建文件夹' }).click()
        await p.getByPlaceholder('文件夹名称').fill('reports')
        const resp = p.waitForResponse((r) => r.request().method() === 'POST' && api('/api/v1/cloud-space/folders')(r))
        await p.getByPlaceholder('文件夹名称').press('Enter')
        if ((await resp).status() >= 300) throw new Error('create folder failed')
        await file('reports').click()
        await p.getByRole('navigation', { name: '云空间路径' }).getByRole('button', { name: 'reports' }).waitFor()
      }, 'POST /api/v1/cloud-space/folders')
      const upload = async () => {
        const plan = p.waitForResponse((r) => r.request().method() === 'POST' && api('/api/v1/cloud-space/upload-plan')(r))
        await p.locator('input[webkitdirectory]').setInputFiles(tree)
        const r = await plan
        if (r.status() !== 200) throw new Error(`upload-plan ${r.status()}`)
        return (await r.json()).files
      }
      const puts = []
      p.on('request', (q) => {
        if (q.method() === 'PUT') puts.push(new URL(q.url()).pathname)
      })
      await t.step('upload a folder tree: every file is planned for upload and sent', async () => {
        const files = await upload()
        const want = ['notes/a.txt', 'notes/sub/b.txt']
        if (JSON.stringify(files.map((f) => f.rel).sort()) !== JSON.stringify(want) || files.some((f) => f.status !== 'upload')) {
          throw new Error(`plan ${JSON.stringify(files)}`)
        }
        await file('notes').waitFor()
        if (puts.length !== 2) throw new Error(`${puts.length} uploads sent: ${JSON.stringify(puts)}`)
      }, 'POST /api/v1/cloud-space/upload-plan')
      await t.step('the same tree again: nothing is sent, every file is unchanged', async () => {
        const files = await upload()
        if (files.length !== 2 || files.some((f) => f.status !== 'unchanged')) throw new Error(`second plan ${JSON.stringify(files)}`)
        if (puts.length !== 2) throw new Error(`${puts.length} uploads sent in all, want 2`)
      }, 'POST /api/v1/cloud-space/upload-plan')
      await t.step('look at a file', async () => {
        await file('notes').click()
        await file('a.txt').click()
        await p.getByText('alpha text').first().waitFor()
      }, 'GET /api/v1/cloud-space/files/x/content')
      await t.step('the download link serves the file', async () => {
        const resp = p.waitForResponse((r) => /\/cloud-space\/files\/[^/]+\/download-url$/.test(new URL(r.url()).pathname))
        await file('a.txt').hover()
        await p.getByTitle('Download').first().click()
        const r = await resp
        if (r.status() !== 200) throw new Error(`download-url ${r.status()}`)
        const got = await p.request.get((await r.json()).url)
        const body = await got.text()
        if (got.status() !== 200 || body !== 'alpha text\n') throw new Error(`download ${got.status()} ${JSON.stringify(body)}`)
      }, 'GET /api/v1/cloud-space/files/x/download-url')
      await t.step('delete the folder, the listing is empty after a reload', async () => {
        await p.getByRole('navigation', { name: '云空间路径' }).getByRole('button', { name: '回到根目录' }).click()
        await file('reports').hover()
        const resp = p.waitForResponse((r) => r.request().method() === 'DELETE' && /\/cloud-space\/folders\/[^/]+$/.test(new URL(r.url()).pathname))
        await p.getByTitle('Delete').first().click()
        await p.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click()
        if ((await resp).status() >= 300) throw new Error('delete folder failed')
        await p.getByText('No files yet').waitFor()
        await p.reload()
        await p.getByRole('button', { name: '云空间' }).first().click()
        await p.getByText('No files yet').waitFor()
      }, 'DELETE /api/v1/cloud-space/folders/x')
    } finally {
      fs.rmSync(dir, { recursive: true, force: true })
    }
  },
}

module.exports = [cloudSpace]
