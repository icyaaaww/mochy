<script setup lang="ts">
// Renders laid-out JSON rows (top-level or embedded inside a WebSearch Links line)
// including inlaid multi-line StringBlock cards and trailing streamed escape fragments.
import { gutterDigits, type Row, type Run, type StringBlock } from './sourceLayout'

withDefaults(
  defineProps<{
    rows: Row[]
    /** Renders embedded JSON (WebSearch Links) inside a text line with tighter nesting indent. */
    embedded?: boolean
  }>(),
  { embedded: false }
)

const runClass = (run: Run) => [`src-${run.kind}`, run.mark && `src-mark src-mark-${run.mark}`]
const isBlock = (item: Row['items'][number]): item is StringBlock => item.kind === 'block'
const asRun = (item: Row['items'][number]) => item as Run
const blockGutter = (block: StringBlock) => gutterDigits(block.lines)
</script>

<template>
  <div :class="embedded ? 'src-embedded' : 'src-json'">
    <div v-for="(row, r) in rows" :key="r" class="src-row" :style="{ '--depth': row.depth }">
      <template v-for="(item, i) in row.items" :key="i"
        ><span
          v-if="isBlock(item)"
          class="src-block"
          :data-open="item.open || undefined"
          :style="{ '--gutter-ch': blockGutter(item) }"
          ><span v-for="(line, l) in item.lines" :key="l" class="src-line" :data-no="line.no"
            ><span
              v-for="(run, k) in line.runs"
              :key="k"
              :class="runClass(run)"
              :data-label="run.label"
              >{{ run.text }}</span
            ></span
          ></span
        ><span v-else :class="runClass(asRun(item))" :data-label="asRun(item).label">{{
          asRun(item).text
        }}</span></template
      >
    </div>
  </div>
</template>

<style scoped src="./toolSourceLines.css"></style>

<style scoped>
.src-json {
  padding: 8px 12px;
}
/* A member of laid-out JSON: depth-0 sits flush at the canvas inset; wrapped parts hang 1ch. */
.src-row {
  display: block;
  padding-left: calc(var(--depth) * 2ch + 1ch);
  text-indent: -1ch;
}
.src-embedded {
  display: block;
  margin-top: 4px;
}
.src-embedded .src-row {
  padding-left: calc(var(--depth) * 1.5ch + 1ch);
}
.src-key {
  color: var(--ink);
  font-weight: 500;
}
.src-string {
  color: var(--ink-soft);
}
.src-number,
.src-literal {
  color: var(--accent-ink);
}
.src-punct {
  color: var(--ink-3);
}
.src-block .src-string {
  color: var(--ink);
}
/* A multi-line JSON string, shown as its decoded value in an inlaid card with a clipped rail. */
.src-block {
  display: block;
  position: relative;
  overflow: hidden;
  margin: 4px 0 4px -1ch;
  padding: 4px 0;
  border-radius: var(--radius-md);
  border: 1px solid var(--line);
  background-color: var(--surface-subtle);
  text-indent: 0;
}
.src-block::before {
  content: '';
  position: absolute;
  inset: 0 auto 0 0;
  width: 2px;
  background-color: var(--line-strong);
  pointer-events: none;
}
.src-block[data-open='true'] {
  border-bottom-style: dashed;
}
/* Keep a trailing comma or fleeting streamed escape directly beneath the inlaid block, flush with its key. */
.src-block:has(+ .src-punct),
.src-block:has(+ .src-string) {
  margin-bottom: 0;
}
.src-block + .src-punct,
.src-block[data-open='true'] + .src-string {
  display: inline-block;
  margin-left: -1ch;
  text-indent: 0;
  line-height: 1rem;
  vertical-align: top;
}
.src-block .src-line {
  --gutter-w: calc(var(--gutter-ch, 2) * 1ch + 24px);
  padding-left: calc(var(--gutter-w) + 12px);
  padding-right: 12px;
}
.src-block .src-line::before {
  padding: 0 8px 0 12px;
}
@media (forced-colors: active) {
  .src-block {
    border-color: CanvasText;
  }
  .src-block::before {
    background-color: CanvasText;
  }
}
</style>
