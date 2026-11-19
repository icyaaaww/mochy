import { expect, test } from './fixtures/cdp'
import { activitySnapshot } from './fixtures/entries'

test('shows a spinner until uncached conversation history is rendered', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  let releaseHistory!: () => void
  let markHistoryRequested!: () => void
  const historyReleased = new Promise<void>((resolve) => {
    releaseHistory = resolve
  })
  const historyRequested = new Promise<void>((resolve) => {
    markHistoryRequested = resolve
  })

  await page.route('**/api/v1/**', async (route) => {
    const { pathname } = new URL(route.request().url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })

    if (pathname === '/api/v1/sessions/tree-e2e-history') {
      markHistoryRequested()
      await historyReleased
      await route.fulfill({
        json: {
          messages: [
            {
              id: 1,
              role: 'user',
              content: 'E2E history question',
              created_at: '2026-08-04T00:00:00Z',
            },
            {
              id: 2,
              role: 'assistant',
              content: 'E2E history answer',
              model: 'e2e-model',
              created_at: '2026-08-04T00:00:01Z',
            },
          ],
        },
      })
      return
    }

    if (pathname === '/api/v1/sessions/tree-e2e-history/events') {
      await route.fulfill({
        contentType: 'text/event-stream',
        body: 'data: [DONE]\n\n',
      })
      return
    }

    const responses: Record<string, unknown> = {
      '/api/v1/sessions/activity': activitySnapshot({
        id: 'tree-e2e-history',
        title: 'E2E history conversation',
        last_message: 'E2E history answer',
        created_at: '2026-08-04T00:00:00Z',
        updated_at: '2026-08-04T00:00:01Z',
      }),
      '/api/v1/models': [],
      '/api/v1/providers': [],
      '/api/v1/request-formats': { formats: [] },
      '/api/v1/preferences': {},
    }

    await route.fulfill({ json: responses[pathname] ?? {} })
  })

  await page.goto('/chat/c/tree-e2e-history')
  await historyRequested

  const loading = page.getByTestId('conversation-history-loading')
  await expect(loading).toBeVisible()
  await expect(loading.locator('svg')).toHaveClass(/animate-spin/)

  // A full-sheet loading overlay used to intercept this button's first tap.
  const back = page.getByRole('button', { name: '打开对话列表', exact: true })
  const receivesTap = await back.evaluate((button) => {
    const rect = button.getBoundingClientRect()
    return button.contains(
      document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)
    )
  })
  expect(receivesTap).toBe(true)

  releaseHistory()

  await expect(loading).toBeHidden()
  await expect(page.getByText('E2E history question')).toBeVisible()
  await expect(page.locator('[data-line]', { hasText: 'E2E history answer' })).toBeVisible()
})

test('opens an uncached conversation with a finished run without bubble entrances', async ({
  page,
}) => {
  // A latest run makes opening the conversation load its history twice, overlapping.
  const session = (id: string) => ({
    id,
    title: id,
    last_message: 'answer',
    created_at: '2026-08-04T00:00:00Z',
    updated_at: '2026-08-04T00:00:01Z',
    activity: {
      version: 1,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: { run_id: `run-${id}`, session_id: id, status: 'succeeded', final_message_id: 2 },
    },
  })
  await page.route('**/api/v1/**', async (route) => {
    const { pathname } = new URL(route.request().url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })
    const tree = pathname.match(/^\/api\/v1\/sessions\/(tree-[ab])$/)?.[1]
    if (tree) {
      await new Promise((resolve) => setTimeout(resolve, 200))
      await route.fulfill({
        json: {
          messages: [
            {
              id: 1,
              role: 'user',
              content: `${tree} question`,
              created_at: '2026-08-04T00:00:00Z',
            },
            {
              id: 2,
              role: 'assistant',
              content: `${tree} answer`,
              model: 'e2e-model',
              created_at: '2026-08-04T00:00:01Z',
            },
          ],
        },
      })
      return
    }
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })
    if (pathname.endsWith('/events'))
      return route.fulfill({ contentType: 'text/event-stream', body: 'data: [DONE]\n\n' })
    const responses: Record<string, unknown> = {
      '/api/v1/sessions/activity': activitySnapshot(session('tree-a'), session('tree-b')),
      '/api/v1/models': [],
      '/api/v1/providers': [],
      '/api/v1/request-formats': { formats: [] },
      '/api/v1/preferences': {},
    }
    await route.fulfill({ json: responses[pathname] ?? {} })
  })
  await page.addInitScript(() => {
    const entered: string[] = []
    ;(window as unknown as { __entered: string[] }).__entered = entered
    document.addEventListener('animationstart', (event) => {
      if ((event.target as Element).closest('[data-keyboard-content]'))
        entered.push(event.animationName)
    })
  })
  const entered = () =>
    page.evaluate(() => (window as unknown as { __entered: string[] }).__entered)

  await page.goto('/chat/c/tree-a')
  await expect(page.getByText('tree-a question')).toBeVisible()
  await page.waitForTimeout(700)
  expect(await entered()).toEqual([])

  await page.getByText('tree-b', { exact: true }).first().click()
  await expect(page.getByText('tree-b question')).toBeVisible()
  await page.waitForTimeout(700)
  expect(await entered()).toEqual([])
})
