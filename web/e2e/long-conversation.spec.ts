import { devices } from '@playwright/test'
import { expect, recordWindowErrors, test, type Page } from './fixtures/cdp'
import {
  activitySnapshot,
  branchMessages,
  installConversationApi,
  nativeAssistantRow,
  nativeUserRow,
  type NativeMessageRow,
} from './fixtures/entries'

// A long history mounts only the rows near the viewport. Scrolling through it must
// move steadily, land on the real bottom, and never replay an entrance animation.
const scrollThroughHistory = async (page: Page, leaveBottom: () => Promise<void>) => {
  const COUNT = 400
  const messages = Array.from({ length: COUNT }, (_, i) =>
    i % 2
      ? nativeAssistantRow('tree-long', i + 1, `answer ${i + 1} `.repeat(40 + (i % 7) * 20), {
          parentNo: i,
          model: 'e2e-model',
          createdAt: '2026-10-11T00:00:00Z',
        })
      : nativeUserRow('tree-long', i + 1, `question ${i + 1}`, {
          parentNo: i,
          createdAt: '2026-10-11T00:00:00Z',
        })
  )
  const snapshot = activitySnapshot({
    id: 'tree-long',
    title: 'Long conversation',
    last_message: 'answer',
    created_at: '2026-10-11T00:00:00Z',
    updated_at: '2026-10-11T00:00:01Z',
  })
  await installConversationApi(page, snapshot, async (route, pathname, respond) => {
    if (pathname === '/api/branches/tree-long/messages')
      return route.fulfill({ json: branchMessages('tree-long', 'tree_tree-long', messages) })
    if (pathname === '/api/branches/tree-long/events')
      return route.fulfill({ status: 404, json: { error: 'run not found' } })
    return respond()
  })
  await page.addInitScript(() => {
    const entered: string[] = []
    ;(window as unknown as { __entered: string[] }).__entered = entered
    document.addEventListener('animationstart', (event) => {
      if ((event.target as Element).closest('[data-keyboard-content]'))
        entered.push(event.animationName)
    })
  })

  await page.goto('/chat/c/tree-long')
  await expect(page.getByText(`question ${COUNT - 1}`, { exact: true })).toBeVisible()
  await page.waitForTimeout(700)

  const state = () =>
    page.evaluate(() => {
      const scroller = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
      return {
        top: Math.round(scroller.scrollTop),
        max: scroller.scrollHeight - scroller.clientHeight,
        rows: scroller.querySelectorAll('[data-message-id]').length,
        entered: (window as unknown as { __entered: string[] }).__entered.length,
      }
    })

  const opened = await state()
  expect(opened.top).toBeGreaterThanOrEqual(opened.max - 2)
  expect(opened.rows).toBeLessThan(60)

  await leaveBottom()
  await page.waitForTimeout(400)

  // Scroll through the whole history both ways at a reading pace, one step a frame.
  // Rows mount and get measured as they arrive; a row on screen must move exactly
  // by the step, never jump.
  const steps = await page.evaluate(async () => {
    const scroller = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
    const frames = () =>
      new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    const jumps: string[] = []
    const walk = async (delta: number) => {
      for (let i = 0; i < 2000; i++) {
        const max = scroller.scrollHeight - scroller.clientHeight
        const target = Math.min(Math.max(scroller.scrollTop + delta, 0), max)
        const viewport = scroller.getBoundingClientRect()
        const anchor = [...scroller.querySelectorAll<HTMLElement>('[data-message-id]')].find(
          (row) => row.getBoundingClientRect().bottom > viewport.top + 10
        )
        const id = anchor?.dataset.messageId
        const before = anchor?.getBoundingClientRect().top ?? 0
        const moved = target - scroller.scrollTop
        scroller.scrollTop = target
        await frames()
        const after = id
          ? scroller
              .querySelector<HTMLElement>(`[data-message-id="${id}"]`)
              ?.getBoundingClientRect().top
          : undefined
        if (after !== undefined && Math.abs(before - moved - after) > 8)
          jumps.push(`${delta < 0 ? 'up' : 'down'} ${id}: ${Math.round(before - moved - after)}px`)
        if (target === 0 || target === max) break
      }
      return scroller.scrollTop
    }
    const reachedTop = await walk(-120)
    await walk(120)
    return { jumps, reachedTop }
  })
  expect(steps.reachedTop).toBe(0)
  expect(steps.jumps).toEqual([])

  const back = await state()
  expect(back.top).toBeGreaterThanOrEqual(back.max - 2)
  expect(back.rows).toBeLessThan(60)
  // Rows mounted again while scrolling are history: no entrance replays.
  expect(back.entered).toBe(opened.entered)
}

