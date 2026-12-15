import type { Browser, BrowserContext, Page } from '@playwright/test'
import { expect, test, type LiveStack } from './fixtures'
import { startStreamProxy } from './streamProxy'
import { checkColdHistory, isHistoryResponse, sendImageFollowUp } from './followUp'
import { LIVE_MODEL_NAME, LIVE_UPSTREAM_ID } from './serverHarness'

async function openFreshDraft(page: Page, baseUrl: string): Promise<void> {
  await page.goto(baseUrl)
  const newChatButton = page.getByRole('button', { name: '新建对话' })
  await expect(newChatButton).toBeVisible()
  await newChatButton.click()

  const responder = page.getByTestId('responder')
  await expect(responder).toBeEnabled()
  await expect(responder).toContainText(LIVE_MODEL_NAME)
  await expect(page.getByRole('textbox', { name: '消息' })).toBeVisible()
}

async function openCacheFreeContext(
  browser: Browser,
  sourcePage: Page,
  liveStack: LiveStack,
  proxy?: { server: string }
): Promise<{ context: BrowserContext; page: Page; cleanup: () => Promise<void> }> {
  const cookies = await sourcePage.context().cookies()
  const context = await browser.newContext({
    proxy,
    serviceWorkers: 'block',
    viewport: { width: 1280, height: 800 },
  })
  if (cookies.length > 0) {
    await context.addCookies(cookies)
  }
  const page = await context.newPage()
  const detach = liveStack.observePage(page)
  return {
    context,
    page,
    cleanup: async () => {
      detach()
      await context.close()
    },
  }
}

test('streams a reply end-to-end and persists history to server', async ({
  browser,
  page,
  liveStack,
}) => {
  const prompt = 'Live smoke prompt alpha'
  const firstChunk = 'LIVE_STREAM_PART_ONE '
  const secondChunk = 'LIVE_STREAM_PART_TWO'
  const fullReply = `${firstChunk}${secondChunk}`

  const handle = liveStack.upstream.enqueue({
    chunks: [firstChunk, secondChunk],
    holdAfterChunk: 0,
  })

  await openFreshDraft(page, liveStack.server.baseUrl)

  const composer = page.getByRole('textbox', { name: '消息' })
  await composer.fill(prompt)
  await page.getByRole('button', { name: '发送消息' }).click()

  await handle.reached
  await expect(page).toHaveURL(/\/chat\/c\/[^/]+$/)
  const conversationUrl = page.url()

  const stopButton = page.getByRole('button', { name: '停止生成' })
  await expect(stopButton).toBeVisible()
  await expect(page.locator('[data-message-id]', { hasText: firstChunk.trim() })).toBeVisible()
  await expect(page.getByTestId('message-sender')).toContainText(LIVE_MODEL_NAME)
  await expect(page.locator('[data-message-id]', { hasText: secondChunk })).toHaveCount(0)

  handle.release()
  const closed = await handle.closed
  expect(closed.aborted).toBe(false)

  await expect(page.locator('[data-message-id]', { hasText: fullReply })).toHaveCount(1)
  await expect(stopButton).toBeHidden()

  await page.reload()
  await expect(page.getByTestId('conversation-history-loading')).toBeHidden()

  const messageRows = page.locator('[data-message-id]')
  await expect(messageRows).toHaveCount(2)
  await expect(messageRows.nth(0)).toContainText(prompt)
  await expect(messageRows.nth(1)).toContainText(fullReply)

  // Verify persistence in a brand-new, cache-free browser context so local
  // storage or IndexedDB caches cannot mask a failed server persistence write.
  const proxy = await startStreamProxy(liveStack.server.baseUrl)
  let followUp
  try {
    const fresh = await openCacheFreeContext(browser, page, liveStack, { server: proxy.server })
    try {
      const historyPromise = fresh.page.waitForResponse((response) =>
        isHistoryResponse(response, liveStack.server.baseUrl)
      )
      await fresh.page.goto(conversationUrl)
      const historyResponse = await historyPromise
      expect(historyResponse.status()).toBe(200)
      const historyBody = await historyResponse.text()
      expect(historyBody).toContain(prompt)
      expect(historyBody).toContain(fullReply)

      await expect(fresh.page.getByTestId('conversation-history-loading')).toBeHidden()
      const freshRows = fresh.page.locator('[data-message-id]')
      await expect(freshRows).toHaveCount(2)
      await expect(freshRows.nth(0)).toContainText(prompt)
      await expect(freshRows.nth(1)).toContainText(fullReply)
      await expect(fresh.page.locator('[data-message-id]', { hasText: prompt })).toHaveCount(1)
      await expect(fresh.page.locator('[data-message-id]', { hasText: fullReply })).toHaveCount(1)
      await expect(fresh.page.getByRole('button', { name: '停止生成' })).toBeHidden()

      await expect(freshRows.nth(1).getByTestId('message-sender')).toContainText(LIVE_MODEL_NAME)
      const upstreamRequests = liveStack.upstream.requests()
      expect(upstreamRequests).toHaveLength(1)
      expect(upstreamRequests[0]?.model).toBe(LIVE_UPSTREAM_ID)
      expect(
        upstreamRequests[0]?.messages.some((m) => m.role === 'user' && m.text.includes(prompt))
      ).toBe(true)
      followUp = await sendImageFollowUp(fresh.page, liveStack, proxy, prompt, fullReply)
    } finally {
      await fresh.cleanup()
    }
  } finally {
    await proxy.close()
  }

  const cold = await openCacheFreeContext(browser, page, liveStack)
  try {
    await checkColdHistory(cold.page, conversationUrl, followUp.previous, followUp.imageKey)
  } finally {
    await cold.cleanup()
  }
  expect(liveStack.upstream.requests()).toHaveLength(2)
  expect(liveStack.apiResponses.length).toBeGreaterThan(0)
  expect(liveStack.unexpectedApiErrors()).toEqual([])
  expect(liveStack.pageErrors).toEqual([])
})

