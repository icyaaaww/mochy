<script setup lang="ts">
import { formatPercent, formatTokens, type ConversationUsage } from '@/features/chat/usage'

defineProps<{ usage: ConversationUsage }>()
</script>

<template>
  <div class="usage-details" :class="{ 'is-warn': usage.warn }">
    <div v-if="usage.context !== undefined" class="usage-context">
      <span>上下文</span>
      <strong
        >{{ formatTokens(usage.context)
        }}<span v-if="usage.window" class="of"> / {{ formatTokens(usage.window) }}</span
        ><template v-if="usage.share !== undefined">
          · {{ formatPercent(usage.share) }}</template
        ></strong
      >
    </div>
    <div v-if="usage.share !== undefined" class="usage-bar" aria-hidden="true">
      <span :style="{ width: `${usage.share * 100}%` }" />
    </div>
    <p v-if="usage.warn" class="usage-note">接近上限，超出时会压缩较早的对话。</p>
    <p v-else-if="usage.context !== undefined && usage.share === undefined" class="usage-note">
      这个模型没有登记上下文窗口，可在模型管理里填写。
    </p>
    <dl class="usage-stats">
      <div>
        <dt>缓存命中</dt>
        <dd>{{ usage.cacheRate !== undefined ? formatPercent(usage.cacheRate) : '—' }}</dd>
      </div>
      <div>
        <dt>输入</dt>
        <dd>{{ formatTokens(usage.input) }}</dd>
      </div>
      <div>
        <dt>输出</dt>
        <dd>{{ formatTokens(usage.output) }}</dd>
      </div>
      <div>
        <dt>模型调用</dt>
        <dd>{{ usage.rounds }} 次</dd>
      </div>
    </dl>
  </div>
</template>

<style scoped>
.usage-details {
  font-size: 12px;
  line-height: 16px;
  color: var(--ink-soft);
}
.usage-context {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}
.usage-context strong,
.usage-stats dd {
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  color: var(--ink);
}
.usage-context .of {
  font-weight: 400;
  color: var(--ink-2);
}
.usage-bar {
  height: 4px;
  margin-top: 8px;
  border-radius: 999px;
  background: var(--fill-2);
  overflow: hidden;
}
.usage-bar span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--ink-3);
  transition: width var(--motion-layout-duration) var(--motion-layout);
}
.is-warn .usage-bar span {
  background: var(--warn);
}
.usage-note {
  margin: 6px 0 0;
  font-size: var(--text-meta);
  line-height: 1.25rem;
  color: var(--ink-2);
}
.is-warn .usage-note {
  color: var(--warn-ink);
}
.usage-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin: 12px 0 0;
}
.usage-stats dt {
  font-size: 11px;
  color: var(--ink-2);
}
.usage-stats dd {
  margin: 0;
}
@media (prefers-reduced-motion: reduce) {
  .usage-bar span {
    transition: none;
  }
}
</style>
