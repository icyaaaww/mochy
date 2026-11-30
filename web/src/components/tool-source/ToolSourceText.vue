<script setup lang="ts">
// One block of a call's raw text, laid out by sourceLayout: every character shown is
// the text's own; line numbers, indentation and the marks after characters that do
// not show are drawn by CSS.
import { computed } from 'vue'
import ToolSourceJsonRows from './ToolSourceJsonRows.vue'
import { gutterDigits, type Run, type SourceLayout } from './sourceLayout'

const props = defineProps<{ layout: SourceLayout }>()

const lineGutter = computed(() =>
  props.layout.mode === 'json' ? 2 : gutterDigits(props.layout.lines)
)
const runClass = (run: Run) => [`src-${run.kind}`, run.mark && `src-mark src-mark-${run.mark}`]
</script>

<template>
  <div class="src-canvas font-mono text-xs leading-5">
    <ToolSourceJsonRows v-if="layout.mode === 'json'" :rows="layout.rows" />
    <div v-else class="src-lines" :style="{ '--gutter-ch': lineGutter }">
      <div v-for="(line, l) in layout.lines" :key="l" class="src-line" :data-no="line.no">
        <span
          v-for="(run, k) in line.runs"
          :key="k"
          :class="runClass(run)"
          :data-label="run.label"
          >{{ run.text }}</span
        ><ToolSourceJsonRows v-if="line.rows" :rows="line.rows" embedded />
      </div>
    </div>
  </div>
</template>

<style scoped src="./toolSourceLines.css"></style>

<style scoped>
/* Spaces keep their width and wrap instead of hanging past the edge, so a run of them
   is as wide on screen as it is in the text. */
.src-canvas {
  white-space: break-spaces;
  overflow-wrap: anywhere;
  tab-size: 4;
  color: var(--ink);
}
.src-lines {
  padding: 8px 0;
}
.src-text {
  color: var(--ink);
}
</style>