test('stops a live stream mid-flight and preserves terminal state across reload', async ({
  browser,
  page,
  liveStack,
}) => {
  const prompt = 'Live stop prompt beta'
  const partialChunk = 'PARTIAL_BEFORE_STOP '
  const withheldChunk = 'NEVER_DELIVERED_TAIL'

  const handle = liveStack.upstream.enqueue({
    chunks: [partialChunk, withheldChunk],
    holdAfterChunk: 0,
  })

  await openFreshDraft(page, liveStack.server.baseUrl)

  const composer = page.getByRole('textbox', { name: '消息' })
  await composer.fill(prompt)
  await page.getByRole('button', { name: '发送消息' }).click()

  await handle.reached
  await expect(page).toHaveURL(/\/chat\/c\/[^/]+$/)
  const conversationUrl = page.url()

  const stopButton = page.getByRole('button', { name: '停止生成' })
  await expect(stopButton).toBeVisible()
  await expect(page.locator('[data-message-id]', { hasText: partialChunk.trim() })).toBeVisible()

  await stopButton.click()

  const closed = await handle.closed
  expect(closed.aborted).toBe(true)

  await expect(stopButton).toBeHidden()
  await expect(page.locator('[data-message-id]', { hasText: withheldChunk })).toHaveCount(0)
  await expect(composer).toBeEnabled()

  await page.reload()
  await expect(page.getByTestId('conversation-history-loading')).toBeHidden()

  await expect(page.locator('[data-message-id]', { hasText: prompt })).toHaveCount(1)
  await expect(page.locator('[data-message-id]', { hasText: partialChunk.trim() })).toHaveCount(1)
  await expect(page.locator('[data-message-id]', { hasText: withheldChunk })).toHaveCount(0)
  await expect(stopButton).toBeHidden()

  const fresh = await openCacheFreeContext(browser, page, liveStack)
  try {
    const historyPromise = fresh.page.waitForResponse((response) =>
      isHistoryResponse(response, liveStack.server.baseUrl)
    )
    await fresh.page.goto(conversationUrl)
    const historyResponse = await historyPromise
    expect(historyResponse.status()).toBe(200)
    const historyBody = await historyResponse.text()
    expect(historyBody).toContain(prompt)
    expect(historyBody).toContain(partialChunk.trim())
    expect(historyBody).not.toContain(withheldChunk)

    await expect(fresh.page.getByTestId('conversation-history-loading')).toBeHidden()
    const freshRows = fresh.page.locator('[data-message-id]')
    await expect(freshRows).toHaveCount(2)
    await expect(freshRows.nth(0)).toContainText(prompt)
    await expect(freshRows.nth(1)).toContainText(partialChunk.trim())
    await expect(fresh.page.locator('[data-message-id]', { hasText: withheldChunk })).toHaveCount(0)
    await expect(fresh.page.getByRole('button', { name: '停止生成' })).toBeHidden()
  } finally {
    await fresh.cleanup()
  }

  const upstreamRequests = liveStack.upstream.requests()
  expect(upstreamRequests).toHaveLength(1)
  expect(upstreamRequests[0]?.aborted).toBe(true)
  expect(liveStack.apiResponses.length).toBeGreaterThan(0)
  expect(liveStack.unexpectedApiErrors()).toEqual([])
  expect(liveStack.pageErrors).toEqual([])
})

