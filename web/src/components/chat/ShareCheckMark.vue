<script setup lang="ts">
// The share preview's check: the box closes and the tick draws as it is checked, and
// back. Used by each message row and by the select-all button.
import { CheckSquare } from '@/shared/icons'
import { CHECK_SQUARE_CLOSURE, CHECK_SQUARE_MARK } from '@/shared/icons/checkSquareMarks'

defineProps<{ checked: boolean }>()
</script>

<template>
  <span
    class="chat-share-check-icon"
    :class="checked ? 'chat-share-check-icon--selected' : 'chat-share-check-icon--idle'"
  >
    <CheckSquare class="h-4 w-4">
      <path class="chat-share-check-closure" :d="CHECK_SQUARE_CLOSURE" pathLength="1" />
      <path class="chat-share-check-mark" :d="CHECK_SQUARE_MARK" pathLength="1" />
    </CheckSquare>
  </span>
</template>

<style scoped>
.chat-share-check-icon {
  display: grid;
  place-items: center;
}

.chat-share-check-icon--selected {
  color: hsl(var(--primary));
}

.chat-share-check-mark,
.chat-share-check-closure {
  stroke-dasharray: 1;
  stroke-dashoffset: 1;
  opacity: 0;
}

.chat-share-check-icon--idle .chat-share-check-closure {
  animation: share-check-draw 220ms ease-out both;
}

.chat-share-check-icon--selected .chat-share-check-mark {
  animation: share-check-draw 220ms ease-out both;
}

@keyframes share-check-draw {
  from {
    opacity: 1;
    stroke-dashoffset: 1;
  }
  to {
    opacity: 1;
    stroke-dashoffset: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .chat-share-check-mark,
  .chat-share-check-closure {
    animation: none;
  }

  .chat-share-check-icon--idle .chat-share-check-closure,
  .chat-share-check-icon--selected .chat-share-check-mark {
    opacity: 1;
    stroke-dashoffset: 0;
  }
}
</style>
