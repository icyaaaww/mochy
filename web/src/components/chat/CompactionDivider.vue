<script setup lang="ts">
import CompactSymbol from './CompactSymbol.vue'
</script>

<template>
  <!-- The outer row is what opens in layout; the inner block carries all the height. -->
  <div class="compaction-divider-row" data-testid="compaction-divider">
    <div
      class="compaction-divider"
      role="separator"
      aria-label="上下文已压缩"
      title="更早的消息仍可查看，模型之后只会看到它们的摘要"
    >
      <span data-cd-line class="cd-line cd-line--start" />
      <span data-cd-label class="cd-label">
        <CompactSymbol class="cd-icon" :size="13" />
        <span>上下文已压缩</span>
      </span>
      <span data-cd-line class="cd-line cd-line--end" />
    </div>
  </div>
</template>

<style scoped>
.compaction-divider {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-bottom: 24px;
  color: var(--ink-3);
  font-size: 12px;
  line-height: 20px;
  user-select: none;
}
.cd-line {
  flex: 1;
  height: 1px;
}
.cd-line--start {
  background: linear-gradient(to right, transparent, hsl(var(--border)));
  transform-origin: right center;
}
.cd-line--end {
  background: linear-gradient(to left, transparent, hsl(var(--border)));
  transform-origin: left center;
}
.cd-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}
.cd-icon {
  flex-shrink: 0;
}
</style>
