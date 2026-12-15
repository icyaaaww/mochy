import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import {
  activitySnapshot,
  branchMessages,
  installConversationApi,
  nativeUserRow,
} from './fixtures/entries'

// Refreshing re-syncs the model catalog; until it lands a blur covers settings, whose
// edits it would overwrite. A conversation does not wait: its model selector shows it.
async function holdCatalogSync(page: Page) {
  let release!: () => void
  const released = new Promise<void>((resolve) => {
    release = resolve
  })
  const snapshot = activitySnapshot({
    id: 'tree-e2e-sync',
    title: 'E2E sync conversation',
    last_message: 'question',
    created_at: '2026-08-04T00:00:00Z',
    updated_at: '2026-08-04T00:00:01Z',
  })
  await installConversationApi(page, snapshot, async (route, pathname, respond) => {
    if (pathname === '/api/models/presets') return route.fulfill({ json: [] })
    if (pathname === '/api/models') {
      await released
      await route.fulfill({ json: [] })
      return
    }
    if (pathname === '/api/branches/tree-e2e-sync/events') {
      await route.fulfill({ status: 404, json: { error: 'run not found' } })
      return
    }
    if (pathname === '/api/branches/tree-e2e-sync/messages')
      return route.fulfill({
        json: branchMessages('tree-e2e-sync', 'tree_tree-e2e-sync', [
          nativeUserRow('tree-e2e-sync', 1, 'question', {
            parentNo: 0,
            createdAt: '2026-08-04T00:00:00Z',
          }),
        ]),
      })
    return respond()
  })
  return release
}

// The overlay must fill the panel the user sees, inside its border, below its header.
const cases = [
  {
    name: 'settings',
    path: '/chat/settings/models',
    surface: '.conversation-sheet .workspace-material > div:last-child > div',
    header: '.conversation-sheet .h-\\[52px\\]',
    mobileSurface: '.conversation-sheet .workspace-material',
  },
]
const viewports = [
  { name: 'desktop', width: 1280, height: 720, immersive: true },
  { name: 'mobile', width: 390, height: 844, immersive: true },
  { name: 'mobile non-immersive', width: 390, height: 844, immersive: false },
]

for (const c of cases) {
  for (const viewport of viewports) {
    test(`sync overlay covers the ${c.name} below its header (${viewport.name})`, async ({
      page,
    }) => {
      await page.setViewportSize(viewport)
      if (!viewport.immersive) {
        await page.addInitScript(() =>
          localStorage.setItem('eino_flow_ui:v1:immersive_chat', 'false')
        )
      }
      const surface = viewport.width < 768 ? (c.mobileSurface ?? c.surface) : c.surface
      const release = await holdCatalogSync(page)
      await page.goto(c.path)
      const overlay = page.getByTestId('store-sync-overlay')
      await expect(overlay).toBeVisible()

      const box = await page.evaluate(
        ({ surface, header }) => {
          const frame = document.querySelector<HTMLElement>(surface)!
          const f = frame.getBoundingClientRect()
          const o = document.querySelector('[data-testid="store-sync-overlay"]')!
          return {
            overlay: o.getBoundingClientRect().toJSON(),
            // The overlay belongs inside the frame's border, where its content is.
            inner: {
              left: f.left + frame.clientLeft,
              right: f.left + frame.clientLeft + frame.clientWidth,
              bottom: f.top + frame.clientTop + frame.clientHeight,
            },
            headerBottom: document.querySelector(header)!.getBoundingClientRect().bottom,
          }
        },
        { surface, header: c.header }
      )
      expect(box.overlay.left).toBeCloseTo(box.inner.left, 0)
      expect(box.overlay.right).toBeCloseTo(box.inner.right, 0)
      expect(box.overlay.bottom).toBeCloseTo(box.inner.bottom, 0)
      expect(box.overlay.top).toBeCloseTo(box.headerBottom, 0)

      release()
      await expect(overlay).toBeHidden()
    })
  }
}

test('model reset is separated from the list by more space than adjacent rows', async ({
  page,
}) => {
  await installAgentApi(page)
  await page.route('**/api/models/presets', (route) => route.fulfill({ json: [] }))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/chat/settings/models')
  const rows = '[data-reorder-list] [data-model-id]'
  await expect(page.locator(rows)).toHaveCount(2)
  const reset = page.getByRole('button', { name: '重置模型列表' })
  await expect(reset).toBeVisible()
  const { groupGap, rowGap } = await reset.evaluate((button, selector) => {
    const rows = document.querySelectorAll(selector)
    const first = rows[0]!.getBoundingClientRect()
    const last = rows[1]!.getBoundingClientRect()
    return {
      groupGap: button.getBoundingClientRect().top - last.bottom,
      rowGap: last.top - first.bottom,
    }
  }, rows)
  expect(groupGap).toBeGreaterThan(Math.max(0, rowGap))
})
