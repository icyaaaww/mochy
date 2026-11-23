import { expect, test, type Page } from './fixtures/cdp'
import {
  activitySnapshot,
  activityStreamBody,
  baseApiResponses,
  branchMessages,
  isApiRequest,
  nativeAssistantRow,
} from './fixtures/entries'

const previewText = 'first line\nsecond line\n'
const previewPdf = Buffer.from(
  'JVBERi0xLjcKJaDypPQKMSAwIG9iaiA8PAogIC9UeXBlIC9DYXRhbG9nCiAgL1BhZ2VzIDIgMCBSCj4+CmVuZG9iagoyIDAgb2JqIDw8CiAgL1R5cGUgL1BhZ2VzCiAgL0NvdW50IDEKICAvS2lkcyBbMyAwIFJdCiAgL1Jlc291cmNlcyA8PCA+Pgo+PgplbmRvYmoKMyAwIG9iaiA8PAogIC9UeXBlIC9QYWdlIAogIC9QYXJlbnQgMiAwIFIKICAvTWVkaWFCb3ggWzAgMCAxMDAgNTBdCj4+CmVuZG9iagp4cmVmCjAgNAowMDAwMDAwMDAwIDY1NTM1IGYgCjAwMDAwMDAwMTUgMDAwMDAgbiAKMDAwMDAwMDA2OCAwMDAwMCBuIAowMDAwMDAwMTUwIDAwMDAwIG4gCnRyYWlsZXIgPDwKICAvUm9vdCAxIDAgUgogIC9TaXplIDQKPj4Kc3RhcnR4cmVmCjIyNwolJUVPRgo=',
  'base64'
)

const installApiMocks = async (page: Page) => {
  const snapshot = activitySnapshot({
    id: 'e2e-file-preview',
    title: 'File preview conversation',
    last_message: 'Chat remains visible while previewing',
    created_at: '2026-08-04T00:00:00Z',
    updated_at: '2026-08-04T00:00:00Z',
  })
  await page.route(isApiRequest, async (route) => {
    const request = route.request()
    const { pathname } = new URL(request.url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })

    if (pathname === '/api/cloud-space/files/cloud-preview/content') {
      const bytes = Buffer.from(previewText)
      const range = request.headers().range
      const match = /^bytes=(\d+)-(\d+)$/.exec(range ?? '')
      const start = match ? Number(match[1]) : 0
      const requestedEnd = match ? Number(match[2]) : bytes.length - 1
      const end = Math.min(requestedEnd, bytes.length - 1)
      const body = bytes.subarray(start, end + 1)
      await route.fulfill({
        status: range ? 206 : 200,
        headers: {
          'accept-ranges': 'bytes',
          'cache-control': 'private, no-store',
          'content-length': String(body.length),
          'content-range': `bytes ${start}-${end}/${bytes.length}`,
          'content-type': 'text/plain; charset=utf-8',
          'x-content-type-options': 'nosniff',
        },
        body,
      })
      return
    }

    if (pathname === '/api/cloud-space/files/cloud-pdf/content') {
      const range = request.headers().range
      const match = /^bytes=(\d+)-(\d+)$/.exec(range ?? '')
      const start = match ? Number(match[1]) : 0
      const requestedEnd = match ? Number(match[2]) : previewPdf.length - 1
      const end = Math.min(requestedEnd, previewPdf.length - 1)
      const body = previewPdf.subarray(start, end + 1)
      await route.fulfill({
        status: range ? 206 : 200,
        headers: {
          'accept-ranges': 'bytes',
          'cache-control': 'private, no-store',
          'content-disposition': 'inline; filename=preview.pdf',
          'content-length': String(body.length),
          ...(range ? { 'content-range': `bytes ${start}-${end}/${previewPdf.length}` } : {}),
          'content-type': 'application/pdf',
          'x-content-type-options': 'nosniff',
        },
        body,
      })
      return
    }

    if (pathname === '/api/cloud-space/files') {
      await route.fulfill({
        json: {
          files: [
            {
              id: 'cloud-preview',
              name: 'preview.txt',
              path: 'preview.txt',
              is_dir: false,
              size: Buffer.byteLength(previewText),
              content_type: 'text/plain',
              created_at: '2026-08-04T00:00:00Z',
              preview_kind: 'text',
              previewable: true,
            },
            {
              id: 'cloud-pdf',
              name: 'preview.pdf',
              path: 'preview.pdf',
              is_dir: false,
              size: previewPdf.length,
              content_type: 'application/pdf',
              created_at: '2026-08-04T00:00:00Z',
              preview_kind: 'pdf',
              previewable: true,
            },
          ],
          total: 2,
          limit: 50,
          offset: 0,
          current_path: '',
        },
      })
      return
    }

    if (pathname === '/api/branches/e2e-file-preview/messages') {
      await route.fulfill({
        json: branchMessages('e2e-file-preview', 'tree_e2e-file-preview', [
          nativeAssistantRow('e2e-file-preview', 1, 'Chat remains visible while previewing', {
            parentNo: 0,
            model: 'e2e-model',
            createdAt: '2026-08-04T00:00:00Z',
          }),
        ]),
      })
      return
    }

    if (pathname === '/api/branches/e2e-file-preview/events') {
      await route.fulfill({
        contentType: 'text/event-stream',
        body: 'data: [DONE]\n\n',
      })
      return
    }

    if (pathname === '/api/activity/stream') {
      await route.fulfill({
        contentType: 'text/event-stream',
        body: activityStreamBody(snapshot),
      })
      return
    }

    const responses: Record<string, unknown> = {
      ...baseApiResponses,
      '/api/activity/list': snapshot,
    }

    await route.fulfill({ json: responses[pathname] ?? {} })
  })
}

