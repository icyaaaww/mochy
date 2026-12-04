import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// A backdrop-filter, filter, opacity < 1, mask or clip-path on an ancestor makes it
// the popover's backdrop root: the popover's blur then sees only what that ancestor
// painted. Composer popovers float over the messages, so their nearest backdrop root
// must still contain the message list, or the messages show through unblurred. The
// popover must also keep its own blur: a pane that turns its glass off must not pass
// that on to the popovers opened inside it.
async function blursTheMessages(page: Page) {
  return page.evaluate(() => {
    const popover = document.querySelector<HTMLElement>('.chat-input-integrated .workspace-popover')
    if (!popover) return 'no popover'
    if (getComputedStyle(popover).backdropFilter === 'none') return 'popover has no blur'
    let el = popover.parentElement
    while (el && el !== document.documentElement) {
      const cs = getComputedStyle(el)
      const root =
        cs.backdropFilter !== 'none' ||
        cs.filter !== 'none' ||
        Number(cs.opacity) < 1 ||
        cs.maskImage !== 'none' ||
        cs.clipPath !== 'none' ||
        cs.mixBlendMode !== 'normal'
      if (root) {
        return el.contains(document.querySelector('.chat-scroll-fade'))
          ? 'ok'
          : `backdrop root ${el.className} excludes the messages`
      }
      el = el.parentElement
    }
    return 'ok'
  })
}

const viewports = [
  { name: 'desktop', width: 1280, height: 720 },
  { name: 'mobile', width: 390, height: 844 },
]
const menus = [
  { name: 'responder', open: (p: Page) => p.getByTestId('responder').click() },
  { name: 'thinking', open: (p: Page) => p.getByTestId('thinking').click() },
]

for (const viewport of viewports) {
  for (const menu of menus) {
    test(`${menu.name} menu blurs the messages behind it (${viewport.name})`, async ({ page }) => {
      await page.setViewportSize(viewport)
      await installAgentApi(page)
      await page.goto('/chat/c/tree-a')
      await expect(page.getByTestId('responder')).toBeEnabled()
      await menu.open(page)
      await expect(page.locator('.chat-input-integrated .workspace-popover')).toBeVisible()
      expect(await blursTheMessages(page)).toBe('ok')
    })
  }
}
