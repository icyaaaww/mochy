/**
 * Integration: the lazy mermaid/echarts stand-ins driven by the real md-editor-v3 MdPreview,
 * not by our own assumptions of how md-editor calls them. Guards against an md-editor
 * upgrade changing the instance contract (initialize/render, init/setOption/resize/dispose)
 * or falling back to its CDN injection when an instance is present.
 */
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { MdPreview, config } from 'md-editor-v3'
import { createLazyMermaid } from './mermaidLoader'
import { createLazyECharts, type EChartsChart, type EChartsLib } from './echartsLoader'

const ECHARTS_OPTION = { xAxis: { type: 'category' }, series: [{ type: 'bar', data: [1, 2] }] }
// md-editor caches rendered SVG per diagram source at module level, so each test gets its own.
let diagramSeq = 0
let MERMAID_SRC = ''
let DOC = ''
beforeEach(() => {
  MERMAID_SRC = `graph TD; A${++diagramSeq}-->B`
  DOC = [
    '```mermaid',
    MERMAID_SRC,
    '```',
    '',
    '```echarts',
    JSON.stringify(ECHARTS_OPTION),
    '```',
  ].join('\n')
})

function fakeMermaid() {
  return {
    initialize: vi.fn(),
    render: vi.fn(async (id: string) => ({ svg: `<svg id="${id}" data-fake="mermaid"></svg>` })),
  }
}

function fakeECharts() {
  const charts: Array<EChartsChart & { el: HTMLElement; theme?: string }> = []
  const lib: EChartsLib = {
    init: vi.fn((el: HTMLElement, theme?: string) => {
      const chart = { el, theme, setOption: vi.fn(), resize: vi.fn(), dispose: vi.fn() }
      charts.push(chart)
      return chart
    }),
  }
  return { lib, charts }
}

// Two jsdom gaps md-editor trips over, shimmed for this file only:
// - innerText (diagram source) is unimplemented and returns undefined;
// - root.querySelectorAll('#rootId div…') misses matches because jsdom scopes the whole
//   selector to the element's subtree (browsers match against the document).
const innerTextDescriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'innerText')
const nativeQuerySelectorAll = Element.prototype.querySelectorAll
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'innerText', {
    configurable: true,
    get(this: HTMLElement) {
      return this.textContent ?? ''
    },
  })
  Element.prototype.querySelectorAll = function (this: Element, selector: string) {
    const selfPrefix = this.id ? `#${this.id} ` : null
    return selfPrefix && selector.startsWith(selfPrefix)
      ? nativeQuerySelectorAll.call(this, `:scope ${selector.slice(selfPrefix.length)}`)
      : nativeQuerySelectorAll.call(this, selector)
  } as Element['querySelectorAll']
})
afterAll(() => {
  Element.prototype.querySelectorAll = nativeQuerySelectorAll
  if (innerTextDescriptor) {
    Object.defineProperty(HTMLElement.prototype, 'innerText', innerTextDescriptor)
  } else {
    delete (HTMLElement.prototype as { innerText?: string }).innerText
  }
})

let wrapper: VueWrapper | null = null
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  document.head.querySelectorAll('script').forEach((s) => s.remove())
})

function setup(opts: {
  mermaidLoad?: () => Promise<unknown>
  echartsLoad?: () => Promise<EChartsLib>
}) {
  const mermaid = createLazyMermaid(opts.mermaidLoad as never)
  mermaid.initialize({ startOnLoad: false, theme: 'default' })
  const echarts = createLazyECharts(opts.echartsLoad)
  config({ editorExtensions: { mermaid: { instance: mermaid }, echarts: { instance: echarts } } })
  return { mermaid, echarts }
}

