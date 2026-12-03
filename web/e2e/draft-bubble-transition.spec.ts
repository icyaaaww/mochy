import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

interface FrameSample {
  timeHeight: number
  timeOpacity: number
  timeInlineHeight: string
  timeEntering: boolean
  bubbleTop: number
  bubbleRight: number
  bubbleWidth: number
  bubbleHeight: number
  morphing: boolean
  exitGhost: {
    top: number
    right: number
    width: number
    opacity: number
    pointerEvents: string
    behindBubble: boolean | null
  } | null
}

async function installRoutePreview(page: Page) {
  await page.route(
    (url) => /^\/api\/models\/[^/]+\/route-preview$/.test(url.pathname),
    (route) =>
      route.fulfill({
        json: {
          hops: [
            {
              channel: 'ch-1',
              key: 'ch-1',
              name: 'TestProvider',
              location: { kind: 'server' },
              available: true,
            },
          ],
        },
      })
  )
}

async function openDraftWithDots(
  page: Page,
  text: string,
  options: { holdRun?: boolean } = { holdRun: true }
) {
  const api = await installAgentApi(page)
  // Keep admission pending during the send transition unless the test exercises fast 202 adoption.
  if (options.holdRun !== false) {
    api.runGate = (() => {
      let release!: () => void
      const promise = new Promise<void>((resolve) => {
        release = resolve
      })
      return { promise, release }
    })()
  }
  await installRoutePreview(page)
  await page.goto('/chat')
  const textbox = page.getByRole('textbox', { name: '消息', exact: true })
  await expect(textbox).toBeVisible()
  await textbox.fill(text)

  const hint = page.getByTestId('draft-route-hint')
  await expect(hint).toContainText('将使用 TestProvider')
  // Wait for both the pill pop-in and route text fade-in to settle before measuring.
  await hint.evaluate(async (el) => {
    await Promise.all(
      el
        .getAnimations({ subtree: true })
        .filter((a) => a.effect?.getTiming().iterations !== Infinity)
        .map((a) => a.finished)
    )
  })
  const before = await hint.evaluate((el) => {
    const pill = el.querySelector<HTMLElement>('[data-waiting-indicator="true"]')?.parentElement
    const routeText = el.querySelector<HTMLElement>('p')
    if (!pill || !routeText) throw new Error('draft dots pill or route text not found')
    const p = pill.getBoundingClientRect()
    const t = routeText.getBoundingClientRect()
    return {
      pill: { top: p.top, right: p.right, width: p.width, height: p.height },
      text: { top: t.top, right: t.right, width: t.width, height: t.height },
    }
  })
  return { api, textbox, beforePill: before.pill, beforeText: before.text }
}

async function recordSendFrames(page: Page, textbox: ReturnType<Page['getByRole']>) {
  const recorded = page.evaluate(
    () =>
      new Promise<FrameSample[]>((resolve) => {
        const frames: FrameSample[] = []
        let settled = 0
        const step = () => {
          const bubble = document.querySelector<HTMLElement>('[data-message-surface="user"]')
          const time = document.querySelector<HTMLElement>('[data-time-separator]')
          const timeWrap = time?.parentElement
          const ghost = document.querySelector<HTMLElement>('[data-draft-route-exiting="true"]')
          if (bubble && time && timeWrap) {
            const b = bubble.getBoundingClientRect()
            const w = timeWrap.getBoundingClientRect()
            let exitGhost: FrameSample['exitGhost'] = null
            if (ghost) {
              const g = ghost.getBoundingClientRect()
              const gs = getComputedStyle(ghost)
              const overlapLeft = Math.max(b.left, g.left)
              const overlapRight = Math.min(b.right, g.right)
              const overlapTop = Math.max(b.top, g.top)
              const overlapBottom = Math.min(b.bottom, g.bottom)
              let behindBubble: boolean | null = null
              if (overlapRight > overlapLeft + 2 && overlapBottom > overlapTop + 2) {
                const host = ghost.closest<HTMLElement>('[data-keyboard-content]')
                const isolatedBehind =
                  !!host && getComputedStyle(host).isolation === 'isolate' && Number(gs.zIndex) < 0
                const hit = document.elementsFromPoint(
                  (overlapLeft + overlapRight) / 2,
                  (overlapTop + overlapBottom) / 2
                )
                const bubbleHit = hit.some((el) => el === bubble || bubble.contains(el))
                behindBubble = isolatedBehind && bubbleHit
              }
              exitGhost = {
                top: g.top,
                right: g.right,
                width: g.width,
                opacity: parseFloat(gs.opacity),
                pointerEvents: gs.pointerEvents,
                behindBubble,
              }
            }
            const sample: FrameSample = {
              timeHeight: w.height,
              timeOpacity: parseFloat(getComputedStyle(time).opacity),
              timeInlineHeight: timeWrap.style.height,
              timeEntering: timeWrap.dataset.flowEntering === 'true',
              bubbleTop: b.top,
              bubbleRight: b.right,
              bubbleWidth: b.width,
              bubbleHeight: b.height,
              morphing: bubble.dataset.morphing === 'true',
              exitGhost,
            }
            frames.push(sample)
            if (!sample.timeEntering && !sample.morphing && !sample.exitGhost) settled++
            else settled = 0
            if (settled >= 2 || frames.length >= 60) {
              resolve(frames)
              return
            }
          }
          requestAnimationFrame(step)
        }
        requestAnimationFrame(step)
      })
  )
  await textbox.press('Enter')
  return recorded
}

