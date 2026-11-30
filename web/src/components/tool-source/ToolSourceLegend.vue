<script setup lang="ts">
// Structured visual reference for ToolSourcePane: explains how every formatted cue maps
// back to exact raw characters, using styled specimens that match ToolSourceText.
</script>

<template>
  <div class="border-b border-line bg-fill-1 px-4 py-3 text-meta">
    <dl class="grid grid-cols-1 gap-y-2 text-ink-2">
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-sample justify-self-start font-mono text-ink-3" aria-hidden="true">
          1 / 空
        </dt>
        <dd class="min-w-0">左侧数字为真实行号，无数字为软换行续行</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-sample justify-self-start font-mono text-ink-3" aria-hidden="true">
          Read / –
        </dt>
        <dd class="min-w-0">Read 编号行原文为编号 + 制表符 + 正文；– 为无编号行</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt
          class="legend-sample legend-rail justify-self-start font-mono text-ink-2"
          aria-hidden="true"
        >
          文本
        </dt>
        <dd class="min-w-0">JSON 多行字符串解码值，原文为其 JSON.stringify</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-sample justify-self-start font-mono text-ink-2" aria-hidden="true">
          JSON / · 空格
        </dt>
        <dd class="min-w-0">紧凑单行或冒号逗号后各一空格；复制始终取精确原文</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-sample justify-self-start font-mono text-ink-3" aria-hidden="true">
          → / ·
        </dt>
        <dd class="min-w-0">制表符与真实行尾空格（原字符均保留）</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-pill justify-self-start font-mono" aria-hidden="true">␍ / ‹U+200B›</dt>
        <dd class="min-w-0">控制字符与零宽、方向或特殊空白字符</dd>
      </div>
      <div class="grid grid-cols-[6.25rem_minmax(0,1fr)] items-baseline gap-x-3">
        <dt class="legend-sample justify-self-start font-mono text-ink-2" aria-hidden="true">
          &#xFFFD;
        </dt>
        <dd class="min-w-0">服务端替换掉的无效字节（原字节不可恢复）</dd>
      </div>
    </dl>
  </div>
</template>

<style scoped>
.legend-sample {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.25rem;
  padding: 0 4px;
  border-radius: var(--radius-sm);
  background-color: var(--surface-subtle);
  border: 1px solid var(--line);
  line-height: 1rem;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.legend-rail {
  position: relative;
  overflow: hidden;
  padding-left: 8px;
}
.legend-rail::before {
  content: '';
  position: absolute;
  inset: 0 auto 0 0;
  width: 2px;
  background-color: var(--line-strong);
}
.legend-pill {
  display: inline-flex;
  align-items: center;
  padding: 0 4px;
  border-radius: var(--radius-sm);
  background-color: var(--warn-soft);
  color: var(--warn-ink);
  font-size: var(--text-label-sm);
  line-height: 1rem;
  white-space: nowrap;
}
@media (forced-colors: active) {
  .legend-sample,
  .legend-pill {
    border: 1px solid CanvasText;
  }
  .legend-rail::before {
    background-color: CanvasText;
  }
}
</style>
