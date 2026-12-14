<script setup lang="ts">
// The server's away countdown for a pending question: seconds left, what
// silence settles on (slot), and a draining bar.
defineProps<{ seconds: number; progress: number; warning: boolean }>()
</script>

<template>
  <div class="ask-user-countdown" :class="{ 'is-warning': warning }">
    <span class="tabular-nums" data-testid="ask-user-seconds">{{ seconds }}s</span>
    <span><slot /></span>
    <div class="ask-user-bar" aria-hidden="true">
      <span :style="{ transform: `scaleX(${progress})` }" />
    </div>
  </div>
</template>

<style scoped>
.ask-user-countdown {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  padding-bottom: 6px;
  font-size: var(--text-meta);
  color: var(--ink-2);
  transition: color var(--motion-fade-duration) var(--motion-fade);
  line-height: var(--text-meta--line-height);
}
.ask-user-countdown.is-warning {
  color: hsl(var(--destructive) / 0.85);
}
.ask-user-bar {
  position: absolute;
  inset: auto 0 0;
  height: 2px;
  overflow: hidden;
  border-radius: 1px;
  background: var(--fill-1);
}
.ask-user-bar > span {
  display: block;
  height: 100%;
  background: hsl(var(--primary) / 0.7);
  transform-origin: left;
  /* One 250ms tick per step, linear: the bar drains at a constant speed. */
  transition:
    transform 250ms linear,
    background-color var(--motion-fade-duration) var(--motion-fade);
}
.is-warning .ask-user-bar > span {
  background: hsl(var(--destructive) / 0.7);
}
@media (prefers-reduced-motion: reduce) {
  .ask-user-bar {
    display: none;
  }
  .ask-user-countdown {
    transition: none;
  }
}
</style>
