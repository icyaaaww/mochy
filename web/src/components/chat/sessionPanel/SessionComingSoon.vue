<script setup lang="ts">
// A section still being built: the shape of what it will list, blurred, under a label.
defineProps<{ rows: { title: string; detail: string }[] }>()
</script>

<template>
  <div class="coming-soon">
    <div class="soon-rows" aria-hidden="true" inert>
      <div v-for="row in rows" :key="row.title" class="soon-row">
        <span class="soon-icon" />
        <span class="soon-main"
          ><strong>{{ row.title }}</strong
          ><small>{{ row.detail }}</small></span
        >
      </div>
    </div>
    <span class="soon-label">开发中</span>
  </div>
</template>

<style scoped>
.coming-soon {
  position: relative;
  border-radius: 10px;
  overflow: hidden;
}
.soon-rows {
  filter: blur(3px);
  opacity: 0.6;
  user-select: none;
}
.soon-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  padding: 8px 10px;
  font-size: 12px;
}
.soon-icon {
  width: 28px;
  height: 28px;
  flex-shrink: 0;
  border-radius: 8px;
  background: var(--fill-1);
}
.soon-main {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.soon-main strong {
  font-weight: 500;
}
.soon-main small {
  font-size: 11px;
  color: var(--ink-2);
}
.soon-label {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  padding: 4px 12px;
  border-radius: 999px;
  font-size: var(--text-meta);
  color: var(--ink-2);
  background: hsl(var(--background) / 0.85);
  box-shadow: 0 0 0 1px var(--edge);
  line-height: var(--text-meta--line-height);
}
</style>