test('first message opens from the draft dots in place while its time separator smoothly pushes it down and route hint fades behind it', async ({
  page,
}) => {
  const { api, textbox, beforePill, beforeText } = await openDraftWithDots(
    page,
    '你好世界，这是一条测试消息'
  )
  try {
    const frames = await recordSendFrames(page, textbox)
    const first = frames[0]!
    const last = frames.at(-1)!

    // Frame 0: the sent bubble starts at the exact position and shape of the draft dots,
    // with the time separator closed at 0px above it (no 32px teleport).
    expect(Math.abs(first.bubbleTop - beforePill.top)).toBeLessThanOrEqual(0.5)
    expect(Math.abs(first.bubbleRight - beforePill.right)).toBeLessThanOrEqual(0.5)
    expect(Math.abs(first.bubbleWidth - beforePill.width)).toBeLessThanOrEqual(1)
    expect(Math.abs(first.bubbleHeight - beforePill.height)).toBeLessThanOrEqual(1)
    expect(first.timeHeight).toBeLessThanOrEqual(1)

    // Frame 0: the exiting route hint text starts in place at its pre-send coordinates,
    // non-interactive, and fades out while nudging ~6px downward behind the bubble.
    expect(first.exitGhost).not.toBeNull()
    expect(Math.abs(first.exitGhost!.top - beforeText.top)).toBeLessThanOrEqual(1.5)
    expect(Math.abs(first.exitGhost!.right - beforeText.right)).toBeLessThanOrEqual(1)
    expect(first.exitGhost!.pointerEvents).toBe('none')
    expect(first.exitGhost!.opacity).toBeGreaterThan(0.7)

    const ghostFrames = frames
      .map((f) => f.exitGhost)
      .filter((g): g is NonNullable<FrameSample['exitGhost']> => g !== null)
    expect(ghostFrames.length).toBeGreaterThanOrEqual(3)
    const lastGhost = ghostFrames.at(-1)!
    expect(lastGhost.opacity).toBeLessThan(first.exitGhost!.opacity)
    expect(lastGhost.top).toBeGreaterThan(beforeText.top)
    expect(lastGhost.top).toBeLessThanOrEqual(beforeText.top + 6.5)
    for (let i = 1; i < ghostFrames.length; i++) {
      expect(ghostFrames[i]!.top).toBeGreaterThanOrEqual(ghostFrames[i - 1]!.top - 0.5)
      expect(ghostFrames[i]!.opacity).toBeLessThanOrEqual(ghostFrames[i - 1]!.opacity + 0.01)
    }
    const overlapChecks = ghostFrames
      .map((g) => g.behindBubble)
      .filter((v): v is boolean => v !== null)
    expect(overlapChecks.length).toBeGreaterThan(0)
    expect(overlapChecks.every(Boolean)).toBe(true)

    // Mid-flight: the time separator opens smoothly and pushes the bubble down monotonically.
    const opening = frames.filter((f) => f.timeHeight > 1 && f.timeHeight < last.timeHeight - 1)
    expect(opening.length).toBeGreaterThanOrEqual(3)
    for (let i = 1; i < frames.length; i++) {
      expect(frames[i]!.bubbleTop).toBeGreaterThanOrEqual(frames[i - 1]!.bubbleTop - 0.5)
    }

    // Rest: full time separator height, bubble pushed down by that height, exit ghost gone,
    // no leftover inline styles.
    expect(last.timeHeight).toBeGreaterThanOrEqual(24)
    expect(last.timeOpacity).toBe(1)
    expect(last.timeInlineHeight).toBe('')
    expect(last.timeEntering).toBe(false)
    expect(last.morphing).toBe(false)
    expect(last.exitGhost).toBeNull()
    await expect(page.locator('[data-draft-route-exiting="true"]')).toHaveCount(0)
    expect(Math.abs(last.bubbleTop - (beforePill.top + last.timeHeight))).toBeLessThanOrEqual(1)
    expect(last.bubbleWidth).toBeGreaterThan(beforePill.width + 50)
  } finally {
    api.runGate?.release()
  }
})

