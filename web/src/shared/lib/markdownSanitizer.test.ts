import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { MdPreview, config } from 'md-editor-v3'
import {
  createStreamingSanitizer,
  sanitizeMarkdownDom,
  sanitizeMarkdownHtml,
} from './markdownSanitizer'

const parse = (html: string) => {
  const root = document.createElement('div')
  root.innerHTML = html
  return root
}

describe('markdown sanitizer: untrusted HTML', () => {
  it.each([
    ['script tags', '<p>a</p><script>alert(1)</script>', 'script'],
    ['inline style sheets', '<style>body{display:none}</style><p>a</p>', 'style'],
    ['forms', '<form action="https://evil.test"><input name="q"></form>', 'form'],
    ['iframes', '<iframe src="https://evil.test"></iframe>', 'iframe'],
    ['objects', '<object data="x.swf"></object>', 'object'],
  ])('removes %s', (_, html, tag) => {
    expect(parse(sanitizeMarkdownHtml(html)).querySelector(tag)).toBeNull()
  })

  it('strips event handlers but keeps the element and its safe attributes', () => {
    const root = parse(
      sanitizeMarkdownHtml('<img src="https://x.test/a.png" alt="a" onerror="alert(1)">')
    )
    const img = root.querySelector('img')
    expect(img?.getAttribute('src')).toBe('https://x.test/a.png')
    expect(img?.getAttribute('alt')).toBe('a')
    expect(img?.hasAttribute('onerror')).toBe(false)
  })

  it('drops script URLs and keeps ordinary links', () => {
    const root = parse(
      sanitizeMarkdownHtml('<a href="javascript:alert(1)">x</a><a href="https://ok.test/">y</a>')
    )
    const [bad, good] = root.querySelectorAll('a')
    expect(bad?.hasAttribute('href')).toBe(false)
    expect(good?.getAttribute('href')).toBe('https://ok.test/')
  })

  it('drops inline handlers on labels unless they are md-editor code-tab handlers', () => {
    const tab =
      "this.getRootNode().querySelectorAll('.md-editor-codetab-preview-v-0-0-0').forEach(e => e.click())"
    const root = parse(
      sanitizeMarkdownHtml(
        `<label for="a" onclick="${tab}">js</label><label onclick="alert(1)">x</label>` +
          `<span onclick="${tab}">s</span>`
      )
    )
    const [codeTab, injected] = root.querySelectorAll('label')
    expect(codeTab?.getAttribute('onclick')).toBe(tab)
    expect(injected?.hasAttribute('onclick')).toBe(false)
    expect(root.querySelector('span')?.hasAttribute('onclick')).toBe(false)
  })

  it('returns empty output for empty input', () => {
    expect(sanitizeMarkdownHtml('')).toBe('')
  })
})

describe('markdown sanitizer: rendered Markdown survives', () => {
  it('keeps headings, lists, tables, highlighted code and data attributes intact', () => {
    const html = [
      '<h2 id="intro" data-line="0">Intro</h2>',
      '<ul><li><input type="checkbox" checked disabled> done</li></ul>',
      '<table><thead><tr><th>a</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>',
      '<div class="md-editor-code" open><pre><code class="language-ts">',
      '<span class="hljs-keyword">const</span> x = 1</code></pre></div>',
      '<p class="md-editor-mermaid" data-closed="true" data-line="9">graph TD; A--&gt;B</p>',
    ].join('')
    expect(sanitizeMarkdownHtml(html)).toBe(parse(html).innerHTML)
  })

  it('keeps KaTeX layout styles and MathML', () => {
    const html =
      '<span class="katex"><span class="katex-mathml"><math xmlns="http://www.w3.org/1998/Math/MathML">' +
      '<mi>x</mi></math></span><span class="katex-html" aria-hidden="true">' +
      '<span class="strut" style="height:0.43em;"></span></span></span>'
    expect(sanitizeMarkdownHtml(html)).toBe(html)
  })
})

describe('markdown sanitizer: echarts fences', () => {
  const chart = (body: string, closed = 'true') =>
    `<div class="md-editor-echarts" data-closed="${closed}" style="width: 100%;">${body}</div>`
  const chartOf = (html: string) => sanitizeMarkdownDom(html).querySelector('div')

  it('normalizes a JSON5 option object to plain JSON for md-editor to draw', () => {
    const el = chartOf(chart("{ xAxis: { type: 'category' }, series: [{ data: [1, 2], }] }"))
    expect(JSON.parse(el?.textContent ?? '')).toEqual({
      xAxis: { type: 'category' },
      series: [{ data: [1, 2] }],
    })
    expect(el?.hasAttribute('data-processed')).toBe(false)
  })

  it.each([
    ['code', '(() => { window.pwned = 1; return {} })()'],
    ['a function option', '{ formatter: function () { return 1 } }'],
    ['a non-object', '42'],
    ['empty text', ''],
  ])('marks %s as processed so md-editor never evaluates it', (_, body) => {
    const el = chartOf(chart(body.replace(/</g, '&lt;')))
    expect(el?.hasAttribute('data-processed')).toBe(true)
    expect(el?.textContent).toBe(body)
  })

  it('leaves a still-streaming fence for md-editor to skip until it closes', () => {
    const el = chartOf(chart('{ xAxis:', 'false'))
    expect(el?.textContent).toBe('{ xAxis:')
    expect(el?.hasAttribute('data-processed')).toBe(false)
  })
})