test('reconnects to an active stream after browser disconnect without duplicating messages', async ({
  browser,
  page,
  liveStack,
}) => {
  const prompt = 'Live reconnect prompt gamma'
  const firstChunk = 'RECONNECT_PART_ONE '
  const secondChunk = 'RECONNECT_PART_TWO'
  const fullReply = `${firstChunk}${secondChunk}`

  const handle = liveStack.upstream.enqueue({
    chunks: [firstChunk, secondChunk],
    holdAfterChunk: 0,
  })

  await openFreshDraft(page, liveStack.server.baseUrl)

  const composer = page.getByRole('textbox', { name: '消息' })
  await composer.fill(prompt)
  await page.getByRole('button', { name: '发送消息' }).click()

  await handle.reached
  await expect(page).toHaveURL(/\/chat\/c\/[^/]+$/)
  const conversationUrl = page.url()

  await expect(page.getByRole('button', { name: '停止生成' })).toBeVisible()
  await expect(page.locator('[data-message-id]', { hasText: firstChunk.trim() })).toBeVisible()
  await expect(page.locator('[data-message-id]', { hasText: secondChunk })).toHaveCount(0)

  // Disconnect the original browser page while the upstream stream is still held
  // mid-flight, then reattach from a fresh cache-free context before releasing.
  const cookies = await page.context().cookies()
  await page.goto('about:blank')

  const reconnected = await browser.newContext({
    serviceWorkers: 'block',
    viewport: { width: 1280, height: 800 },
  })
  if (cookies.length > 0) {
    await reconnected.addCookies(cookies)
  }
  const reconnectPage = await reconnected.newPage()
  const detach = liveStack.observePage(reconnectPage)
  try {
    await reconnectPage.goto(conversationUrl)

    const reconnectStopButton = reconnectPage.getByRole('button', { name: '停止生成' })
    await expect(reconnectStopButton).toBeVisible()
    await expect(
      reconnectPage.locator('[data-message-id]', { hasText: firstChunk.trim() })
    ).toBeVisible()
    await expect(reconnectPage.locator('[data-message-id]', { hasText: secondChunk })).toHaveCount(
      0
    )

    handle.release()
    const closed = await handle.closed
    expect(closed.aborted).toBe(false)

    await expect(reconnectStopButton).toBeHidden()
    const rows = reconnectPage.locator('[data-message-id]')
    await expect(rows).toHaveCount(2)
    await expect(rows.nth(0)).toContainText(prompt)
    await expect(rows.nth(1)).toContainText(fullReply)
    await expect(reconnectPage.locator('[data-message-id]', { hasText: prompt })).toHaveCount(1)
    await expect(reconnectPage.locator('[data-message-id]', { hasText: fullReply })).toHaveCount(1)
  } finally {
    detach()
    await reconnected.close()
  }

  const upstreamRequests = liveStack.upstream.requests()
  expect(upstreamRequests).toHaveLength(1)
  expect(
    upstreamRequests[0]?.messages.some((m) => m.role === 'user' && m.text.includes(prompt))
  ).toBe(true)
  expect(liveStack.apiResponses.length).toBeGreaterThan(0)
  expect(liveStack.unexpectedApiErrors()).toEqual([])
  expect(liveStack.pageErrors).toEqual([])
})
