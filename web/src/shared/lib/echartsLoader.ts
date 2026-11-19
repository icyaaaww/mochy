/** The slice of the echarts API md-editor-v3 uses in its ```echarts fence renderer. */
export interface EChartsChart {
  setOption: (option: unknown) => void
  resize: () => void
  dispose: () => void
}

export interface EChartsLib {
  init: (el: HTMLElement, theme?: string) => EChartsChart
}

/**
 * Same file md-editor-v3 6.5.x would load by default. We own both values because the proxy below
 * replaces md-editor's loader entirely; the SRI hash was verified against the downloaded file.
 */
export const ECHARTS_CDN = {
  src: 'https://unpkg.com/echarts@6.0.0/dist/echarts.min.js',
  integrity: 'sha384-F07Cpw5v8spSU0H113F33m2NQQ/o6GqPTnTjf45ssG4Q6q58ZwhxBiQtIaqvnSpR',
} as const

// md-editor-v3 declares `window.echarts: any`; narrow it at the boundary.
const globalECharts = () => window.echarts as EChartsLib | undefined

/** Inject the echarts UMD script (with SRI), resolving `window.echarts`. */
export function loadEChartsScript(): Promise<EChartsLib> {
  const existing = globalECharts()
  if (existing) return Promise.resolve(existing)
  return new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.integrity = ECHARTS_CDN.integrity
    script.crossOrigin = 'anonymous'
    script.src = ECHARTS_CDN.src
    script.onload = () => {
      const lib = globalECharts()
      if (lib) resolve(lib)
      else reject(new Error('echarts script loaded without defining window.echarts'))
    }
    script.onerror = () => {
      script.remove()
      reject(new Error(`Failed to load echarts from ${ECHARTS_CDN.src}`))
    }
    document.head.appendChild(script)
  })
}

/**
 * A synchronous stand-in for the echarts instance handed to md-editor-v3.
 *
 * Without an instance md-editor injects echarts (~1.1MB, ~1.4MB heap) from the CDN as soon as
 * ANY preview mounts, i.e. on every cold start that opens a conversation — even though charts
 * are rare. This proxy loads the library only when a chart is actually rendered: `init` returns
 * a chart handle immediately and binds the real chart once the script arrives.
 */
export function createLazyECharts(load: () => Promise<EChartsLib> = loadEChartsScript): EChartsLib {
  let pending: Promise<EChartsLib> | null = null

  const ensureLoaded = () => {
    if (!pending) {
      pending = load().catch((error: unknown) => {
        // Let the next chart retry (e.g. back online) instead of caching the failure.
        pending = null
        throw error
      })
    }
    return pending
  }

  return {
    init(el, theme) {
      let chart: EChartsChart | null = null
      let disposed = false
      const queuedOptions: unknown[] = []

      ensureLoaded()
        .then((lib) => {
          // md-editor disposes charts whose element left the DOM (re-render, theme switch).
          if (disposed || !el.isConnected) return
          chart = lib.init(el, theme)
          for (const option of queuedOptions) chart.setOption(option)
          queuedOptions.length = 0
        })
        .catch((error: unknown) => {
          // Same outcome as md-editor's own CDN failure: the fence source stays visible.
          console.error('[echarts] lazy load failed', error)
        })

      return {
        setOption(option) {
          if (chart) chart.setOption(option)
          else queuedOptions.push(option)
        },
        resize() {
          chart?.resize()
        },
        dispose() {
          disposed = true
          chart?.dispose()
          chart = null
        },
      }
    },
  }
}
