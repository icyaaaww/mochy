import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// highlight.js and KaTeX come from unpkg; serve stand-ins so the test runs offline.
// The stand-in hljs marks keywords, and its stylesheet colours them per sheet.
const HLJS = `window.hljs = {
  getLanguage: () => true,
  highlight: (code) => ({ value: code.replace(/\\bconst\\b/g, '<span class="hljs-keyword">const</span>') }),
  highlightAuto: (code) => ({ value: code }),
}`
const KATEX = 'window.katex = { renderToString: (s) => s }'
const SHEET = (color: string) => `.hljs-keyword { color: ${color}; }`

async function stubCdn(page: Page) {
  await page.route('https://unpkg.com/**', (route) => {
    const url = route.request().url()
    if (url.endsWith('highlight.min.js'))
      return route.fulfill({ contentType: 'text/javascript', body: HLJS })
    if (url.endsWith('katex.min.js'))
      return route.fulfill({ contentType: 'text/javascript', body: KATEX })
    if (url.endsWith('github-dark.min.css'))
      return route.fulfill({ contentType: 'text/css', body: SHEET('rgb(255, 123, 114)') })
    if (url.endsWith('github.min.css'))
      return route.fulfill({ contentType: 'text/css', body: SHEET('rgb(215, 58, 73)') })
    return route.fulfill({ contentType: 'text/css', body: '' })
  })
}

const history = [
  { id: 1, role: 'user', content: 'Show code', created_at: '2026-10-19T00:00:00Z' },
  {
    id: 2,
    parent_id: 1,
    role: 'assistant',
    content: 'Here:\n\n```ts\nconst answer = 42\n```',
    model: 'model-a',
    mode: 'agent',
    created_at: '2026-10-19T00:00:01Z',
  },
]

async function openCode(page: Page) {
  await installAgentApi(page)
  await stubCdn(page)
  await page.route('**/api/v1/sessions/code-a', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: { messages: history } })
      : route.fallback()
  )
  await page.route('**/api/v1/sessions/code-a/tree', (route) =>
    route.fulfill({ json: { messages: history.map((m) => ({ ...m, session_id: 'code-a' })) } })
  )
  await page.goto('/chat/c/code-a')
  return page.locator('.md-editor-preview .hljs-keyword').first()
}

const tags = (page: Page) =>
  page.evaluate(() =>
    ['md-editor-hlCss', 'md-editor-hljs', 'md-editor-katexCss', 'md-editor-katex'].map(
      (id) => document.querySelectorAll(`#${id}`).length
    )
  )

for (const scheme of ['light', 'dark'] as const) {
  test(`code keeps md-editor's highlight sheet in ${scheme} mode and after switching`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: scheme })
    const keyword = await openCode(page)
    await expect(keyword).toHaveText('const')
    // md-editor styles preview-theme "default" code with the dark sheet in either theme.
    await expect(keyword).toHaveCSS('color', 'rgb(255, 123, 114)')
    expect(await tags(page)).toEqual([1, 1, 1, 1])

    await page.emulateMedia({ colorScheme: scheme === 'light' ? 'dark' : 'light' })
    await page.waitForTimeout(300)
    await expect(keyword).toHaveCSS('color', 'rgb(255, 123, 114)')
    expect(await tags(page)).toEqual([1, 1, 1, 1])
  })
}
