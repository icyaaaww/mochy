import type { Mermaid } from 'mermaid'

type MermaidConfig = Parameters<Mermaid['initialize']>[0]
type RenderArgs = Parameters<Mermaid['render']>

export interface LazyMermaid {
  initialize: (config: MermaidConfig) => void
  render: (...args: RenderArgs) => ReturnType<Mermaid['render']>
  /** Start fetching the real library without waiting for a diagram. */
  preload: () => Promise<Mermaid>
}

/**
 * A synchronous stand-in for the mermaid instance handed to md-editor-v3.
 *
 * md-editor reads `editorExtensions.mermaid.instance` once at component setup and, if it is
 * missing, injects mermaid from a CDN — that race is what made lazy loading unstable before.
 * This proxy is always present, so md-editor never falls back to the CDN, yet the ~600KB
 * library stays out of the entry chunk: `initialize` calls are recorded and replayed in order
 * once the module arrives, and `render` awaits it, handing each diagram back `atNaturalWidth`.
 */
export function createLazyMermaid(
  load: () => Promise<Mermaid> = () => import('mermaid').then((m) => m.default)
): LazyMermaid {
  const configs: MermaidConfig[] = []
  let real: Mermaid | null = null
  let pending: Promise<Mermaid> | null = null

  const preload = () => {
    if (real) return Promise.resolve(real)
    if (!pending) {
      pending = load().then(
        (instance) => {
          for (const config of configs) instance.initialize(config)
          configs.length = 0
          real = instance
          return instance
        },
        (error: unknown) => {
          // Allow a later render (e.g. back online) to retry instead of caching the failure.
          pending = null
          throw error
        }
      )
    }
    return pending
  }

  return {
    initialize(config) {
      if (real) real.initialize(config)
      else configs.push(config)
    },
    async render(...args) {
      const instance = await preload()
      const result = await instance.render(...args)
      return { ...result, svg: atNaturalWidth(result.svg) }
    },
    preload,
  }
}

/**
 * Mermaid sizes a diagram's root `width="100%"` with a `max-width` of its natural width. A
 * percentage gives the svg no width of its own, so in a bubble that takes its content's width
 * the browser falls back to 300px. Here the natural width becomes the svg's width and
 * `max-width` becomes 100%: the diagram is drawn at its own width, never wider than what holds
 * it. md-editor drops the height, and the viewBox keeps the proportions. Only the root tag is
 * read, since labels inside a diagram carry a `max-width` of their own.
 */
export function atNaturalWidth(svg: string): string {
  const end = svg.indexOf('>') + 1
  const root = svg.slice(0, end)
  const cap = / style="max-width: ([\d.]+)px;"/.exec(root)
  if (!cap) return svg
  const sized = root
    .replace(cap[0], ' style="max-width: 100%;"')
    .replace(' width="100%"', ` width="${cap[1]}"`)
  return sized + svg.slice(end)
}

/**
 * Run `task` once the browser is idle after first paint, so it never competes with boot.
 * iOS Safari has no requestIdleCallback — and it is the platform this exists for — so the
 * fallback waits the full `timeout`, leaving room for the restored conversation to fetch and
 * render first. Nothing waits on this: a diagram rendered earlier triggers the load itself.
 */
export function whenIdle(task: () => void, timeout = 2000): void {
  if (typeof window.requestIdleCallback === 'function') {
    window.requestIdleCallback(() => task(), { timeout })
  } else {
    setTimeout(task, timeout)
  }
}
