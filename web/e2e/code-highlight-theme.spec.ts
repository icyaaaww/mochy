import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import { branchMessages, nativeAssistantRow, nativeUserRow, treeMessages } from './fixtures/entries'

// highlight.js and KaTeX come from unpkg; serve stand-ins so the test runs offline.
// The stand-in hljs marks keywords, and its stylesheet colours them per sheet. A preview
// that rendered before it loaded notices it by a one-line diff fence turning into markup,
// so it marks a diff's added line as highlight.js does.
const HLJS = `window.hljs = {
  getLanguage: () => true,
  highlight: (code) => ({ value: code
    .replace(/\\bconst\\b/g, '<span class="hljs-keyword">const</span>')
    .replace(/^\\+/gm, '<span class="hljs-addition">+</span>') }),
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
  nativeUserRow('code-a', 1, 'Show code', { parentNo: 0, createdAt: '2026-10-19T00:00:00Z' }),
  nativeAssistantRow('code-a', 2, 'Here:\n\n```ts\nconst answer = 42\n```', {
    parentNo: 1,
    createdAt: '2026-10-19T00:00:01Z',
    model: 'model-a',
    mode: 'agent',
  }),
]

async function openCode(page: Page) {
  await installAgentApi(page)
  await stubCdn(page)
  await page.route('**/api/branches/code-a/messages', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: branchMessages('code-a', 'tree_code-a', history) })
      : route.fallback()
  )
  await page.route(/\/api\/trees\/(?:tree_)?code-a\/messages$/, (route) =>
    route.fulfill({ json: treeMessages('tree_code-a', 'code-a', history) })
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
