import { computed, nextTick, ref } from 'vue'
import { lazyComponent } from '@/shared/lib/lazyComponent'
import {
  provideImageLightbox,
  type ImageLightboxRequest,
  type ImageLightboxSource,
} from './imageLightboxContext'
import type { ImageGenMeta, MessageImageItem } from '@/shared/models/imageCapabilities'

const resolveItems = (items: ImageLightboxRequest['items']): MessageImageItem[] =>
  typeof items === 'function' ? [...items()] : [...items]

const resolveImageGen = (imageGen: ImageLightboxRequest['imageGen']): ImageGenMeta | undefined =>
  typeof imageGen === 'function' ? imageGen() : imageGen

export function useImageLightboxHost() {
  const state = ref<ImageLightboxRequest | null>(null)
  // The lightbox loads on its first opening, not with the app.
  const lightbox = lazyComponent(() => import('./ImageLightbox.vue'))

  const open = (request: ImageLightboxRequest) => {
    const current = resolveItems(request.items)
    if (!current.length) return
    const next = { ...request, index: Math.max(0, Math.min(request.index, current.length - 1)) }
    if (lightbox.component.value) {
      state.value = next
      return
    }
    // It mounts closed and opens a tick later, so the first opening fades in like the rest.
    // A chunk that fails to load reaches the stale-build recovery through vite:preloadError.
    void lightbox.load().then(async () => {
      await nextTick()
      state.value = next
    })
  }

  const close = () => {
    state.value = null
  }

  const setIndex = (index: number) => {
    if (!state.value) return
    state.value = { ...state.value, index }
  }

  provideImageLightbox({ open })

  // The lightbox's props and listeners, bound in one v-bind.
  const lightboxBindings = computed<{
    open: boolean
    items: MessageImageItem[]
    index: number
    source: ImageLightboxSource
    conversationId?: string | null
    imageGen?: ImageGenMeta
    label?: string
    onClose: () => void
    'onUpdate:index': (index: number) => void
  }>(() => {
    const listeners = { onClose: close, 'onUpdate:index': setIndex }
    if (!state.value) {
      return {
        open: false,
        items: [],
        index: 0,
        source: 'assistant',
        ...listeners,
      }
    }
    const items = resolveItems(state.value.items)
    const index = items.length ? Math.max(0, Math.min(state.value.index, items.length - 1)) : 0
    return {
      open: items.length > 0,
      items,
      index,
      source: state.value.source,
      conversationId: state.value.conversationId,
      imageGen: resolveImageGen(state.value.imageGen),
      label: state.value.label,
      ...listeners,
    }
  })

  return { lightbox: lightbox.component, lightboxBindings, open }
}
