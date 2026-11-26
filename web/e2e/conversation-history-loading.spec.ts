import { expect, test } from './fixtures/cdp'
import {
  activitySnapshot,
  activityStreamBody,
  baseApiResponses,
  branchMessages,
  isApiRequest,
  nativeAssistantRow,
  nativeUserRow,
} from './fixtures/entries'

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

  const snapshot = activitySnapshot({
    id: 'tree-e2e-history',
    title: 'E2E history conversation',
    last_message: 'E2E history answer',
    created_at: '2026-08-04T00:00:00Z',
    updated_at: '2026-08-04T00:00:01Z',
  })

  await page.route(isApiRequest, async (route) => {
    const { pathname } = new URL(route.request().url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })

    if (pathname === '/api/branches/tree-e2e-history/messages') {
      markHistoryRequested()
      await historyReleased
      await route.fulfill({
        json: branchMessages('tree-e2e-history', 'tree_tree-e2e-history', [
          nativeUserRow('tree-e2e-history', 1, 'E2E history question', {
            parentNo: 0,
            createdAt: '2026-08-04T00:00:00Z',
          }),
          nativeAssistantRow('tree-e2e-history', 2, 'E2E history answer', {
            parentNo: 1,
            model: 'e2e-model',
            createdAt: '2026-08-04T00:00:01Z',
          }),
        ]),
      })
      return
    }

    if (pathname === '/api/branches/tree-e2e-history/events') {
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

  await page.goto('/chat/c/tree-e2e-history')
  await historyRequested

  const loading = page.getByTestId('conversation-history-loading')
  await expect(loading).toBeVisible()
  await expect(loading).toHaveClass(/animate-spin/)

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
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: { run_id: `run-${id}`, status: 'succeeded', final_message_id: 2 },
    },
  })
  const snapshot = activitySnapshot(session('tree-a'), session('tree-b'))
  await page.route(isApiRequest, async (route) => {
    const { pathname } = new URL(route.request().url())
    // Background tasks of the open conversation: none.
    if (pathname.endsWith('/tasks')) return route.fulfill({ json: { tasks: [] } })
    const tree = pathname.match(/^\/api\/branches\/(tree-[ab])\/messages$/)?.[1]
    if (tree) {
      await new Promise((resolve) => setTimeout(resolve, 200))
      await route.fulfill({
        json: branchMessages(tree, `tree_${tree}`, [
          nativeUserRow(tree, 1, `${tree} question`, {
            parentNo: 0,
            createdAt: '2026-08-04T00:00:00Z',
          }),
          nativeAssistantRow(tree, 2, `${tree} answer`, {
            parentNo: 1,
            model: 'e2e-model',
            createdAt: '2026-08-04T00:00:01Z',
          }),
        ]),
      })
      return
    }
    if (pathname.endsWith('/events'))
      return route.fulfill({ contentType: 'text/event-stream', body: 'data: [DONE]\n\n' })
    if (pathname === '/api/activity/stream')
      return route.fulfill({
        contentType: 'text/event-stream',
        body: activityStreamBody(snapshot),
      })
    const responses: Record<string, unknown> = {
      ...baseApiResponses,
      '/api/activity/list': snapshot,
    }
    await route.fulfill({ json: responses[pathname] ?? {} })
  })
  await page.addInitScript(() => {
    const entered: string[] = []
    ;(window as unknown as { __entered: string[] }).__entered = entered
    document.addEventListener('animationstart', (event) => {
      const target = event.target as Element
      // Chromium starts an animation paused from the outset without playing it, as the
      // closed draft hint's waiting dots are: nothing enters.
      const paused = getComputedStyle(target).animationPlayState === 'paused'
      if (target.closest('[data-keyboard-content]') && !paused) entered.push(event.animationName)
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
