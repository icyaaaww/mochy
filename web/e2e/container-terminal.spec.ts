import { expect, test, type Page } from './fixtures/cdp'
import {
  activitySnapshot,
  activityStreamBody,
  baseApiResponses,
  branchMessages,
  isApiRequest,
  nativeAssistantRow,
} from './fixtures/entries'

const installTerminalApiMocks = async (page: Page) => {
  const snapshot = activitySnapshot({
    id: 'e2e-terminal',
    title: 'Terminal conversation',
    last_message: 'Chat remains visible beside terminal',
    created_at: '2026-08-05T00:00:00Z',
    updated_at: '2026-08-05T00:00:00Z',
  })
  await page.route(isApiRequest, async (route) => {
    const request = route.request()
    const { pathname } = new URL(request.url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })
    if (pathname === '/api/environments') {
      await route.fulfill({
        json: [
          {
            id: 'terminal-container',
            image: 'sandbox:latest',
            state: 'running',
            status: 'Up',
            created: 1,
            work_dir: '/workspace',
            network_mode: 'none',
          },
          {
            id: 'stopped-container',
            image: 'sandbox:latest',
            state: 'exited',
            status: 'Exited',
            created: 1,
            work_dir: '/workspace',
            network_mode: 'none',
          },
        ],
      })
      return
    }
    if (pathname === '/api/environments/terminal-container') {
      await route.fulfill({
        json: {
          id: 'terminal-container',
          image: 'sandbox:latest',
          state: 'running',
          status: 'Up',
          created: 1,
          work_dir: '/workspace',
          network_mode: 'none',
        },
      })
      return
    }
    if (pathname === '/api/environments/terminal-container/files') {
      await route.fulfill({
        json: {
          current_path: '/',
          parent_path: '/',
          entries: [
            {
              name: 'hello.txt',
              path: '/hello.txt',
              is_dir: false,
              size: 6,
              modified_at: '2026-08-05T00:00:00Z',
              content_type: 'text/plain',
              preview_kind: 'text',
              previewable: true,
            },
          ],
          next_cursor: '',
          truncated: false,
        },
      })
      return
    }
    if (pathname === '/api/environments/terminal-container/files/content') {
      await route.fulfill({
        status: 206,
        headers: {
          'content-type': 'text/plain; charset=utf-8',
          'content-range': 'bytes 0-5/6',
          'content-length': '6',
        },
        body: 'hello\n',
      })
      return
    }
    if (pathname === '/api/branches/e2e-terminal/messages') {
      await route.fulfill({
        json: branchMessages('e2e-terminal', 'tree_e2e-terminal', [
          nativeAssistantRow('e2e-terminal', 1, 'Chat remains visible beside terminal', {
            parentNo: 0,
            model: 'e2e-model',
            createdAt: '2026-08-05T00:00:00Z',
          }),
        ]),
      })
      return
    }
    if (pathname === '/api/branches/e2e-terminal/events') {
      await route.fulfill({ contentType: 'text/event-stream', body: 'data: [DONE]\n\n' })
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

  await page.routeWebSocket(/\/api\/environments\/terminal-container\/terminal/, (ws) => {
    let inputBuffer = ''
    ws.send(JSON.stringify({ type: 'ready' }))
    ws.send(Buffer.from('\u001b[32mterminal-ready\u001b[0m\r\n$ '))
    ws.onMessage((message) => {
      if (typeof message === 'string') return
      inputBuffer += message.toString('utf8')
      if (inputBuffer.includes('echo terminal-e2e')) {
        ws.send(Buffer.from('echo terminal-e2e\r\nterminal-e2e\r\n$ '))
        inputBuffer = ''
      }
    })
  })
}

test('keeps a live terminal in the desktop third column while previewing a file', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 })
  await installTerminalApiMocks(page)
  await page.goto('/chat/c/e2e-terminal')
  await page.getByRole('button', { name: '容器', exact: true }).click()
  await page.getByRole('button', { name: 'Open terminal for terminal' }).click()

  const terminalPane = page.getByRole('complementary', { name: 'Container terminal' })
  await expect(terminalPane).toBeVisible()
  await expect(page.getByText('Chat remains visible beside terminal')).toBeVisible()
  await expect(terminalPane.getByText('Connected')).toBeVisible()
  await expect(page.locator('.xterm-rows')).toContainText('terminal-ready')

  const paneBox = await terminalPane.boundingBox()
  expect(paneBox?.width).toBeLessThan(1280)
  await expect(page.getByRole('separator', { name: 'Resize file preview' })).toBeVisible()

  const input = page.locator('.xterm-helper-textarea')
  await input.focus()
  await page.keyboard.type('echo terminal-e2e')
  await page.keyboard.press('Enter')
  await expect(page.locator('.xterm-rows')).toContainText('terminal-e2e')

  await page.getByRole('button', { name: /terminal running/i }).click()
  await page.getByRole('button', { name: /hello\.txt/ }).click()
  const filePane = page.getByRole('complementary', { name: 'File preview' })
  await expect(filePane).toBeVisible()
  await expect(filePane.getByText('hello', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Close file preview' }).click()

  await expect(terminalPane).toBeVisible()
  await expect(page.locator('.xterm-rows')).toContainText('terminal-e2e')
  await page.getByRole('button', { name: 'Close terminal', exact: true }).click()
  await expect(terminalPane).toBeHidden()
})

test('uses a full-screen terminal on mobile and restores the container list after close', async ({
  page,
}) => {
  await page.setViewportSize({ width: 767, height: 720 })
  await installTerminalApiMocks(page)
  await page.goto('/chat')
  await page.getByRole('button', { name: '容器', exact: true }).click()
  await page.getByRole('button', { name: 'Open terminal for terminal' }).click()

  const terminalPane = page.getByRole('complementary', { name: 'Container terminal' })
  await expect(terminalPane).toBeVisible()
  const box = await terminalPane.boundingBox()
  expect(box).toMatchObject({ x: 0, y: 0, width: 767, height: 720 })
  await expect(page.getByRole('separator', { name: 'Resize file preview' })).toBeHidden()

  await page.getByRole('button', { name: 'Close terminal', exact: true }).click()
  await expect(terminalPane).toBeHidden()
  await expect(page.getByRole('heading', { name: '容器' })).toBeVisible()
})
