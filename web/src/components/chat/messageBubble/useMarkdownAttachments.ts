import { computed, readonly, ref, watch, type Ref } from 'vue'
import type { Message } from '@/features/chat/types'
import type { SanitizeOptions } from '@/shared/lib/markdownSanitizer'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import { parseImageItem } from '@/features/chat/mappers/displayMetadata'
import { injectSessionImageRefresh } from '@/features/chat/composables/imageRefreshContext'
import { injectBranchAttachments } from '../image/branchAttachments'
import { useImageSources } from '../image/useImageSources'
import { messageMarkdownImages, type MarkdownSegmentImage } from './markdownImageSegments'

// References a reply names in a burst (a stream writing several) are asked for together.
export const RESOLVE_DEBOUNCE_MS = 120

export function useMarkdownAttachments(options: { markdown: Ref<string>; message: Ref<Message> }) {
  const split = computed(() => messageMarkdownImages(options.message.value, options.markdown.value))
  const segments = computed(() => split.value.segments)
  const branch = injectBranchAttachments()
  const host = injectSessionImageRefresh()
  const conversationId = () => options.message.value.conversationId
  const onPage = (ref: string) => {
    const own = options.message.value.resolvedAttachments?.[ref]
    return own ? parseImageItem({ ...own, ref }) : branch.value.get(ref)
  }
  const preview = (ref: string) => host?.preview(conversationId(), ref)
  const missing = computed(() => {
    if (!host?.branchOf(conversationId())) return []
    const refs = new Set(split.value.textRefs)
    for (const part of segments.value)
      if (part.kind === 'images') for (const image of part.images) refs.add(image.ref)
    return [...refs].filter((ref) => !onPage(ref) && !preview(ref))
  })
  watch(
    missing,
    (refs, _, cleanup) => {
      if (!refs.length) return
      const timer = setTimeout(() => {
        void host?.resolveAttachments(conversationId(), missing.value).catch((error) => {
          console.warn('[chat] resolving attachment references failed', error)
        })
      }, RESOLVE_DEBOUNCE_MS)
      cleanup(() => clearTimeout(timer))
    },
    { immediate: true }
  )

  // Leave a pile out until the first lookup settles. An absent result is retryable.
  function original(ref: string): MessageImageItem | undefined {
    const shown = onPage(ref)
    if (shown) return shown
    const entry = preview(ref)
    if (entry?.item) return entry.item
    if (!host?.branchOf(conversationId()) || (entry && (!entry.pending || entry.sources.size))) {
      return { src: '', ref }
    }
  }
  const sources = useImageSources(conversationId, () =>
    split.value.textRefs.flatMap((ref) => original(ref) ?? [])
  )
  const picture = (ref: string) => {
    const item = original(ref)
    return item && sources.display(item)
  }
  const imagesOf = (images: readonly MarkdownSegmentImage[]): MessageImageItem[] =>
    images.flatMap(({ ref, alt }) => {
      const item = picture(ref)
      return item ? [alt ? { ...item, alt } : item] : []
    })

  // Inline images live inside md-editor's sanitized HTML. Ignore unrelated markup
  // and events from an old rendering of the same attachment.
  const onTextImageEvent = (event: Event) => {
    const img = event.target
    if (!(img instanceof HTMLImageElement)) return
    const ref = img.dataset.attachmentRef
    if (!ref || !split.value.textRefs.includes(ref)) return
    const item = picture(ref)
    if (!item?.src || item.src !== img.getAttribute('src')) return
    if (event.type === 'load') sources.onLoad(item)
    else sources.onError(item)
  }
  const failedTextImages = computed(() =>
    sources.items.value.filter((item) => sources.unavailable(item) && !sources.refreshing(item))
  )
  const retryTextImages = () => failedTextImages.value.forEach((item) => void sources.retry(item))
  // Match the pile: withhold a broken source until retry. Restoring even the
  // same inline bytes then changes md-editor's key and creates a new image.
  const textVersion = computed(() =>
    sources.items.value
      .map((item) => (sources.unavailable(item) ? '' : `${item.src}:${sources.revision(item)}`))
      .join('\n')
  )
  const sanitize: SanitizeOptions = {
    resolveAttachmentSrc(ref) {
      const item = picture(ref)
      if (!item || sources.unavailable(item)) return
      return sources.proxyFor(item) ? { objectUrl: item.src } : item.src
    },
  }

  // Pictures requested during a stream can still arrive after it ends.
  const streaming = () => options.message.value.status === 'streaming'
  const live = ref(streaming())
  watch(streaming, (on) => {
    if (on) live.value = true
  })
  return {
    segments,
    imagesOf,
    sanitize,
    textVersion,
    live: readonly(live),
    onTextImageEvent,
    failedTextImages,
    retryTextImages,
  }
}