async function mountPreview(props: Record<string, unknown> = {}) {
  wrapper = mount(MdPreview, {
    props: { id: 'proxy-test', modelValue: DOC, theme: 'light', ...props },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

const cdnScripts = () =>
  Array.from(document.querySelectorAll('script')).filter((s) =>
    /mermaid|echarts/.test(s.src + s.id)
  )

describe('md-editor with lazy mermaid/echarts stand-ins', () => {
  it('never injects the CDN scripts md-editor uses when no instance is configured', async () => {
    const m = fakeMermaid()
    const e = fakeECharts()
    setup({ mermaidLoad: async () => m, echartsLoad: async () => e.lib })
    await mountPreview()
    expect(cdnScripts()).toHaveLength(0)
  })

  it('renders a mermaid diagram through the stand-in once the library arrives', async () => {
    const m = fakeMermaid()
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const load = vi.fn(async () => {
      await gate
      return m
    })
    setup({ mermaidLoad: load })
    const w = await mountPreview()

    // Library still loading: source stays, nothing rendered yet.
    expect(m.render).not.toHaveBeenCalled()
    expect(w.find('[data-fake="mermaid"]').exists()).toBe(false)

    release()
    await vi.waitFor(() => expect(w.find('[data-fake="mermaid"]').exists()).toBe(true))
    expect(load).toHaveBeenCalledTimes(1)
    expect(m.render).toHaveBeenCalledWith(expect.any(String), MERMAID_SRC, expect.any(HTMLElement))
    // With an instance present at setup md-editor does not initialize on mount (only on a
    // theme change), so the boot config is the only one replayed onto the real library.
    const themes = m.initialize.mock.calls.map(([cfg]) => (cfg as { theme: string }).theme)
    expect(themes).toEqual(['default'])
  })

  it('leaves no render scratch element on the body while a diagram streams in', async () => {
    const m = fakeMermaid()
    setup({ mermaidLoad: async () => m })
    const body = () => document.body.childElementCount
    // Unclosed fence: md-editor skips the diagram on every frame.
    const w = await mountPreview({ modelValue: '```mermaid\ngraph TD\n' })
    const mounted = body()
    for (let i = 0; i < 10; i++) {
      await w.setProps({ modelValue: `\`\`\`mermaid\ngraph TD\n${'  A-->B\n'.repeat(i + 1)}` })
      await flushPromises()
    }
    expect(body()).toBe(mounted)
    // Closed fence rendered once, then served from md-editor's cache on later frames.
    await w.setProps({ modelValue: DOC })
    await vi.waitFor(() => expect(w.find('[data-fake="mermaid"]').exists()).toBe(true))
    for (let i = 0; i < 5; i++) {
      await w.setProps({ modelValue: `${DOC}\n\n${'more '.repeat(i + 1)}` })
      await flushPromises()
    }
    expect(body()).toBe(mounted)
  })

  it('re-initializes the real mermaid with the dark theme on theme switch', async () => {
    const m = fakeMermaid()
    setup({ mermaidLoad: async () => m })
    const w = await mountPreview()
    await vi.waitFor(() => expect(m.render).toHaveBeenCalled())

    await w.setProps({ theme: 'dark' })
    await flushPromises()
    const last = m.initialize.mock.calls.at(-1)?.[0] as { theme: string }
    expect(last.theme).toBe('dark')
  })

  it('keeps the source visible when the mermaid chunk fails, and recovers on the next render', async () => {
    const m = fakeMermaid()
    const load = vi
      .fn<() => Promise<unknown>>()
      .mockRejectedValueOnce(new Error('chunk 404'))
      .mockResolvedValue(m)
    setup({ mermaidLoad: load })
    const w = await mountPreview()

    // MdPreview swallows render errors (only MdEditor wires onError): the fenced source stays.
    await vi.waitFor(() => expect(load).toHaveBeenCalledTimes(1))
    await flushPromises()
    expect(m.render).not.toHaveBeenCalled()
    expect(w.find('[data-fake="mermaid"]').exists()).toBe(false)
    expect(w.text()).toContain(MERMAID_SRC.slice('graph TD; '.length))

    // Any later render (new message content, stream tick) retries the load.
    await w.setProps({ modelValue: `${DOC}\n\nmore` })
    await vi.waitFor(() => expect(w.find('[data-fake="mermaid"]').exists()).toBe(true))
    expect(load).toHaveBeenCalledTimes(2)
  })

  it('draws an echarts chart through the stand-in and disposes it on unmount', async () => {
    const e = fakeECharts()
    const load = vi.fn(async () => e.lib)
    setup({ mermaidLoad: async () => fakeMermaid(), echartsLoad: load })
    const w = await mountPreview()

    await vi.waitFor(() => expect(e.charts).toHaveLength(1))
    const [chart] = e.charts
    expect(chart?.el.classList.contains('md-editor-echarts')).toBe(true)
    expect(chart?.theme).toBe('light')
    expect(chart?.setOption).toHaveBeenCalledWith(expect.objectContaining(ECHARTS_OPTION))

    w.unmount()
    wrapper = null
    expect(chart?.dispose).toHaveBeenCalled()
  })

  it('does not load echarts at all for content without a chart', async () => {
    const load = vi.fn(async () => fakeECharts().lib)
    setup({ mermaidLoad: async () => fakeMermaid(), echartsLoad: load })
    await mountPreview({ modelValue: '# plain\n\nno charts here' })
    expect(load).not.toHaveBeenCalled()
  })

  it('redraws the chart with the new theme on theme switch without leaking the old one', async () => {
    const e = fakeECharts()
    setup({ mermaidLoad: async () => fakeMermaid(), echartsLoad: async () => e.lib })
    const w = await mountPreview()
    await vi.waitFor(() => expect(e.charts).toHaveLength(1))

    await w.setProps({ theme: 'dark' })
    await vi.waitFor(() => expect(e.charts).toHaveLength(2))
    expect(e.charts[0]?.dispose).toHaveBeenCalled()
    expect(e.charts[1]?.theme).toBe('dark')
    expect(e.charts[1]?.dispose).not.toHaveBeenCalled()
  })

  it('switching theme while echarts is still loading draws only the current chart', async () => {
    const e = fakeECharts()
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const load = vi.fn(async () => {
      await gate
      return e.lib
    })
    setup({ mermaidLoad: async () => fakeMermaid(), echartsLoad: load })
    const w = await mountPreview()
    const lightChart = (w.element as HTMLElement).querySelector('.md-editor-echarts')
    expect(lightChart).not.toBeNull()
    await w.setProps({ theme: 'dark' })
    // md-editor swaps the chart element on its async re-render; release only after that, or
    // the light element is still attached and legitimately gets a (later disposed) chart.
    await vi.waitFor(() => expect(lightChart?.isConnected).toBe(false))

    release()
    await vi.waitFor(() => expect(e.charts.length).toBeGreaterThan(0))
    await flushPromises()
    expect(load).toHaveBeenCalledTimes(1)
    expect(e.charts).toHaveLength(1)
    expect(e.charts[0]?.theme).toBe('dark')
    expect(e.charts[0]?.el.isConnected).toBe(true)
  })

  it('survives an echarts CDN failure and retries on the next chart', async () => {
    const e = fakeECharts()
    const load = vi
      .fn<() => Promise<EChartsLib>>()
      .mockRejectedValueOnce(new Error('cdn blocked'))
      .mockResolvedValue(e.lib)
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    setup({ mermaidLoad: async () => fakeMermaid(), echartsLoad: load })
    const w = await mountPreview()
    await vi.waitFor(() => expect(consoleError).toHaveBeenCalled())
    expect(e.charts).toHaveLength(0)

    await w.setProps({ theme: 'dark' })
    await vi.waitFor(() => expect(e.charts).toHaveLength(1))
    expect(load).toHaveBeenCalledTimes(2)
    consoleError.mockRestore()
  })
})
