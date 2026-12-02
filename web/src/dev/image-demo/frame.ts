import '@/assets/styles/index.css'
import type { ServerSnapshot } from './backend'
import { carryOver, takeCarried } from './backend/reload'
import { APP_STORAGE_KEY, isDemoMessage, type FrameToGuide, type GuideToFrame } from './protocol'

// The real chat app (its chat routes, stores and components, unmodified) on the
// simulated backend, driven by the guide page that embeds this frame.
const START = '/chat/c/demo-draw'

const embedded = window.parent !== window
const post = (message: FrameToGuide) => window.parent.postMessage(message, location.origin)

/** What a demo reload carries to the next page load: the server, the route and the tab's session. */
interface Carried {
  server: ServerSnapshot
  route: string
  session: Record<string, string>
}

const entriesOf = (storage: Storage) =>
  Object.fromEntries(
    Array.from({ length: storage.length }, (_, i) => storage.key(i) ?? '').map((key) => [
      key,
      storage.getItem(key) ?? '',
    ])
  )

/** A Storage held in memory from `initial`; `save` receives its values after every change. */
function memoryStorage(
  initial: Record<string, string>,
  save?: (values: Map<string, string>) => void
): Storage {
  const values = new Map(Object.entries(initial))
  return {
    get length() {
      return values.size
    },
    clear: () => {
      values.clear()
      save?.(values)
    },
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => {
      values.delete(key)
      save?.(values)
    },
    setItem: (key, value) => {
      values.set(key, String(value))
      save?.(values)
    },
  }
}

async function boot() {
  // The dev app on this origin keeps its state in the same localStorage keys this app
  // writes (its cold start reopens the last conversation from them), so this app's copy
  // lives under one demo key instead. It is read once, at load: demo frames in other
  // tabs save the same key and must not change this one's preferences while it runs.
  const persisted = window.localStorage
  const saved = JSON.parse(persisted.getItem(APP_STORAGE_KEY) ?? '{}') as Record<string, string>
  const save = (values: Map<string, string>) =>
    persisted.setItem(APP_STORAGE_KEY, JSON.stringify(Object.fromEntries(values)))
  Object.defineProperty(window, 'localStorage', { value: memoryStorage(saved, save) })
  // The app keeps per-tab recovery state (queued turns, settled inbox items, followed
  // runs) in sessionStorage for the server it talked to. A browser reload starts a new
  // simulated server, so the frame starts without any; a demo reload keeps the server,
  // and with it the tab's session, as a reload against a real server does.
  const carried = await takeCarried<Carried>().catch((error: unknown) => {
    console.warn('[image-demo] reload state lost', error)
    return undefined
  })
  Object.defineProperty(window, 'sessionStorage', { value: memoryStorage(carried?.session ?? {}) })
  // The backend goes under the transport before any module that may send a request loads.
  const [{ setTransport }, { createDemoBackend }] = await Promise.all([
    import('@/shared/api/transport'),
    import('./backend'),
  ])
  const backend = await createDemoBackend({
    onWrite: (write) => post({ type: 'demo:request', ...write }),
    onFault: (fault) => post({ type: 'demo:fault', fault }),
    carried: carried?.server,
  })
  setTransport(backend.transport)
  // These cache what the last page load's server said. A load that starts from the seeds
  // drops them; after a demo reload they still describe this server, so they stay.
  const { removeAppStorage } = await import('@/shared/lib/storage/appStorage')
  if (!carried)
    for (const key of [
      'conversationList',
      'lastConversationId',
      'lastConversationMessages',
    ] as const)
      removeAppStorage(key)

  const [
    { createApp, h },
    { createPinia },
    { createRouter, createMemoryHistory, RouterView },
    { config },
    { chatRoutes },
    { usePreferenceStore },
    { useApiConfigStore },
    { useCapabilitiesStore },
    { loadHostUi },
    { installExternalLinks },
    { initVisualViewportFix },
    { registerMachineMountHooks },
    { createMachineMountHooks },
    { createLazyMermaid },
    { createLazyECharts },
    { createFenceCachePlugin },
    { startPreferencesSync },
  ] = await Promise.all([
    import('vue'),
    import('pinia'),
    import('vue-router'),
    import('md-editor-v3'),
    import('@/router/chatRoutes'),
    import('@/shared/stores/preferenceStore'),
    import('@/shared/stores/apiConfigStore'),
    import('@/shared/stores/capabilitiesStore'),
    import('@/shared/services/hostUi'),
    import('@/shared/services/externalLinks'),
    import('@/shared/composables/useVisualViewport'),
    import('@/features/chat/composables/machineMountHooks'),
    import('@/features/machines/stores/machineStore'),
    import('@/shared/lib/mermaidLoader'),
    import('@/shared/lib/echartsLoader'),
    import('@/shared/lib/fenceCachePlugin'),
    import('@/features/experience/preferencesSync'),
  ])

  // The markdown setup main.ts does.
  const mermaid = createLazyMermaid()
  mermaid.initialize({ startOnLoad: false, theme: 'default' })
  config({
    editorExtensions: {
      mermaid: { instance: mermaid },
      echarts: { instance: createLazyECharts() },
    },
    markdownItPlugins: (plugins) => [...plugins, createFenceCachePlugin()],
  })

  const app = createApp({ render: () => h(RouterView) })
  const pinia = createPinia()
  useApiConfigStore(pinia)
  const preferences = usePreferenceStore(pinia)
  preferences.initTheme()
  app.use(pinia)
  registerMachineMountHooks(createMachineMountHooks())
  void loadHostUi()
  void useCapabilitiesStore(pinia).load()
  installExternalLinks(document, () => preferences.openLinksInNewTab)

  // The main app's chat routes, in memory: the guide owns the address bar.
  const router = createRouter({ history: createMemoryHistory(), routes: chatRoutes })
  router.afterEach((to) => post({ type: 'demo:route', path: to.fullPath }))
  await router.push(carried?.route ?? START)
  app.use(router)
  app.mount('#app')
  initVisualViewportFix()
  await router.isReady()
  startPreferencesSync()

  const reload = async () => {
    await carryOver({
      server: backend.snapshot(),
      route: router.currentRoute.value.fullPath,
      session: entriesOf(window.sessionStorage),
    } satisfies Carried)
    location.reload()
  }

  // demo:fault travels both ways under one name: alone in a tab this window is its own
  // parent, and would hear its own reports as commands.
  window.addEventListener('message', (event: MessageEvent<unknown>) => {
    if (!embedded || event.source !== window.parent || event.origin !== location.origin) return
    if (!isDemoMessage(event.data)) return
    const message = event.data as GuideToFrame
    if (message.type === 'demo:open')
      router.push(message.path).catch((error: unknown) => console.warn('[image-demo] open', error))
    else if (message.type === 'demo:fault') backend.setFault(message.fault)
    else if (message.type === 'demo:theme') preferences.setTheme(message.dark ? 'dark' : 'light')
    else if (message.type === 'demo:reload')
      reload().catch((error: unknown) => console.error('[image-demo] reload', error))
  })
  post({ type: 'demo:ready' })
  post({ type: 'demo:fault', fault: backend.fault() })
}

void boot().catch((error: unknown) => console.error('[image-demo] boot failed', error))
