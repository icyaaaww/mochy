import MarkdownIt from 'markdown-it'
import { describe, expect, it } from 'vitest'
import { createFenceCachePlugin } from './fenceCachePlugin'

// md-editor's shape: a highlight option that may switch from plain escaping to
// highlight.js mid-life, and source lines rendered as data-line attributes.
function markdown(withCache: boolean) {
  const hljs = { loaded: false, calls: 0 }
  const md: MarkdownIt = new MarkdownIt({
    html: true,
    highlight: (code: string, lang: string): string => {
      hljs.calls++
      const body = MarkdownIt().utils.escapeHtml(code)
      return hljs.loaded ? `<pre><code class="hljs-${lang || 'auto'}">${body}</code></pre>` : ''
    },
  })
  md.core.ruler.push('line-number', (state) => {
    for (const token of state.tokens) if (token.map) token.attrSet('data-line', `${token.map[0]}`)
    return true
  })
  if (withCache) {
    const { plugin, options } = createFenceCachePlugin()
    md.use(plugin, options)
  }
  return { md, hljs }
}

const DOC = [
  'intro',
  '```ts\nconst a = 1\n```',
  '```\nplain output\n```',
  '```mermaid\ngraph TD\n```',
  '```echarts\n{}\n```',
  '```js [demo:first]\n1\n```',
  'tail',
].join('\n\n')

// Every prefix of the document, as a stream renders it.
const prefixes = (doc: string, step = 7) =>
  Array.from({ length: Math.ceil(doc.length / step) }, (_, i) => doc.slice(0, (i + 1) * step))

describe('fence cache', () => {
  it('renders every streamed prefix exactly as without the cache', () => {
    const plain = markdown(false)
    const cached = markdown(true)
    for (const text of prefixes(DOC)) expect(cached.md.render(text)).toBe(plain.md.render(text))
  })

  it('renders identically when text above shifts fences to other lines', () => {
    const plain = markdown(false)
    const cached = markdown(true)
    for (const text of [DOC, `new line\n\n${DOC}`, DOC, `a\n\nb\n\n${DOC}`])
      expect(cached.md.render(text)).toBe(plain.md.render(text))
  })

  it('renders identically across highlight.js arriving mid-stream', () => {
    const plain = markdown(false)
    const cached = markdown(true)
    const texts = prefixes(DOC)
    texts.forEach((text, i) => {
      const loaded = i >= texts.length / 2
      plain.hljs.loaded = cached.hljs.loaded = loaded
      expect(cached.md.render(text)).toBe(plain.md.render(text))
    })
    expect(cached.md.render(DOC)).toContain('hljs-ts')
  })

  it('highlights a closed fence once while later text streams in', () => {
    const { md, hljs } = markdown(true)
    hljs.loaded = true
    const doc = '```ts\nconst a = 1\n```\n\n```\nplain output\n```'
    md.render(doc)
    const calls = hljs.calls
    for (const extra of ['x', 'xy', 'xyz']) md.render(`${doc}\n\n${extra}`)
    // Per render only the highlighter probe runs; neither closed fence is re-highlighted.
    expect(hljs.calls - calls).toBe(3)
  })

  it('leaves the highlighter alone for a message without code fences', () => {
    const { md, hljs } = markdown(true)
    hljs.loaded = true
    for (const text of ['plain text', '- a list\n- of items', '| a | b |\n| - | - |\n| 1 | 2 |'])
      md.render(text)
    expect(hljs.calls).toBe(0)
  })

  it('consults the highlighter once per render for a message with code fences', () => {
    const { md, hljs } = markdown(true)
    hljs.loaded = true
    md.render('```ts\na\n```\n\n```go\nb\n```\n\n```py\nc\n```')
    // probe once + three fresh fences
    expect(hljs.calls).toBe(4)
  })

  it('keeps only what the last render used', () => {
    const { md, hljs } = markdown(true)
    hljs.loaded = true
    md.render('```ts\nold\n```')
    md.render('```ts\nnew\n```')
    const calls = hljs.calls
    md.render('```ts\nold\n```')
    // probe + a fresh highlight: the dropped entry was not kept.
    expect(hljs.calls - calls).toBe(2)
  })
})