test('scrolls a 400-message conversation through virtualized rows', async ({ page }) => {
  // Walking 400 rows one frame per step, both ways, takes most of a minute.
  test.setTimeout(120_000)
  // A reader leaves the bottom by scrolling; a bare scrollTop write would be re-pinned.
  await scrollThroughHistory(page, async () => {
    await page.locator('[data-keyboard-scroll]').hover()
    await page.mouse.wheel(0, -600)
  })
})

// The virtualizer defers scroll compensation on iOS (it tells by the user agent)
// while the reader scrolls; rows mounting above must still not move what is on screen.
// The browser engine stays the project's: only a top-level `use` may switch it.
const { defaultBrowserType: _engine, ...iPhone } = devices['iPhone 13']
test.describe('on an iPhone', () => {
  test.use(iPhone)
  test('scrolls a 400-message conversation through virtualized rows', async ({ page }) => {
    test.setTimeout(150_000)
    // No wheel in mobile WebKit: a jump far past the threshold leaves the bottom too.
    await scrollThroughHistory(page, () =>
      page.evaluate(() => {
        const scroller = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
        scroller.scrollTop = scroller.scrollHeight - scroller.clientHeight - 3000
      })
    )
  })
})

// A reply typed out under a long, virtualized history keeps the reader on its last line.
test('follows a streaming reply at the bottom of a long conversation', async ({ page }) => {
  const { installAgentApi } = await import('./fixtures/agent-api')
  await installAgentApi(page)
  const history: NativeMessageRow[] = Array.from({ length: 300 }, (_, i) =>
    i % 2
      ? nativeAssistantRow('tree-a', 1000 + i, `answer ${i} `.repeat(60), {
          parentNo: 1000 + i - 1,
          model: 'model-a',
          mode: 'agent',
          createdAt: '2026-10-11T00:00:00Z',
        })
      : nativeUserRow('tree-a', 1000 + i, `question ${i}`, {
          parentNo: i === 0 ? 0 : 1000 + i - 1,
          createdAt: '2026-10-11T00:00:00Z',
        })
  )
  const reply = Array.from({ length: 120 }, (_, i) => `Line ${i} of a long streamed reply.\n\n`)
  // Registered after the fixture, so these two routes win.
  await page.route(/\/api\/branches\/tree-a\/messages(?:\?|$)/, (route) => {
    if (route.request().method() === 'POST') {
      // The finished run reloads history; it must hold the new turn and reply.
      history.push(
        nativeUserRow('tree-a', 2000, 'go', { parentNo: 1299, createdAt: '2026-10-11T00:00:01Z' }),
        nativeAssistantRow('tree-a', 2001, reply.join(''), {
          parentNo: 2000,
          id: 'reply-long',
          model: 'model-a',
          mode: 'agent',
          createdAt: '2026-10-11T00:00:01Z',
        })
      )
      return route.fulfill({
        status: 202,
        json: {
          run: 'run-long',
          exec: 'exec-long',
          tree: 'tree_tree-a',
          branch: 'tree-a',
          queued: false,
        },
      })
    }
    return route.fulfill({ json: branchMessages('tree-a', 'tree_tree-a', history) })
  })
  await page.route('**/api/branches/tree-a/events**', (route) => {
    if (new URL(route.request().url()).searchParams.get('run') !== 'run-long')
      return route.fallback()
    const events = [
      { type: 'RUN_STARTED', threadId: 'tree_tree-a', sessionId: 'tree-a', runId: 'run-long' },
      { type: 'TEXT_MESSAGE_START', messageId: 'reply-long', role: 'assistant' },
      ...reply.map((delta) => ({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'reply-long', delta })),
      { type: 'TEXT_MESSAGE_END', messageId: 'reply-long' },
      { type: 'RUN_FINISHED', threadId: 'tree_tree-a', runId: 'run-long' },
    ]
    return route.fulfill({
      contentType: 'text/event-stream',
      body: events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join(''),
    })
  })

  await page.goto('/chat/c/tree-a')
  await expect(page.getByText('question 298', { exact: true })).toBeVisible()
  await page.waitForTimeout(500)
  // Sample the distance from the bottom every frame while the reply types out.
  await page.evaluate(() => {
    const scroller = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
    const gaps: number[] = []
    ;(window as unknown as { __gaps: number[] }).__gaps = gaps
    const sample = () => {
      gaps.push(scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop)
      requestAnimationFrame(sample)
    }
    requestAnimationFrame(sample)
  })
  await page.getByRole('textbox', { name: '消息', exact: true }).fill('go')
  await page.getByRole('button', { name: '发送消息', exact: true }).click()
  await expect(page.getByText('Line 119 of a long streamed reply.', { exact: true })).toBeVisible({
    timeout: 20_000,
  })
  await page.waitForTimeout(600)
  const gaps = await page.evaluate(() => (window as unknown as { __gaps: number[] }).__gaps)
  // The run's history reload lands in one frame, which the next re-pins (as before
  // virtualization). Rows remounting there may trail by under a line for one more
  // frame; otherwise the view stays on the last line throughout.
  expect(gaps.filter((gap) => gap > 120).length).toBeLessThanOrEqual(1)
  expect(gaps.filter((gap) => gap > 2).length).toBeLessThanOrEqual(2)
  expect(gaps.at(-1)).toBeLessThanOrEqual(2)
  const rows = await page.locator('[data-message-id]').count()
  expect(rows).toBeLessThan(60)
})

