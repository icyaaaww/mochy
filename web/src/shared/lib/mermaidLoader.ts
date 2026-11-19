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
 * once the module arrives, and `render` simply awaits it.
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
      return instance.render(...args)
    },
    preload,
  }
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
