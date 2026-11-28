import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { installStaleBuildRecovery, isChunkLoadError } from '@/shared/lib/staleBuildRecovery'

describe('isChunkLoadError', () => {
  it.each([
    'Failed to fetch dynamically imported module: https://x/assets/a.js', // Chromium
    'Importing a module script failed.', // Safari / iOS
    'error loading dynamically imported module: https://x/assets/a.js', // Firefox
    'Unable to preload CSS for /assets/a.css', // Vite CSS preload
  ])('识别 chunk 加载失败：%s', (msg) => {
    expect(isChunkLoadError(new Error(msg))).toBe(true)
  })

  it('其它错误/非 Error 值不算', () => {
    expect(isChunkLoadError(new Error('Cannot read properties of undefined'))).toBe(false)
    expect(isChunkLoadError('Failed to fetch dynamically imported module')).toBe(false)
    expect(isChunkLoadError(null)).toBe(false)
  })
})

describe('installStaleBuildRecovery', () => {
  const recover = vi.fn(() => true)

  const setup = () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: { render: () => null } },
        {
          path: '/broken',
          component: () => Promise.reject(new Error('Importing a module script failed.')),
        },
        { path: '/buggy', component: () => Promise.reject(new Error('boom')) },
      ],
    })
    installStaleBuildRecovery(router)
    return router
  }

  beforeEach(() => {
    recover.mockClear()
    window.__recoverStaleBuild = recover
  })
  afterEach(() => {
    delete window.__recoverStaleBuild
  })

  it('vite:preloadError 触发恢复', () => {
    setup()
    window.dispatchEvent(new Event('vite:preloadError'))
    expect(recover).toHaveBeenCalledTimes(1)
  })

  it('路由组件 chunk 加载失败触发恢复', async () => {
    const router = setup()
    await router.push('/broken').catch(() => {})
    expect(recover).toHaveBeenCalledTimes(1)
  })

  it('路由组件的普通异常不触发恢复（不掩盖真 bug）', async () => {
    const router = setup()
    await router.push('/buggy').catch(() => {})
    expect(recover).not.toHaveBeenCalled()
  })

  it('内联恢复脚本缺失时静默跳过', async () => {
    delete window.__recoverStaleBuild
    const router = setup()
    expect(() => window.dispatchEvent(new Event('vite:preloadError'))).not.toThrow()
    await router.push('/broken').catch(() => {})
  })
})

