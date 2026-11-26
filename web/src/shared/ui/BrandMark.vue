<script setup lang="ts">
/* eslint-disable vue/no-v-html -- the markup is one of the bundled brand files, never data from a request */
import { computed, useId } from 'vue'

/**
 * A brand's mark: its SVG file (imported ?raw), and the tokens it is painted with when it is not
 * on the shared paper. The file's root carries both framings: viewBox for a channel tile,
 * data-avatar-viewbox for a circle, each fitted to leave the ink clear of that shape's edge.
 */
export interface BrandArt {
  svg: string
  /** The brand's own ground (a color token); without one the mark sits on --brand-paper. */
  ground?: string
  /** What a single-color mark draws in (its currentColor); defaults to --brand-mono-fg. */
  ink?: string
}

const props = defineProps<{
  art: BrandArt
  /** tile: a channel's rounded square; avatar: a model's or an Agent's circle. */
  context: 'tile' | 'avatar'
}>()

// Gradient ids are page-global: two marks of one brand would draw each other's gradient, so
// every instance prefixes its ids and the references to them.
const uid = useId()
const parsed = computed(() => {
  const [, root = '', inner = ''] = /<svg\b([^>]*)>([\s\S]*)<\/svg>/.exec(props.art.svg) ?? []
  const attr = (name: string) => new RegExp(`\\s${name}="([^"]*)"`).exec(root)?.[1]
  return {
    viewBox: props.context === 'tile' ? attr('viewBox') : attr('data-avatar-viewbox'),
    inner: inner.replace(/(\sid="|url\(#|\shref="#)/g, `$1${uid}-`),
  }
})

// Every mark sits on paper (white in light, charcoal in dark) unless its brand ships on its own
// ground. Only a channel tile on paper keeps an edge, and the token draws it in light only; a
// circle never has one.
const paint = computed(() => {
  const { ground, ink } = props.art
  const tile = props.context === 'tile'
  return {
    backgroundColor: ground ?? (tile ? 'var(--brand-paper-tile)' : 'var(--brand-paper-im)'),
    color: ink ?? 'var(--brand-mono-fg)',
    boxShadow: tile && !ground ? 'var(--brand-paper-edge)' : undefined,
  }
})
</script>

<template>
  <svg
    class="brand-mark"
    :viewBox="parsed.viewBox"
    :style="paint"
    aria-hidden="true"
    v-html="parsed.inner"
  />
</template>

<style scoped>
/* Fills the box its owner sizes and shapes, and takes the owner's corners. */
.brand-mark {
  display: block;
  width: 100%;
  height: 100%;
  border-radius: inherit;
}
</style>
