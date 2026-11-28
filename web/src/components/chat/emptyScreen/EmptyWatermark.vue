<script setup lang="ts">
import { keyboardInsetStyle } from '@/shared/composables/useVisualViewport'
</script>

<template>
  <div
    class="empty-watermark"
    aria-hidden="true"
    data-testid="empty-watermark"
    :style="keyboardInsetStyle"
  >
    <slot />
  </div>
</template>

<style scoped>
/* A faint copy of the mode's icon, tilted, over the right end of an empty conversation's
   composer. It sits outside the scroll area, whose mask would fade it out above the composer:
   the dock paints over its lower edge instead. It is laid out against the pane without the
   keyboard (--keyboard-inset, from useVisualViewport), so it holds still and the keyboard
   covers it while it is up; the scroll viewport clips what hangs past the pane. */
.empty-watermark {
  --composer-height: inherit;
  --mark-size: min(clamp(230px, 50cqi, 340px), calc(0.4 * (100% + var(--keyboard-inset, 0px))));
  position: absolute;
  /* 36px past the composer column's right edge, the column EmptyGreeting measures from on the
     left. Until the column stops widening at 1488px (.chat-dock) it fills the pane, and the
     pane clips the bleed. */
  right: calc(max(0px, (100% - 1488px) / 2) - 36px);
  /* The drawing's lower edge sits about a tenth of the box above the box's own; the box goes
     that much lower, so the drawing goes 40px under the composer's glass. */
  bottom: calc(
    var(--composer-height, 0px) - 40px - var(--mark-size) / 10 - var(--keyboard-inset, 0px)
  );
  height: var(--mark-size);
  aspect-ratio: 1;
  rotate: -12deg;
  color: var(--watermark);
  pointer-events: none;
}
.empty-watermark > :deep(svg) {
  display: block;
  width: 100%;
  height: 100%;
}
/* Scaled this far up, the icon's strokes turn bold; at about 0.45 of their width it stays a
   line drawing. Filled parts stay filled. */
.empty-watermark :deep([stroke]) {
  stroke-width: 0.65;
}
@media (max-width: 767px) {
  .empty-watermark {
    right: -28px;
  }
}
/* Forced colours would paint it at full strength; it is decoration, so it goes. */
@media (forced-colors: active) {
  .empty-watermark {
    display: none;
  }
}
</style>
