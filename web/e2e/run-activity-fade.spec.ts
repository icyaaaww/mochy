import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// The timing row belongs to its conversation: a new one shows none of the last run.
const row = (p: Page) => p.locator('.run-activity')
// The most visible of the row's parts, however many it has.
const maxOpacity = (p: Page) =>
  row(p).evaluate((el) =>
    Math.max(...[...el.children].map((child) => Number(getComputedStyle(child).opacity)))
  )

test('a new conversation fades out the whole timing row, timer included', async ({ page }) => {
  await installAgentApi(page)
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeEnabled()
  await page.getByRole('textbox', { name: '消息', exact: true }).fill('go')
  await page.getByRole('button', { name: '发送消息', exact: true }).click()
  await expect(row(page)).toHaveClass(/is-visible/)
  await expect(page.locator('.run-activity-elapsed')).toHaveText(/^\d+:\d{2}$/)

  const back = page.getByRole('button', { name: '打开对话列表', exact: true })
  if (await back.isVisible()) await back.click()
  await page.getByRole('button', { name: '新建对话', exact: true }).click()
  await expect(row(page)).not.toHaveClass(/is-visible/)
  await expect.poll(() => maxOpacity(page)).toBe(0)
})