const openCloudPreview = async (page: Page, navigationName = '云空间') => {
  await page.getByRole('button', { name: navigationName, exact: true }).click()
  await page.getByRole('button', { name: /preview\.txt/ }).click()
  await expect(page.getByRole('complementary', { name: 'File preview' })).toBeVisible()
  await expect(page.getByText('first line')).toBeVisible()
}

test('keeps desktop chat visible and resizes the right preview pane', async ({ page }) => {
  await page.setViewportSize({ width: 869, height: 720 })
  await installApiMocks(page)
  await page.goto('/chat/c/e2e-file-preview')
  const chatMessage = page.locator('[data-line]', {
    hasText: 'Chat remains visible while previewing',
  })
  await expect(chatMessage).toBeVisible()

  await openCloudPreview(page)
  await expect(chatMessage).toBeVisible()

  const pane = page.getByRole('complementary', { name: 'File preview' })
  const paneElement = page.locator('.file-preview-pane')
  const resizeHandle = page.getByRole('separator', { name: 'Resize file preview' })
  await expect(resizeHandle).toBeVisible()
  const paneBox = await pane.boundingBox()
  const chatBox = await page.locator('.chat-frame').boundingBox()
  expect(paneBox).not.toBeNull()
  expect(chatBox).not.toBeNull()
  expect(paneBox?.x).toBeGreaterThan(0)
  expect(paneBox?.width).toBeLessThan(869)
  expect(paneBox?.y).toBe(chatBox?.y)
  expect(paneBox?.height).toBe(chatBox?.height)
  const widthBefore = paneBox?.width ?? 0
  await resizeHandle.press('ArrowLeft')
  await expect.poll(async () => (await pane.boundingBox())?.width ?? 0).toBeGreaterThan(widthBefore)

  const chatWidthBeforeClose = (await page.locator('.chat-frame').boundingBox())?.width ?? 0
  // Observe the short transition in-page so a slow CDP round trip cannot miss it.
  const closing = await paneElement.evaluateHandle((pane) => {
    const observation = { seen: false }
    const observer = new MutationObserver(() => {
      if (pane.classList.contains('is-closing')) {
        observation.seen = true
        observer.disconnect()
      }
    })
    observer.observe(pane, { attributes: true, attributeFilter: ['class'] })
    return observation
  })
  await page.getByRole('button', { name: 'Close file preview' }).click()
  await expect.poll(() => closing.evaluate((value) => value.seen)).toBe(true)
  await closing.dispose()
  await expect
    .poll(async () => (await page.locator('.chat-frame').boundingBox())?.width ?? 0)
    .toBeGreaterThan(chatWidthBeforeClose)
  await expect(paneElement).toBeHidden()
})

test('uses a full-screen preview below 768px and returns to the cloud directory', async ({
  page,
}) => {
  await page.setViewportSize({ width: 767, height: 720 })
  await installApiMocks(page)
  await page.goto('/chat')

  await openCloudPreview(page, '云空间')
  const previewPane = page.getByRole('complementary', { name: 'File preview' })
  const paneBox = await previewPane.boundingBox()
  expect(paneBox).not.toBeNull()
  expect(paneBox?.x).toBe(0)
  expect(paneBox?.y).toBe(0)
  expect(paneBox?.width).toBe(767)
  expect(paneBox?.height).toBe(720)
  await expect(page.getByRole('separator', { name: 'Resize file preview' })).toBeHidden()

  await page.getByRole('button', { name: 'Close file preview' }).click()
  await expect(previewPane).toBeHidden()
  await expect(page.getByRole('heading', { name: '云空间' })).toBeVisible()
  await expect(page.getByRole('button', { name: /preview\.txt/ })).toBeVisible()
})

test('opens a Cloud Space PDF without sandboxing the browser PDF viewer', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 720 })
  await installApiMocks(page)
  await page.goto('/chat/c/e2e-file-preview')

  await page.getByRole('button', { name: '云空间', exact: true }).click()
  const pdfProbe = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/cloud-space/files/cloud-pdf/content') &&
      response.status() === 206
  )
  await page.getByRole('button', { name: /preview\.pdf/ }).click()
  await pdfProbe

  const iframe = page.locator('iframe[title="PDF preview: preview.pdf"]')
  await expect(iframe).toBeVisible()
  await expect(iframe).toHaveAttribute('src', /\/api\/cloud-space\/files\/cloud-pdf\/content$/)
  expect(await iframe.getAttribute('sandbox')).toBeNull()
  await expect(page.getByRole('button', { name: 'Download file' })).toBeVisible()
})
