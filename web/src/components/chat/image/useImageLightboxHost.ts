import { computed, nextTick, ref, toValue, watch } from 'vue'
import { injectSessionImageRefresh } from '@/features/chat/composables/imageRefreshContext'
import { lazyComponent } from '@/shared/lib/lazyComponent'
import { provideImageLightbox, type ImageLightboxRequest } from './imageLightboxContext'

const clamp = (index: number, length: number) => Math.max(0, Math.min(index, length - 1))

export function useImageLightboxHost() {
  const state = ref<ImageLightboxRequest | null>(null)
  const lightbox = lazyComponent(() => import('./ImageLightbox.vue'))
  const refresh = injectSessionImageRefresh()
  let generation = 0
  const close = () => {
    generation++
    state.value = null
  }
  // A late import must not open an old image on another path.
  watch(() => refresh?.branchOf(undefined), close)

  const open = async (request: ImageLightboxRequest) => {
    const length = toValue(request.items).length
    if (!length) return
    const opened = ++generation
    if (!lightbox.component.value) {
      // Mount closed so the first opening plays the same transition as later ones.
      await lightbox.load()
      await nextTick()
    }
    if (opened === generation) state.value = { ...request, index: clamp(request.index, length) }
  }
  provideImageLightbox({ open })

  const setIndex = (index: number) => {
    if (state.value) state.value.index = index
  }
  const lightboxBindings = computed(() => {
    const request = state.value
    const items = request ? [...toValue(request.items)] : []
    return {
      ...request,
      open: items.length > 0,
      items,
      index: clamp(request?.index ?? 0, items.length),
      source: request?.source ?? ('assistant' as const),
      imageGen: toValue(request?.imageGen),
      onClose: close,
      'onUpdate:index': setIndex,
    }
  })

  return { lightbox: lightbox.component, lightboxBindings, open }
}
