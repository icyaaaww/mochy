<template>
  <div class="empty-greeting text-ink-2">
    <div class="my-auto">
      <slot>
        <p>还没有消息</p>
        <p class="text-sm">输入第一条消息开始</p>
      </slot>
    </div>
  </div>
</template>

<style scoped>
/* An empty conversation's greeting, over the scroll area. The box runs from just below the
   title bar to a third of the pane's height above the same margin, so its middle is at a third
   of the pane's height; a pane too short for that leaves the block at the box's top. The text
   starts where the composer's does: .chat-dock's inset, plus ChatInput's margin and padding. */
.empty-greeting {
  position: absolute;
  inset: calc(var(--header-clear) + 24px) 0 calc(100% / 3 + var(--header-clear) + 24px);
  display: flex;
  flex-direction: column;
  padding-inline: 32px;
  pointer-events: none;
}
@media (max-width: 480px) {
  .empty-greeting {
    padding-inline: 24px;
  }
}
@media (min-width: 768px) {
  .empty-greeting {
    padding-inline: calc(max(0px, (100% - 1488px) / 2) + 40px);
  }
}
</style>
