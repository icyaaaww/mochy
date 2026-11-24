import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import {
  activitySnapshot,
  activityStreamBody,
  branchMessages,
  isApiRequest,
  nativeAssistantRow,
  nativeUserRow,
} from './fixtures/entries'

// Offline, the queued turns stay as they were with no notice; back online they
// catch up in place: a turn delivered meanwhile hands off to its real bubble.

const ts = '2026-09-24T00:00:00Z'
const pending = (seq: number, text: string, status: 'queued' | 'delivered' = 'queued') => ({
  item: `item-${seq}`,
  branch: 'tree-a',
  seq,
  deliver: 'next_call',
  status,
  key: `sub-${seq}`,
  ...(status === 'delivered' ? { message_id: `inbox_${seq}` } : {}),
  message: { text },
  queued_at: ts,
})
const history = [
  nativeUserRow('tree-a', 10, 'Question tree-a', { parentNo: 0, createdAt: ts }),
  nativeAssistantRow('tree-a', 11, 'Answer tree-a', {
    parentNo: 10,
    model: 'model-a',
    mode: 'agent',
    createdAt: ts,
  }),
]

async function open(page: Page, items: unknown[]) {
  const server = { offline: false, items, history, ran: false }
  await installAgentApi(page)
  await page.route(isApiRequest, async (route) => {
    if (server.offline) return route.abort('internetdisconnected')
    const path = new URL(route.request().url()).pathname.replace(/^\/api/, '')
    if (path === '/branches/tree-a/inbox') return route.fulfill({ json: { items: server.items } })
    if (path === '/branches/tree-a/messages' && route.request().method() === 'GET')
      return route.fulfill({ json: branchMessages('tree-a', 'tree_tree-a', server.history) })
    // A run happened meanwhile: the activity feed reports it on reconnect.
    if (server.ran && path === '/activity/stream') {
      const snapshot = activitySnapshot({
        id: 'tree-a',
        title: 'Conversation A',
        created_at: ts,
        updated_at: ts,
      })
      const tree = snapshot.trees['tree_tree-a']!
      tree.version = 2
      Object.assign(tree.branches[0]!, {
        latest_run: {
          run_id: 'run-away',
          status: 'succeeded',
          final_message_id: 13,
        },
      })
      return route.fulfill({
        contentType: 'text/event-stream',
        body: activityStreamBody(snapshot),
      })
    }
    return route.fallback()
  })
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeVisible()
  const setOffline = async (offline: boolean) => {
    server.offline = offline
    await page.context().setOffline(offline)
    await page.evaluate(
      (event) => window.dispatchEvent(new Event(event)),
      offline ? 'focus' : 'online'
    )
  }
  return { server, setOffline }
}

const section = (page: Page) => page.getByRole('region', { name: '排队消息' })
const rows = (page: Page) => section(page).locator('li')

// A fixed-position copy of the bubble is what drops into the composer.
const watchComposerDrops = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { drops: number }
    w.drops = 0
    new MutationObserver((records) => {
      for (const record of records)
        for (const node of record.addedNodes)
          if (node instanceof HTMLElement && node.classList.contains('queued-turn-bubble'))
            w.drops++
    }).observe(document.body, { childList: true })
  })

test('keeps queued turns as they were while offline, without a notice', async ({ page }) => {
  const { setOffline } = await open(page, [pending(1, 'queued one'), pending(2, 'queued two')])
  await expect(rows(page)).toHaveCount(2)
  await setOffline(true)
  // Give the failed refresh time to land.
  await page.waitForTimeout(500)
  await expect(rows(page)).toHaveText([/queued one/, /queued two/])
  await expect(section(page).getByRole('alert')).toHaveCount(0)
})

test('shows nothing while offline when nothing is queued', async ({ page }) => {
  const { setOffline } = await open(page, [])
  await expect(section(page)).toBeHidden()
  await setOffline(true)
  await page.waitForTimeout(500)
  await expect(section(page)).toBeHidden()
})

test('catches up after reconnecting: a turn delivered meanwhile hands off in place', async ({
  page,
}) => {
  const { server, setOffline } = await open(page, [
    pending(1, 'queued one'),
    pending(2, 'queued two'),
  ])
  await expect(rows(page)).toHaveCount(2)
  await setOffline(true)
  await page.waitForTimeout(500)

  server.items = [pending(1, 'queued one', 'delivered'), pending(2, 'queued two')]
  server.history = [
    ...history,
    nativeUserRow('tree-a', 12, 'queued one', {
      parentNo: 11,
      createdAt: ts,
      clientId: 'inbox_1',
      inboxSeq: 1,
    }),
    nativeAssistantRow('tree-a', 13, 'Reply to one', {
      parentNo: 12,
      model: 'model-a',
      mode: 'agent',
      createdAt: ts,
    }),
  ]
  server.ran = true
  const stays = await rows(page).nth(1).elementHandle()
  await watchComposerDrops(page)
  await setOffline(false)

  await expect(page.locator('[data-inbox-id="1"]')).toContainText('queued one')
  await expect(page.getByText('Reply to one')).toBeVisible()
  await expect(rows(page)).toHaveText([/queued two/])
  // The turn still queued keeps its row; the delivered one never fell back into the composer.
  expect(await stays!.evaluate((li) => li.isConnected)).toBe(true)
  expect(await page.evaluate(() => (window as unknown as { drops: number }).drops)).toBe(0)
  await expect(page.locator('[data-keyboard-composer] textarea')).toHaveValue('')
  await expect(section(page).getByRole('alert')).toHaveCount(0)
})