// The inline <script id="stale-build-recovery"> in index.html runs before any bundle,
// so it's tested as shipped: extract its source and run it against fake globals.
describe('index.html 内联 stale-build 恢复脚本', () => {
  const html = readFileSync(resolve(__dirname, '../../../index.html'), 'utf-8')
  const source = html.match(/<script id="stale-build-recovery">([\s\S]*?)<\/script>/)?.[1] ?? ''

  it('index.html 中存在该脚本', () => {
    expect(source).toContain('__recoverStaleBuild')
  })

  type Listener = (e: { target: unknown }) => void
  type Probe = (url: string, init: RequestInit) => Promise<{ ok: boolean }>
  const online: Probe = () => Promise.resolve({ ok: true })
  const boot = (opts: { storage?: Storage; sw?: unknown; fetch?: Probe | null } = {}) => {
    const win: { __recoverStaleBuild?: () => boolean } = {}
    const location = { reload: vi.fn() }
    const unregister = vi.fn(() => Promise.resolve(true))
    const navigator = {
      serviceWorker:
        'sw' in opts
          ? opts.sw
          : { getRegistrations: () => Promise.resolve([{ unregister }, { unregister }]) },
    }
    let onError: Listener = () => {}
    const addEventListener = (type: string, fn: Listener, capture: boolean) => {
      if (type === 'error' && capture) onError = fn
    }
    const fetch = vi.fn(opts.fetch === undefined ? online : (opts.fetch ?? undefined))
    new Function(
      'window',
      'location',
      'navigator',
      'sessionStorage',
      'addEventListener',
      'fetch',
      source
    )(
      win,
      location,
      navigator,
      opts.storage ?? sessionStorage,
      addEventListener,
      opts.fetch === null ? undefined : fetch
    )
    return {
      fetch,
      recover: () => win.__recoverStaleBuild!(),
      fail: (target: unknown) => onError({ target }),
      reload: location.reload,
      unregister,
    }
  }
  const settle = () => new Promise((r) => setTimeout(r, 0))

  beforeEach(() => {
    sessionStorage.clear()
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(1_000_000)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('入口 JS 404：第一次直接 reload，不动 SW', async () => {
    const env = boot()
    env.fail({ src: 'https://h/assets/index-OLD.js' })
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
    expect(env.unregister).not.toHaveBeenCalled()
  })

  it('reload 后仍失败（SW 预缓存的 HTML 本身就是旧的）：注销 SW 再 reload', async () => {
    boot().fail({ src: 'https://h/assets/index-OLD.js' })
    await settle()
    vi.setSystemTime(1_002_000)
    const env = boot() // 新页面
    env.fail({ src: 'https://h/assets/index-OLD.js' })
    await settle()
    expect(env.unregister).toHaveBeenCalledTimes(2)
    expect(env.reload).toHaveBeenCalledTimes(1)
  })

  it('窗口内第三次失败放弃，避免源站故障时无限刷新', async () => {
    boot().recover()
    await settle()
    boot().recover()
    await settle()
    const env = boot()
    expect(env.recover()).toBe(false)
    await settle()
    expect(env.reload).not.toHaveBeenCalled()
  })

  it('超出时间窗后重新从第一级开始', async () => {
    boot().recover()
    await settle()
    boot().recover()
    await settle()
    vi.setSystemTime(1_000_000 + 61_000)
    const env = boot()
    expect(env.recover()).toBe(true)
    await settle()
    expect(env.unregister).not.toHaveBeenCalled()
    expect(env.reload).toHaveBeenCalledTimes(1)
  })

  it('同一页面内多路上报（资源 error + preloadError + router.onError）只算一次', async () => {
    const env = boot()
    env.fail({ src: 'https://h/assets/ChatLayout-OLD.js' })
    expect(env.recover()).toBe(true)
    expect(env.recover()).toBe(true)
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
    expect(env.unregister).not.toHaveBeenCalled()
    expect(JSON.parse(sessionStorage.getItem('eino_flow_ui:stale_build_recovery') ?? '{}').n).toBe(
      1
    )
  })

  it('CSS 资源失败同样触发', async () => {
    const env = boot()
    env.fail({ href: 'https://h/assets/index-OLD.css' })
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
  })

  it('标了 data-optional 的构建产物失败不触发（可有可无的资源，如 Windows 中文字体）', async () => {
    const env = boot()
    env.fail({ href: 'https://h/assets/index-NOTO.css', dataset: { optional: '' } })
    await settle()
    expect(env.reload).not.toHaveBeenCalled()
  })

  it('非构建产物（图片、API、外链脚本）失败不触发', async () => {
    const env = boot()
    env.fail({ src: 'https://h/assets/logo.svg' })
    env.fail({ src: 'https://h/api/files/a.js' })
    env.fail({ src: 'https://cdn.example.com/lib.js' })
    env.fail({ src: '' })
    env.fail(null)
    await settle()
    expect(env.reload).not.toHaveBeenCalled()
  })

  it('sessionStorage 不可用时不自动刷新（没有防循环保护）', () => {
    const broken = {
      getItem: () => {
        throw new Error('SecurityError')
      },
    } as unknown as Storage
    const env = boot({ storage: broken })
    expect(env.recover()).toBe(false)
    expect(env.reload).not.toHaveBeenCalled()
  })

  it('第二级但浏览器不支持 SW：直接 reload', async () => {
    boot({ sw: undefined }).recover()
    await settle()
    const env = boot({ sw: undefined })
    env.recover()
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
  })

  it('注销 SW 失败也照样 reload', async () => {
    boot().recover()
    await settle()
    const env = boot({ sw: { getRegistrations: () => Promise.reject(new Error('x')) } })
    env.recover()
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
  })

  it('离线（探测请求失败）：不刷新、不消耗预算，恢复联网后照常从第一级开始', async () => {
    const offline = boot({ fetch: () => Promise.reject(new TypeError('Failed to fetch')) })
    expect(offline.recover()).toBe(true)
    await settle()
    expect(offline.reload).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('eino_flow_ui:stale_build_recovery')).toBeNull()
    // Same page, later failure while online again: not stuck behind the in-flight guard.
    offline.fetch.mockImplementation(online)
    offline.fail({ src: 'https://h/assets/mermaid.core-OLD.js' })
    await settle()
    expect(offline.reload).toHaveBeenCalledTimes(1)
    expect(offline.unregister).not.toHaveBeenCalled()
  })

  it('源站异常（非 2xx）：不刷新，避免把 App 换成网关错误页', async () => {
    const env = boot({ fetch: () => Promise.resolve({ ok: false }) })
    env.recover()
    await settle()
    expect(env.reload).not.toHaveBeenCalled()
    expect(env.unregister).not.toHaveBeenCalled()
  })

  it('探测绕过 HTTP 缓存与 SW 预缓存（HEAD + no-store + 唯一 query）', async () => {
    const env = boot()
    env.recover()
    await settle()
    const [url, init] = env.fetch.mock.calls[0] ?? []
    expect(url).toMatch(/^\/index\.html\?stale-probe=\d+$/)
    expect(init).toEqual({ method: 'HEAD', cache: 'no-store' })
  })

  it('没有 fetch 的环境不探测，按原策略恢复', async () => {
    const env = boot({ fetch: null })
    env.recover()
    await settle()
    expect(env.reload).toHaveBeenCalledTimes(1)
  })
})
