import { expect, test, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'
import { branchMessages, nativeAssistantRow, nativeUserRow, treeMessages } from './fixtures/entries'

// highlight.js and KaTeX come from unpkg; serve stand-ins so the test runs offline.
// The stand-in hljs marks keywords, and its stand-in sheet colours them. A preview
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
const DARK_SHEET_KEYWORD = 'rgb(255, 123, 114)'

async function stubCdn(page: Page) {
  await page.route('https://unpkg.com/**', (route) => {
    const url = route.request().url()
    if (url.endsWith('highlight.min.js'))
      return route.fulfill({ contentType: 'text/javascript', body: HLJS })
    if (url.endsWith('katex.min.js'))
      return route.fulfill({ contentType: 'text/javascript', body: KATEX })
    if (url.endsWith('github-dark.min.css'))
      return route.fulfill({ contentType: 'text/css', body: SHEET(DARK_SHEET_KEYWORD) })
    return route.fulfill({ contentType: 'text/css', body: '' })
  })
}

const history = [
  nativeUserRow('code-a', 1, 'Show code', { parentNo: 0, createdAt: '2026-10-19T00:00:00Z' }),
  nativeAssistantRow('code-a', 2, '', {
    parentNo: 1,
    createdAt: '2026-10-19T00:00:01Z',
    model: 'model-a',
    mode: 'agent',
    parts: [
      { t: 'reasoning', text: 'Weighing it:\n\n```ts\nconst thought = 1\n```' },
      { t: 'text', text: 'Here:\n\n```ts\nconst answer = 42\n```' },
    ],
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

// md-editor loads one highlight sheet for the page, github-dark, in both themes. Light previews
// repaint its classes with the light --code-* tokens; dark previews keep the sheet.
const keywordIn = (page: Page, scheme: 'light' | 'dark') =>
  scheme === 'dark'
    ? Promise.resolve(DARK_SHEET_KEYWORD)
    : page.evaluate(() => {
        const probe = document.body.appendChild(document.createElement('span'))
        probe.style.color = 'var(--code-keyword)'
        const color = getComputedStyle(probe).color
        probe.remove()
        return color
      })

for (const scheme of ['light', 'dark'] as const) {
  test(`code takes the light syntax colours in light mode and the dark sheet in dark, from ${scheme} and after switching`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: scheme })
    const keyword = await openCode(page)
    await expect(keyword).toHaveText('const')
    await expect(keyword).toHaveCSS('color', await keywordIn(page, scheme))
    expect(await tags(page)).toEqual([1, 1, 1, 1])

    const other = scheme === 'light' ? 'dark' : 'light'
    await page.emulateMedia({ colorScheme: other })
    await expect(keyword).toHaveCSS('color', await keywordIn(page, other))
    expect(await tags(page)).toEqual([1, 1, 1, 1])
  })
}

// Every code block in a light preview sits on the fill-1 well, the reply's and a thought's alike;
// a dark preview keeps md-editor's own wells.
test('code blocks sit on the light well in light mode and keep their wells in dark', async ({
  page,
}) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await expect((await openCode(page)).first()).toHaveText('const')
  const wells = () =>
    page.evaluate(() => {
      const probe = document.body.appendChild(document.createElement('span'))
      probe.style.backgroundColor = 'var(--fill-1)'
      const fill = getComputedStyle(probe).backgroundColor
      probe.remove()
      const well = (text: string) => {
        const code = [...document.querySelectorAll('pre code')].find((c) =>
          c.textContent?.includes(text)
        )
        return code ? getComputedStyle(code).backgroundColor : null
      }
      return { fill, reply: well('answer'), thought: well('thought') }
    })
  await expect
    .poll(async () => {
      const w = await wells()
      return [w.reply === w.fill, w.thought === w.fill]
    })
    .toEqual([true, true])

  await page.emulateMedia({ colorScheme: 'dark' })
  // md-editor's own dark well under a thought
  await expect.poll(async () => (await wells()).thought).toBe('rgb(26, 26, 26)')
})
