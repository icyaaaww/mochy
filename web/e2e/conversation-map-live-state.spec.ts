import { expect, test, type Page } from './fixtures/cdp'

type RunStatus = 'running' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'

const treeId = 'tree-map-live-e2e'
const sessionId = 'map-live-e2e'

function run(status: RunStatus, runId = 'run-1', finalMessageId = 0) {
  return { run_id: runId, session_id: sessionId, status, final_message_id: finalMessageId }
}

// A retry of the first question, running before its first reply is saved: it has
// no message of its own, only the end of its path.
const retrySession = 'map-live-retry'
const pendingRetry = {
  session_id: retrySession,
  tree_id: treeId,
  title: '实时地图测试',
  last_message: '',
  pinned: false,
  updated_at: '2026-10-21T00:00:02Z',
  running: true,
  has_unread: false,
  unread_runs: [],
  active_run: { run_id: 'run-r', session_id: retrySession, status: 'running', final_message_id: 0 },
  path_end: 1,
}

function branch(status: RunStatus, version: number, finalMessageId = 0, retrying = false) {
  const active = status === 'running' ? run(status, 'run-1', finalMessageId) : undefined
  const latest = status === 'running' ? active : run(status, 'run-1', finalMessageId)
  return {
    version,
    branches: [
      ...(retrying ? [pendingRetry] : []),
      {
        session_id: sessionId,
        tree_id: treeId,
        title: '实时地图测试',
        last_message: status === 'running' ? '正在生成' : status === 'failed' ? '失败' : '完成',
        pinned: false,
        updated_at: '2026-10-21T00:00:00Z',
        running: status === 'running',
        has_unread: false,
        unread_runs: [],
        active_run: active,
        latest_run: latest,
      },
    ],
  }
}

function messages(includeReply: boolean) {
  return {
    messages: [
      {
        id: 1,
        session: sessionId,
        role: 'user',
        content: '实时地图问题',
        created_at: '2026-10-21T00:00:00Z',
      },
      ...(includeReply
        ? [
            {
              id: 2,
              session: sessionId,
              parent_id: 1,
              role: 'assistant',
              content: '实时地图回答',
              model: 'e2e-model',
              created_at: '2026-10-21T00:00:01Z',
            },
          ]
        : []),
    ],
  }
}

async function installScenario(page: Page) {
  const state = {
    status: 'running' as RunStatus,
    version: 1,
    includeReply: false,
    retrying: false,
  }
  await page.route('**/api/v1/**', async (route) => {
    const request = route.request()
    const pathname = new URL(request.url()).pathname
    if (pathname === '/api/v1/sessions/activity/events') {
      const payload = {
        snapshot: true,
        activities: {
          [treeId]: branch(state.status, state.version, state.includeReply ? 2 : 0, state.retrying),
        },
      }
      return route.fulfill({
        contentType: 'text/event-stream',
        body: `event: activity\ndata: ${JSON.stringify(payload)}\n\n`,
      })
    }
    if (
      pathname === `/api/v1/sessions/${treeId}/tree` ||
      pathname === `/api/v1/sessions/${sessionId}/tree`
    )
      return route.fulfill({ json: messages(state.includeReply) })
    if (pathname === `/api/v1/sessions/${sessionId}`)
      return route.fulfill({ json: messages(state.includeReply) })
    if (pathname === `/api/v1/sessions/${sessionId}/events`)
      return route.fulfill({ contentType: 'text/event-stream', body: 'data: [DONE]\n\n' })
    if (pathname === '/api/v1/sessions/activity')
      return route.fulfill({
        json: { activities: { [treeId]: branch(state.status, state.version) } },
      })
    if (pathname.endsWith('/tasks') || pathname.endsWith('/inbox'))
      return route.fulfill({ json: pathname.endsWith('/inbox') ? { items: [] } : { tasks: [] } })
    if (pathname === '/api/v1/sessions/active') return route.fulfill({ json: { runs: [] } })
    if (pathname === '/api/v1/models')
      return route.fulfill({ json: [{ id: 'e2e-model', name: 'E2E Model', context_window: 8192 }] })
    if (pathname === '/api/v1/providers') return route.fulfill({ json: [] })
    if (pathname === '/api/v1/request-formats') return route.fulfill({ json: { formats: [] } })
    if (pathname === '/api/v1/preferences') return route.fulfill({ json: {} })
    if (pathname === '/api/v1/agents')
      return route.fulfill({ json: { agents: [], default_model: 'e2e-model', default_config: {} } })
    if (pathname === '/api/v1/registry/tools') return route.fulfill({ json: { tools: [] } })
    if (pathname === '/api/v1/skills') return route.fulfill({ json: { skills: [] } })
    return route.fulfill({ json: {} })
  })
  return state
}

