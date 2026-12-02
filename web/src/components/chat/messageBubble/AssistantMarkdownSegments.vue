<script setup lang="ts">
import { computed } from 'vue'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import type { MarkdownSegment, MarkdownSegmentImage } from './markdownImageSegments'

/**
 * The rest of a reply that splits at its pictures, after the bubble holding its tools and
 * its first text: text bubbles and bare picture piles, in the reply's order, all of the
 * one message. The bubble draws each part through the slots, so the parts take its
 * surfaces and styles: a text part as a text bubble, a pile as its pictures.
 */
const props = defineProps<{
  segments: readonly MarkdownSegment[]
  /** A pile's pictures as they can show now; one with none yet is not drawn. */
  imagesOf: (images: readonly MarkdownSegmentImage[]) => MessageImageItem[]
}>()

defineSlots<{
  /** `last`: the reply's last text, where its stream types and its caret stands. */
  text(props: { markdown: string; partKey: string; last: boolean }): unknown
  images(props: { items: MessageImageItem[] }): unknown
}>()

const parts = computed(() => {
  const last = props.segments.findLastIndex((segment) => segment.kind === 'text')
  return props.segments.map((segment, index) =>
    segment.kind === 'text'
      ? { ...segment, last: index === last }
      : { ...segment, items: props.imagesOf(segment.images) }
  )
})
</script>

<template>
  <template v-for="part in parts" :key="part.key">
    <slot
      v-if="part.kind === 'text'"
      name="text"
      :markdown="part.markdown"
      :part-key="part.key"
      :last="part.last"
    />
    <slot v-else-if="part.items.length" name="images" :items="part.items" />
  </template>
</template>
