import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// At the default density a conversation's title is 500 over its 400 summary, and the open
// conversation's row keeps it; ChatSidebar.test.ts pins that this row carries the selected slip.
// A compact row has no summary and its title is 400. Computed weight needs a real browser.

const row = (page: Page, id: string) => page.locator(`[data-conversation-id="${id}"]`)

const rows = [
  { id: 'tree-a', title: 'Conversation A', summary: 'Answer tree-a' },
  { id: 'tree-b', title: 'Conversation B', summary: 'Answer tree-b' },
]

const open = async (page: Page, path: string) => {
  await page.setViewportSize({ width: 1280, height: 800 })
  await installAgentApi(page)
  await page.goto(path)
}

test('a title is 500 over its 400 summary', async ({ page }) => {
  await open(page, '/chat')
  for (const { id, title, summary } of rows) {
    await expect(row(page, id).getByText(title, { exact: true })).toHaveCSS('font-weight', '500')
    await expect(row(page, id).getByText(summary, { exact: true })).toHaveCSS('font-weight', '400')
  }
})

test('the open conversation keeps its 500 title', async ({ page }) => {
  await open(page, '/chat/c/tree-a')
  await expect(row(page, 'tree-a').getByText('Conversation A', { exact: true })).toHaveCSS(
    'font-weight',
    '500'
  )
})

test('a compact row has no summary and a 400 title', async ({ page }) => {
  await page.addInitScript(() =>
    localStorage.setItem('eino_flow_ui:v1:conversation_list_compact', 'true')
  )
  await open(page, '/chat')
  for (const { id, title, summary } of rows) {
    await expect(row(page, id).getByText(summary, { exact: true })).toHaveCount(0)
    await expect(row(page, id).getByText(title, { exact: true })).toHaveCSS('font-weight', '400')
  }
})
