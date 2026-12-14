import { expect, test } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import { nativeAssistantRow, nativeUserRow } from './fixtures/entries'

test('a wide table pans inside the reply and vertical scrolling stays with the conversation', async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 740 })
  const api = await installAgentApi(page)
  const columns = Array.from({ length: 14 }, (_, i) => `列${i + 1}`)
  const text = [
    '表前说明\n',
    columns.join(' | '),
    columns.map(() => '---').join(' | '),
    ...Array(20).fill(columns.join(' | ')),
    '\n表后说明',
  ].join('\n')
  api.histories.set('tables', [
    nativeUserRow('tables', 1, '列出数据'),
    nativeAssistantRow('tables', 2, text, { id: 'reply', model: 'model-a' }),
  ])
  await page.goto('/chat/c/tables')

  const table = page.getByRole('table')
  const chat = page.locator('[data-keyboard-scroll]')
  await table.evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await table.hover()
  const scrollTop = () => chat.evaluate((el) => el.scrollTop)
  const before = await scrollTop()
  await page.mouse.wheel(1000, 0)
  await expect(table.getByRole('cell', { name: '列14' }).nth(10)).toBeInViewport({ ratio: 0.95 })
  expect(await chat.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0)
  expect(await scrollTop()).toBe(before)

  await page.mouse.wheel(0, -150)
  await expect.poll(scrollTop).toBeLessThan(before)
})
