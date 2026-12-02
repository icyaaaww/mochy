import { nextTick, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import { isDemoMessage, type DemoFault, type FrameToGuide, type GuideToFrame } from '../protocol'

export interface LoggedRequest {
  id: number
  at: string
  method: string
  path: string
  body?: unknown
}

const LOG_CAP = 50

/** The guide's side of the demo protocol, bound to the app iframe. */
export function useFrameBridge(frame: Ref<HTMLIFrameElement | null>, onReady: () => void) {
  // Toggling this remounts the iframe: a fresh page and a fresh simulated backend.
  const mounted = ref(true)
  const ready = ref(false)
  const route = ref('')
  const fault = ref<DemoFault>('none')
  const requests = ref<LoggedRequest[]>([])
  let seq = 0

  const send = (message: GuideToFrame) => {
    frame.value?.contentWindow?.postMessage(message, location.origin)
  }

  const receive = (data: FrameToGuide) => {
    if (data.type === 'demo:ready') {
      ready.value = true
      onReady()
    } else if (data.type === 'demo:route') {
      route.value = data.path
    } else if (data.type === 'demo:fault') {
      fault.value = data.fault
    } else if (data.type === 'demo:request') {
      const at = new Date().toLocaleTimeString('zh-CN', { hour12: false })
      const entry = { id: ++seq, at, method: data.method, path: data.path, body: data.body }
      requests.value = [entry, ...requests.value].slice(0, LOG_CAP)
    }
  }

  const onMessage = (event: MessageEvent) => {
    const source = frame.value?.contentWindow
    if (!source || event.source !== source || event.origin !== location.origin) return
    if (isDemoMessage(event.data)) receive(event.data as FrameToGuide)
  }

  /** Remounts the app; `between` runs while no frame exists, so the old page cannot write back. */
  const restart = async (between?: () => void) => {
    mounted.value = false
    ready.value = false
    route.value = ''
    fault.value = 'none'
    await nextTick()
    between?.()
    mounted.value = true
  }

  onMounted(() => window.addEventListener('message', onMessage))
  onBeforeUnmount(() => window.removeEventListener('message', onMessage))

  return {
    mounted,
    ready,
    route,
    fault,
    requests,
    send,
    restart,
    clearRequests: () => (requests.value = []),
  }
}