test.describe('会话地图实时状态', () => {
  test('运行中显示占位节点，完成后平滑收敛到真实节点并保持镜头', async ({ page }) => {
    const state = await installScenario(page)
    await page.goto(`/chat/c/${sessionId}`)
    await expect(page.getByText('实时地图问题')).toBeVisible()

    const mapToggle = page.locator('[data-map-toggle]')
    await expect(mapToggle).toBeEnabled()
    await mapToggle.click()
    await expect(page.locator('.conversation-map')).toBeVisible()
    await expect(page.locator('[data-map-node="live:map-live-e2e:run-1"]')).toBeVisible({
      timeout: 5000,
    })
    // The running reply is written on its card: skeleton lines here, as this
    // client holds no stream for it.
    await expect(
      page.locator('[data-map-node="live:map-live-e2e:run-1"] .map-live-skeleton')
    ).toBeVisible()

    const zoomIn = page.locator('[aria-label="放大地图"]')
    await expect(zoomIn).toBeEnabled({ timeout: 5000 })
    await zoomIn.click()
    await page.waitForTimeout(700)
    const before = await page.locator('.map-grid pattern').getAttribute('patternTransform')

    state.status = 'succeeded'
    state.includeReply = true
    state.version++
    await expect(page.locator(`[data-map-node="${sessionId}-2"]`)).toBeVisible({
      timeout: 5000,
    })
    await expect(page.locator('.map-work-state.succeeded').first()).toContainText('已完成')
    await expect(page.locator('[data-map-node="live:map-live-e2e:run-1"]')).toHaveCount(0)
    const after = await page.locator('.map-grid pattern').getAttribute('patternTransform')
    expect(before).toBe(after)
  })

  test('移动端运行失败显示终态，不把失败节点误报为成功', async ({ page }) => {
    const state = await installScenario(page)
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`/chat/c/${sessionId}`)
    await page.locator('[data-map-toggle]').click()
    await expect(page.locator('.conversation-map')).toBeVisible()
    await expect(page.locator('.map-live-writing').first()).toBeVisible({ timeout: 5000 })

    state.status = 'failed'
    state.version++
    await expect(page.locator('.map-work-state.failed').first()).toContainText('失败', {
      timeout: 5000,
    })
    await expect(page.locator('.map-work-state.succeeded')).toHaveCount(0)
    await expect(page.locator('.conversation-map')).toHaveCSS('overflow', 'hidden')
    // The end state is held briefly, then the next sync lets the placeholder go.
    await expect(page.locator('[data-map-node="live:map-live-e2e:run-1"]')).toHaveCount(0, {
      timeout: 6000,
    })
  })

  test('打开一个早已失败的会话，不凭空出现终态占位', async ({ page }) => {
    const state = await installScenario(page)
    state.status = 'failed'
    await page.goto(`/chat/c/${sessionId}`)
    await page.locator('[data-map-toggle]').click()
    await expect(page.locator('.conversation-map')).toBeVisible()
    await expect(page.locator(`[data-map-node="${sessionId}-1"]`)).toBeVisible()
    // Sample without retrying: a ghost would show for the 3s end-state hold.
    for (let i = 0; i < 4; i++) {
      expect(await page.locator('[data-map-node^="live:"]').count()).toBe(0)
      await page.waitForTimeout(500)
    }
  })

  test('重试分支首条回复落库前，占位挂在它分出来的问题下', async ({ page }) => {
    const state = await installScenario(page)
    state.status = 'succeeded'
    state.includeReply = true
    await page.goto(`/chat/c/${sessionId}`)
    await page.locator('[data-map-toggle]').click()
    await expect(page.locator(`[data-map-node="${sessionId}-2"]`)).toBeVisible()
    state.retrying = true
    state.version++
    const pending = page.locator(`[data-map-node="live:${retrySession}:run-r"]`)
    await expect(pending).toBeVisible({ timeout: 5000 })
    // Its edge grows from the question it retries, beside the original reply.
    const from = async (id: string) => {
      const d = await page.locator(`[data-map-edge-base="${id}"]`).getAttribute('d')
      return d!
        .match(/^M([\d.-]+),([\d.-]+)/)!
        .slice(1)
        .map(Number)
    }
    await page.waitForTimeout(800)
    expect(await from(`live:${retrySession}:run-r`)).toEqual(await from(`${sessionId}-2`))
  })
})
