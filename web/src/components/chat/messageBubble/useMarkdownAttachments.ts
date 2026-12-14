import { computed, onScopeDispose, readonly, ref, shallowReactive, watch, type Ref } from 'vue'
import type { Message } from '@/features/chat/types'
import type { ResolvedAttachment } from '@/features/chat/wire'
import type { SanitizeOptions } from '@/shared/lib/markdownSanitizer'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import { imageSrc } from '@/features/chat/mappers/displayMetadata'
import { injectSessionImageRefresh } from '@/features/chat/composables/imageRefreshContext'
import { injectBranchAttachments } from '../image/branchAttachments'
import {
  messageMarkdownImages,
  type MarkdownSegment,
  type MarkdownSegmentImage,
} from './markdownImageSegments'

// References a reply names in a burst (a stream writing several) are asked for together.
export const RESOLVE_DEBOUNCE_MS = 120

const fromResolved = (ref: string, entry: ResolvedAttachment): MessageImageItem => ({
  src: imageSrc(entry),
  mimeType: entry.mime,
  ...(entry.key ? { s3Key: entry.key } : {}),
  ref,
  // A Read copy names the original it was scaled from: the lightbox says it is a preview.
  ...(entry.source_ref ? { sourceRef: entry.source_ref } : {}),
  ...(entry.origin_key ? { originKey: entry.origin_key } : {}),
})

/**
 * The attachment:/ pictures a reply's Markdown shows, split at its top-level ones, and
 * what each reference shows from: the reply's own resolved attachments first (history,
 * checked against the branch by the server), then the branch's images on the page, then
 * the server, asked once in a batch for the rest and again at each refresh.
 */
export function useMarkdownAttachments(options: { markdown: Ref<string>; message: Ref<Message> }) {
  const split = computed(() => messageMarkdownImages(options.message.value, options.markdown.value))
  const branch = injectBranchAttachments()
  const host = injectSessionImageRefresh()
  // What the server said for a reference: its entry, or null when it has none to show.
  const fetched = shallowReactive(new Map<string, ResolvedAttachment | null>())
  const asked = new Set<string>()

  const onPage = (ref: string): MessageImageItem | undefined => {
    const own = options.message.value.resolvedAttachments?.[ref]
    return own ? fromResolved(ref, own) : branch.value.get(ref)
  }
  const known = (ref: string): MessageImageItem | undefined => {
    const shown = onPage(ref)
    if (shown) return shown
    const got = fetched.get(ref)
    return got ? fromResolved(ref, got) : undefined
  }

  const refs = computed(() => {
    const all = new Set(split.value.textRefs)
    for (const segment of split.value.segments)
      if (segment.kind === 'images') for (const image of segment.images) all.add(image.ref)
    return [...all]
  })
  const missing = computed(() => refs.value.filter((ref) => !known(ref) && !asked.has(ref)))

  let timer: ReturnType<typeof setTimeout> | undefined
  const ask = async (batch: readonly string[]) => {
    if (!host || !batch.length) return
    batch.forEach((ref) => asked.add(ref))
    try {
      const resolved = await host.resolveAttachments(options.message.value.conversationId, batch)
      for (const ref of batch) fetched.set(ref, resolved[ref] ?? null)
    } catch (error) {
      // Shown as unavailable until a refresh asks again.
      console.warn('[chat] resolving attachment references failed', error)
      for (const ref of batch) fetched.set(ref, null)
    }
  }
  watch(
    missing,
    (refs) => {
      clearTimeout(timer)
      if (refs.length) timer = setTimeout(() => void ask(missing.value), RESOLVE_DEBOUNCE_MS)
    },
    { immediate: true }
  )
  onScopeDispose(() => clearTimeout(timer))
  // What only the server answered for is asked again: it failed, or its link may have
  // expired. A history reload brings the rest, and while a stream runs it is not read.
  watch(
    () => host?.refreshes.value,
    () => void ask(refs.value.filter((ref) => fetched.has(ref) && !onPage(ref)))
  )

  // A reply the reader watched being made shows its piles as they arrive, those resolved
  // after its stream ended too: they open as the stream's own pictures do.
  const streaming = () => options.message.value.status === 'streaming'
  const live = ref(streaming())
  watch(streaming, (on) => {
    if (on) live.value = true
  })

  // Nothing will come for it: no server to ask, or the server had none.
  const settled = (ref: string) => !host || fetched.has(ref)

  /** A pile's pictures: shown, unavailable (no source), or left out while still asked. */
  const imagesOf = (images: readonly MarkdownSegmentImage[]): MessageImageItem[] =>
    images.flatMap(({ ref, alt }) => {
      const item = known(ref)
      if (item) return [alt ? { ...item, alt } : item]
      return settled(ref) ? [{ src: '', ref, ...(alt ? { alt } : {}) }] : []
    })

  /** Where a picture inside the text shows from, while it is known. */
  const resolveAttachmentSrc = (ref: string) => known(ref)?.src || undefined

  // Pictures inside the text are drawn by the Markdown renderer, which has to render again
  // when what they show from changes: it is keyed by this.
  const textVersion = computed(() =>
    split.value.textRefs.map((ref) => resolveAttachmentSrc(ref) ?? '').join('\n')
  )

  const segments = computed<MarkdownSegment[]>(() => split.value.segments)
  /** The sanitizer's options for the text: where its inner pictures show from. */
  const sanitize: SanitizeOptions = { resolveAttachmentSrc }
  return { segments, imagesOf, sanitize, textVersion, live: readonly(live) }
}