// A reply streamed in this session unmounts once the reader scrolls far up. Coming
// straight back must show it as it was left, not type it out again.
const remountStreamedReply = async (page: Page, leaveBottom: () => Promise<void>) => {
  const windowErrors = await recordWindowErrors(page)
  const { installAgentApi } = await import('./fixtures/agent-api')
  await installAgentApi(page)
  const history: NativeMessageRow[] = Array.from({ length: 200 }, (_, i) =>
    i % 2
      ? nativeAssistantRow('tree-a', 1000 + i, `answer ${i} `.repeat(60), {
          parentNo: 1000 + i - 1,
          model: 'model-a',
          mode: 'agent',
          createdAt: '2026-10-11T00:00:00Z',
        })
      : nativeUserRow('tree-a', 1000 + i, `question ${i}`, {
          parentNo: i === 0 ? 0 : 1000 + i - 1,
          createdAt: '2026-10-11T00:00:00Z',
        })
  )
  const firstReply = `First reply ${'word '.repeat(300)}end.`
  let turn = 0
  const runEvents = new Map<string, string>()
  await page.route(/\/api\/branches\/tree-a\/messages(?:\?|$)/, (route) => {
    if (route.request().method() === 'POST') {
      turn++
      const replyId = `reply-${turn}`
      const runId = `run-${turn}`
      const reply = turn === 1 ? firstReply : 'Second reply.'
      // Persisted under the live ids, as the backend does: the reload keeps the live rows.
      history.push(
        nativeUserRow('tree-a', 3000 + turn * 2, `turn ${turn}`, {
          parentNo: history.at(-1)?.no ?? 0,
          clientId: `user-${turn}`,
          createdAt: '2026-10-11T00:00:01Z',
        }),
        nativeAssistantRow('tree-a', 3001 + turn * 2, reply, {
          parentNo: 3000 + turn * 2,
          id: replyId,
          model: 'model-a',
          mode: 'agent',
          createdAt: '2026-10-11T00:00:01Z',
        })
      )
      const events = [
        { type: 'RUN_STARTED', threadId: 'tree_tree-a', sessionId: 'tree-a', runId },
        { type: 'TEXT_MESSAGE_START', messageId: replyId, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: replyId, delta: reply },
        { type: 'TEXT_MESSAGE_END', messageId: replyId },
        { type: 'RUN_FINISHED', threadId: 'tree_tree-a', runId },
      ]
      runEvents.set(runId, events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join(''))
      return route.fulfill({
        status: 202,
        json: {
          run: runId,
          exec: `exec-${turn}`,
          tree: 'tree_tree-a',
          branch: 'tree-a',
          queued: false,
        },
      })
    }
    return route.fulfill({ json: branchMessages('tree-a', 'tree_tree-a', history) })
  })
  await page.route('**/api/branches/tree-a/events**', (route) => {
    const runId = new URL(route.request().url()).searchParams.get('run')
    if (!runId || !runEvents.has(runId)) return route.fallback()
    const body = runEvents.get(runId)!
    runEvents.delete(runId)
    return route.fulfill({ contentType: 'text/event-stream', body })
  })

  await page.goto('/chat/c/tree-a')
  await expect(page.getByText('question 198', { exact: true })).toBeVisible()
  const input = page.getByRole('textbox', { name: '消息', exact: true })
  const send = page.getByRole('button', { name: '发送消息', exact: true })
  // The sidebar preview can contain the same text as the latest reply.
  const chat = page.locator('[data-keyboard-content]')
  await input.fill('turn 1')
  await send.click()
  await expect(chat.getByText(/end\.$/)).toBeVisible({ timeout: 10_000 })
  await input.fill('turn 2')
  await send.click()
  await expect(chat.getByText('Second reply.', { exact: true })).toBeVisible({ timeout: 10_000 })
  await page.waitForTimeout(1000)

  const firstRow = page.locator('[data-message-id="reply-1"]')
  await leaveBottom()
  await page.evaluate(() => {
    document.querySelector<HTMLElement>('[data-keyboard-scroll]')!.scrollTop = 0
  })
  await expect(firstRow).toHaveCount(0)

  // Every frame the row is mounted: how much of its reply shows, and its height.
  await page.evaluate(() => {
    const frames: string[] = []
    ;(window as unknown as { __frames: string[] }).__frames = frames
    const sample = () => {
      const row = document.querySelector<HTMLElement>('[data-message-id="reply-1"]')
      const content = row?.querySelector('.markdown-content')
      if (row && content)
        frames.push(`${content.textContent?.trim().length}/${Math.round(row.offsetHeight)}`)
      requestAnimationFrame(sample)
    }
    requestAnimationFrame(sample)
  })
  await page.getByRole('button', { name: '回到底部' }).click()
  await expect(firstRow).toHaveCount(1)
  await page.waitForTimeout(1200)
  const frames = await page.evaluate(() => (window as unknown as { __frames: string[] }).__frames)
  expect(frames.length).toBeGreaterThan(0)
  // Before: the first frame showed waiting dots, and the bubble grew back into its reply.
  expect(new Set(frames)).toEqual(new Set([frames.at(-1)]))
  expect(await windowErrors()).toEqual([])
}