describe('streaming sanitizer', () => {
  const chunks = [
    '<h2>T</h2>\n<p>a</p>\n',
    '<h2>T</h2>\n<p>ab <img src="x" onerror="alert(1)"></p>\n',
    '<h2>T</h2>\n<p>ab <img src="x" onerror="alert(1)"></p>\n<script>alert(1)</script><p>c</p>',
    '<h2>T</h2>\n<p>ab</p>\n<div class="md-editor-echarts" data-closed="true">1+1</div>\n<p>c</p>',
  ] as const
  const textOf = (node: Node) => node.textContent ?? ''
  const joined = (blocks: { html: string }[]) => blocks.map((block) => block.html).join('')

  it('produces exactly what a whole-document sanitize would, chunk after chunk', () => {
    const sanitize = createStreamingSanitizer(textOf)
    for (const html of chunks) expect(joined(sanitize(html))).toBe(sanitizeMarkdownHtml(html))
  })

  it('sanitizes a dangerous block that arrives in a later chunk', () => {
    const sanitize = createStreamingSanitizer(textOf)
    sanitize(chunks[0])
    const body = parse(joined(sanitize(chunks[2])))
    expect(body.querySelector('script')).toBeNull()
    expect(body.querySelector('img')?.hasAttribute('onerror')).toBe(false)
  })

  it('reuses unchanged blocks without letting caller edits leak into the next render', () => {
    const sanitize = createStreamingSanitizer(textOf)
    const [heading] = sanitize(chunks[0])
    try {
      Object.assign(heading ?? {}, { html: '<h2>edited</h2>', text: 'edited' })
    } catch {
      // A shared block refuses the edit.
    }
    const [again] = sanitize(chunks[0])
    expect(again).toEqual({ html: '<h2>T</h2>', text: 'T' })
  })

  it("reads each block's text once, from its sanitized copy", () => {
    const seen: string[] = []
    const sanitize = createStreamingSanitizer((node) => {
      seen.push((node as HTMLElement).innerHTML)
      return textOf(node)
    })
    sanitize(chunks[0])
    sanitize(chunks[1])
    // Repeated and unchanged blocks are reused; only the grown paragraph is read again.
    expect(seen).toEqual(['<h2>T</h2>', '\n', '<p>a</p>', '<p>ab <img src="x"></p>'])
  })

  it('handles repeated identical blocks and empty input', () => {
    const sanitize = createStreamingSanitizer(textOf)
    expect(joined(sanitize('<p>x</p><p>x</p>'))).toBe('<p>x</p><p>x</p>')
    expect(sanitize('')).toEqual([])
  })
})

describe('MdPreview with the sanitizer', () => {
  let wrapper: VueWrapper | null = null
  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    delete (window as { pwned?: number }).pwned
  })
  const render = async (modelValue: string) => {
    wrapper = mount(MdPreview, {
      props: { id: 'sanitize-test', modelValue, sanitize: sanitizeMarkdownHtml },
      attachTo: document.body,
    })
    await flushPromises()
    return wrapper.element as HTMLElement
  }

  it('renders raw HTML in model output inert', async () => {
    const root = await render(
      'hi <img src="x" onerror="window.pwned=1"> <a href="javascript:window.pwned=1">x</a>\n\n<script>window.pwned=1</script>'
    )
    expect(root.querySelector('script')).toBeNull()
    expect(root.querySelector('img')?.hasAttribute('onerror')).toBe(false)
    expect(root.querySelector('a')?.hasAttribute('href')).toBe(false)
    expect((window as { pwned?: number }).pwned).toBeUndefined()
  })

  it('never runs code from an echarts fence and still draws a JSON option', async () => {
    const init = vi.fn(() => ({ setOption: vi.fn(), resize: vi.fn(), dispose: vi.fn() }))
    config({ editorExtensions: { echarts: { instance: { init } } } })
    // jsdom gaps (see mdEditorProxies.test.ts): no innerText, and `#root div…` selectors
    // are matched inside the root's subtree only.
    const innerText = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'innerText')
    const querySelectorAll = Element.prototype.querySelectorAll
    Object.defineProperty(HTMLElement.prototype, 'innerText', {
      configurable: true,
      get(this: HTMLElement) {
        return this.textContent ?? ''
      },
    })
    Element.prototype.querySelectorAll = function (this: Element, selector: string) {
      const self = this.id ? `#${this.id} ` : null
      return querySelectorAll.call(
        this,
        self && selector.startsWith(self) ? `:scope ${selector.slice(self.length)}` : selector
      )
    } as Element['querySelectorAll']
    try {
      const root = await render(
        '```echarts\n(() => { window.pwned = 1; return {} })()\n```\n\n```echarts\n{ series: [] }\n```'
      )
      expect(root.querySelectorAll('.md-editor-echarts')).toHaveLength(2)
      await vi.waitFor(() => expect(init).toHaveBeenCalledTimes(1))
      expect((window as { pwned?: number }).pwned).toBeUndefined()
    } finally {
      Element.prototype.querySelectorAll = querySelectorAll
      if (innerText) Object.defineProperty(HTMLElement.prototype, 'innerText', innerText)
      else delete (HTMLElement.prototype as { innerText?: string }).innerText
    }
  })

  it('keeps md-editor code tabs switchable', async () => {
    const root = await render('```js [demo:first]\n1\n```\n```ts [demo:second]\n2\n```')
    const labels = root.querySelectorAll('label')
    expect(labels).toHaveLength(2)
    labels.forEach((label) => expect(label.getAttribute('onclick')).toMatch(/^this\.getRootNode/))
  })
})
