<template>
  <Transition name="tool-preview"><slot /></Transition>
</template>

<style>
.tool-preview-enter-active,
.tool-preview-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-fade-duration) var(--motion-fade);
}
.tool-preview-leave-active {
  pointer-events: none;
}
.tool-preview-enter-from,
.tool-preview-leave-to {
  opacity: 0;
  transform: translateY(3px);
}
@media (prefers-reduced-motion: reduce) {
  .tool-preview-enter-active,
  .tool-preview-leave-active {
    transition: none;
  }
}
</style>
