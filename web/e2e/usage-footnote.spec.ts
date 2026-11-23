import { expect, test } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import { branchMessages, nativeAssistantRow, nativeUserRow, treeMessages } from './fixtures/entries'

const usage = {
  input: 40_000,
  cache_read: 30_000,
  cache_write: 0,
  output: 2_000,
  reasoning: 0,
  total: 42_000,
}
const history = [
  nativeUserRow('tree-a', 1, 'Question', { parentNo: 0, createdAt: '2026-10-13T00:00:00Z' }),
  nativeAssistantRow('tree-a', 2, 'Answer', {
    parentNo: 1,
    createdAt: '2026-10-13T00:00:01Z',
    model: 'model-a',
    mode: 'agent',
    usage,
  }),
]

test('the usage line sits beside the timer and leaves with it for the map', async ({ page }) => {
  await installAgentApi(page)
  await page.route('**/api/branches/tree-a/messages', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: branchMessages('tree-a', 'tree_tree-a', history) })
      : route.fallback()
  )
  await page.route(/\/api\/trees\/(?:tree_)?tree-a\/messages$/, (route) =>
    route.fulfill({ json: treeMessages('tree_tree-a', 'tree-a', history) })
  )
  await page.goto('/chat/c/tree-a')

  const line = page.getByTestId('context-footnote')
  await expect(line).toBeVisible()
  await expect(line).toHaveAttribute('title', '上下文已用 42k，缓存命中 75%')
  // It fades through its glass (the words and the blur under them), not its own opacity.
  const item = line.locator('.footnote-item').first()
  const opacity = () => item.evaluate((el) => Number(getComputedStyle(el).opacity))

  await page.locator('[data-map-toggle]').click()
  await expect(page.locator('.conversation-map-host.composer-hidden')).toHaveCount(1)
  await expect.poll(opacity).toBe(0)
  await expect(line).toHaveCSS('pointer-events', 'none')

  await page.locator('[data-map-toggle]').click()
  await expect(page.locator('.conversation-map-host.composer-hidden')).toHaveCount(0)
  await expect.poll(opacity).toBe(1)
})