test('shows a reply streamed earlier as finished when it mounts again', async ({ page }) => {
  await remountStreamedReply(page, async () => {
    await page.locator('[data-keyboard-scroll]').hover()
    await page.mouse.wheel(0, -600)
  })
})

test.describe('on an iPhone', () => {
  test.use(iPhone)
  // No wheel in mobile WebKit: the jump to the top leaves the bottom by itself.
  test('shows a reply streamed earlier as finished when it mounts again', async ({ page }) => {
    await remountStreamedReply(page, async () => {})
  })
})

// A new bubble arriving while the list is pinned or finishing a spacer hand-over must
// keep all preceding history bubbles mounted above it, never stranded behind a giant gap.
const keepsPrecedingBubblesAcrossNewBubble = async (
  page: Page,
  scrollUpPartway: () => Promise<void>
) => {
  const windowErrors = await recordWindowErrors(page)
  const { installAgentApi } = await import('./fixtures/agent-api')
  await installAgentApi(page)
  const history: NativeMessageRow[] = Array.from({ length: 100 }, (_, i) =>
    i % 2
      ? nativeAssistantRow(
          'tree-a',
          1000 + i,
          Array.from({ length: i === 99 ? 18 : 12 }, (_, k) => `Paragraph ${k} of answer ${i}`).join(
            '\n\n'
          ),
          {
            parentNo: 1000 + i - 1,
            model: 'model-a',
            mode: 'agent',
            createdAt: '2026-10-11T00:00:00Z',
          }
        )
      : nativeUserRow('tree-a', 1000 + i, `question ${i}`, {
          parentNo: i === 0 ? 0 : 1000 + i - 1,
          createdAt: '2026-10-11T00:00:00Z',
        })
  )

  await page.route(/\/api\/branches\/tree-a\/messages(?:\?|$)/, (route) => {
    if (route.request().method() === 'POST') {
      return route.fulfill({
        status: 202,
        json: {
          run: 'run-gap',
          exec: 'exec-gap',
          tree: 'tree_tree-a',
          branch: 'tree-a',
          queued: false,
        },
      })
    }
    return route.fulfill({ json: branchMessages('tree-a', 'tree_tree-a', history) })
  })

  await page.addInitScript(() => {
    const origFetch = window.fetch.bind(window)
    window.fetch = async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/branches/tree-a/events') && url.includes('run=run-gap')) {
        const enc = new TextEncoder()
        const stream = new ReadableStream({
          start(controller) {
            ;(window as unknown as { __ssePush: (e: unknown) => void }).__ssePush = (e) => {
              controller.enqueue(enc.encode(`data: ${JSON.stringify(e)}\n\n`))
            }
            controller.enqueue(
              enc.encode(
                `data: ${JSON.stringify({ type: 'RUN_STARTED', threadId: 'tree_tree-a', sessionId: 'tree-a', runId: 'run-gap' })}\n\n`
              )
            )
          },
        })
        return new Response(stream, {
          status: 200,
          headers: { 'content-type': 'text/event-stream' },
        })
      }
      return origFetch(input, init)
    }
  })

  await page.goto('/chat/c/tree-a')
  const scroller = page.locator('[data-keyboard-scroll]')
  await scroller.waitFor()
  await page.waitForTimeout(500)

  // Hydrating with a tall (18-paragraph) bottom message must still keep the preceding turn mounted.
  const onOpen = await page.evaluate(() => {
    const el = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
    return [...el.querySelectorAll<HTMLElement>('[data-message-id]')].map((r) =>
      Number(r.dataset.index)
    )
  })
  expect(onOpen).toContain(98)
  expect(onOpen).toContain(99)

  await scrollUpPartway()
  await page.getByRole('textbox', { name: '消息', exact: true }).fill('new user turn')
  await page.getByRole('button', { name: '回到底部' }).click()
  await page.waitForFunction(() => {
    const s = document.querySelector<HTMLElement>('[data-keyboard-scroll]')
    return !!s && s.scrollHeight - s.clientHeight - s.scrollTop <= 2
  })
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))
  await page.getByRole('button', { name: '发送消息' }).click()
  await page.locator('[data-message-id][data-index="100"]').waitFor()

  const sampleFrames = (durationMs: number, expectedLatest: number) =>
    page.evaluate(
      async ({ ms, latest }) => {
        const s = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
        const readVisible = () => {
          const vRect = s.getBoundingClientRect()
          return [...s.querySelectorAll<HTMLElement>('[data-message-id]')]
            .filter((r) => {
              const rect = r.getBoundingClientRect()
              return rect.bottom > vRect.top + 4 && rect.top < vRect.bottom - 4
            })
            .map((r) => Number(r.dataset.index))
        }
        const framesMissingPreceding: number[][] = []
        const start = performance.now()
        while (performance.now() - start < ms) {
          const visible = readVisible()
          if (visible.includes(latest) && !visible.includes(latest - 1)) {
            framesMissingPreceding.push(visible)
          }
          await new Promise((r) => requestAnimationFrame(r))
        }
        return {
          visibleIndexes: readVisible(),
          mountedCount: s.querySelectorAll('[data-message-id]').length,
          framesMissingPreceding,
        }
      },
      { ms: durationMs, latest: expectedLatest }
    )

  const afterUserSend = await sampleFrames(320, 100)
  expect(afterUserSend.framesMissingPreceding).toEqual([])
  expect(afterUserSend.visibleIndexes).toContain(100)
  expect(afterUserSend.visibleIndexes).toContain(99)
  expect(afterUserSend.mountedCount).toBeGreaterThan(2)

  await page.evaluate(() => {
    const push = (window as unknown as { __ssePush: (e: unknown) => void }).__ssePush
    push({ type: 'TEXT_MESSAGE_START', messageId: 'a-gap-1', role: 'assistant' })
    push({
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'a-gap-1',
      delta: Array.from({ length: 6 }, (_, i) => `Assistant line ${i + 1}`).join('\n\n'),
    })
    push({ type: 'TEXT_MESSAGE_END', messageId: 'a-gap-1' })
    push({ type: 'TEXT_MESSAGE_START', messageId: 'a-gap-2', role: 'assistant' })
    push({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'a-gap-2', delta: 'Latest bubble at bottom' })
    push({ type: 'TEXT_MESSAGE_END', messageId: 'a-gap-2' })
  })
  await page.locator('[data-message-id][data-index="102"]').waitFor()

  const afterAssistantBurst = await sampleFrames(450, 102)
  expect(afterAssistantBurst.framesMissingPreceding).toEqual([])
  expect(afterAssistantBurst.visibleIndexes).toContain(102)
  expect(afterAssistantBurst.visibleIndexes).toContain(101)
  expect(afterAssistantBurst.mountedCount).toBeGreaterThan(3)
  expect(await windowErrors()).toEqual([])
}

test('keeps preceding bubbles mounted when a new bubble arrives at the bottom', async ({
  page,
}) => {
  await keepsPrecedingBubblesAcrossNewBubble(page, async () => {
    await page.locator('[data-keyboard-scroll]').hover()
    for (let i = 0; i < 16; i++) {
      await page.mouse.wheel(0, -600)
      await page.waitForTimeout(16)
    }
  })
})

test.describe('on an iPhone', () => {
  test.use(iPhone)
  test('keeps preceding bubbles mounted when a new bubble arrives at the bottom', async ({
    page,
  }) => {
    await keepsPrecedingBubblesAcrossNewBubble(page, async () => {
      await page.evaluate(async () => {
        const scroller = document.querySelector<HTMLElement>('[data-keyboard-scroll]')!
        for (let i = 0; i < 8; i++) {
          scroller.scrollTop = Math.max(0, scroller.scrollTop - 800)
          await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))
        }
      })
    })
  })
})