test('fast 202 draft adoption keeps the route hint exit fade and bubble handoff uninterrupted', async ({
  page,
}) => {
  const { textbox, beforePill, beforeText } = await openDraftWithDots(
    page,
    '你好世界，这是一条快速落库的测试消息',
    { holdRun: false }
  )
  // Delay the POST /trees 202 by ~25ms so adoption happens right in the middle of the 236ms fade,
  // and hold the SSE stream long enough that history reload does not race the 383ms morph.
  let releaseEvents!: () => void
  const eventsGate = new Promise<void>((resolve) => {
    releaseEvents = resolve
  })
  await page.route(
    (url) => url.pathname === '/api/trees',
    async (route) => {
      await new Promise((r) => setTimeout(r, 25))
      await route.fallback()
    }
  )
  await page.route(
    (url) => /^\/api\/branches\/[^/]+\/events$/.test(url.pathname),
    async (route) => {
      await eventsGate
      await route.fallback()
    }
  )
  try {
    const frames = await recordSendFrames(page, textbox)
    const first = frames[0]!
    const last = frames.at(-1)!

    expect(Math.abs(first.bubbleTop - beforePill.top)).toBeLessThanOrEqual(0.5)
    expect(first.timeHeight).toBeLessThanOrEqual(1)

    const ghostFrames = frames
      .map((f) => f.exitGhost)
      .filter((g): g is NonNullable<FrameSample['exitGhost']> => g !== null)
    expect(ghostFrames.length).toBeGreaterThanOrEqual(4)
    expect(ghostFrames[0]!.opacity).toBeGreaterThan(0.7)
    expect(ghostFrames.at(-1)!.opacity).toBeLessThan(0.3)
    expect(ghostFrames.at(-1)!.top).toBeGreaterThan(beforeText.top + 3)
    expect(ghostFrames.at(-1)!.top).toBeLessThanOrEqual(beforeText.top + 6.5)

    expect(last.exitGhost).toBeNull()
    expect(last.timeHeight).toBeGreaterThanOrEqual(24)
    expect(Math.abs(last.bubbleTop - (beforePill.top + last.timeHeight))).toBeLessThanOrEqual(1)
  } finally {
    releaseEvents()
  }
})

test('under reduced motion, the first message, time separator, and route hint settle at once', async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const { api, textbox, beforePill } = await openDraftWithDots(page, '你好世界，这是一条测试消息')
  try {
    const frames = await recordSendFrames(page, textbox)
    const first = frames[0]!
    expect(first.timeHeight).toBeGreaterThanOrEqual(24)
    expect(first.timeOpacity).toBe(1)
    expect(first.timeInlineHeight).toBe('')
    expect(first.timeEntering).toBe(false)
    expect(first.morphing).toBe(false)
    expect(frames.every((f) => f.exitGhost === null)).toBe(true)
    expect(first.bubbleWidth).toBeGreaterThan(beforePill.width + 50)
    expect(Math.abs(first.bubbleTop - (beforePill.top + first.timeHeight))).toBeLessThanOrEqual(1)
  } finally {
    api.runGate?.release()
  }
})

test('loading history renders its time separator statically without replaying the opening', async ({
  page,
}) => {
  await installAgentApi(page)
  await page.goto('/chat')
  await page.getByText('Conversation A').first().click()
  const time = page.locator('[data-time-separator]').first()
  await expect(time).toBeVisible()
  const state = await time.evaluate((el) => {
    const wrap = el.parentElement
    return {
      flowEnter: wrap?.dataset.flowEnter,
      flowEntering: wrap?.dataset.flowEntering,
      inlineHeight: wrap?.style.height ?? '',
      height: wrap?.getBoundingClientRect().height ?? 0,
      opacity: parseFloat(getComputedStyle(el).opacity),
    }
  })
  expect(state.flowEnter).toBe('false')
  expect(state.flowEntering).toBeUndefined()
  expect(state.inlineHeight).toBe('')
  expect(state.height).toBeGreaterThanOrEqual(24)
  expect(state.opacity).toBe(1)
})
