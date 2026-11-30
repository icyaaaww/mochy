<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronDown, ChevronUp } from '@/shared/icons'
import type { FriendlyEditItem } from './toolCallFriendly'
import {
  planEditFold,
  trimEditDiff,
  type EditDiffLine,
  type TrimmedEditHunk,
} from './editDiff/editDiff'
import { useHeightFold } from './useHeightFold'
import { useInnerFold, useToolInnerFoldForceOpen } from './useToolAutoDisclosure'

// Trimmed unified diff shared by the inline file pane (foldable past 4 lines under one
// toggle) and the hover preview (unfolded inside its scrollable popover).
const props = withDefaults(
  defineProps<{
    edits: FriendlyEditItem[]
    foldable?: boolean
    retainName?: string
    streaming?: boolean
  }>(),
  {
    foldable: false,
    retainName: 'edit',
    streaming: false,
  }
)

type BandKey = 'before' | 'old' | 'new' | 'after'

interface DiffBand {
  key: BandKey
  diff: 'context' | 'old' | 'new'
  sign: ' ' | '-' | '+'
  lines: EditDiffLine[]
  fadeNew: boolean
  bandClass: string
  signClass: string
  textClass: string
  inlineClass: string
}

const hunks = computed(() => trimEditDiff(props.edits, { trimSuffix: !props.streaming }))
const foldPlan = computed(() =>
  props.foldable
    ? planEditFold(hunks.value)
    : ({ mode: 'none', collapsible: false, totalLines: 0 } as const)
)

// Only foldable inline cards need retained/preference-backed fold state; hover previews
// stay unfolded without touching Pinia or the row's retained state store.
const innerOpen = props.foldable ? useInnerFold(props.retainName) : ref(true)
const forceOpen = useToolInnerFoldForceOpen()
const collapsible = computed(() => foldPlan.value.collapsible && !forceOpen.value)
const open = computed({
  get: () => forceOpen.value || innerOpen.value,
  set: (value: boolean) => {
    innerOpen.value = value
  },
})

const outerWellEl = ref<HTMLElement>()
let pairedRemovedEl: HTMLElement | null = null
let pairedAddedEl: HTMLElement | null = null
let pairedAfterEl: HTMLElement | null = null

const pairedSetters: Partial<Record<BandKey, (el: unknown) => void>> = {
  old: (el) => {
    pairedRemovedEl = el instanceof HTMLElement ? el : null
  },
  new: (el) => {
    pairedAddedEl = el instanceof HTMLElement ? el : null
  },
  after: (el) => {
    pairedAfterEl = el instanceof HTMLElement ? el : null
  },
}

const getFoldTargets = (): HTMLElement[] => {
  const plan = foldPlan.value
  if (plan.mode === 'single') return outerWellEl.value ? [outerWellEl.value] : []
  if (plan.mode === 'paired') {
    const targets: HTMLElement[] = []
    if (pairedRemovedEl) targets.push(pairedRemovedEl)
    if (plan.addedMaxHeight && pairedAddedEl) targets.push(pairedAddedEl)
    if (plan.collapseAfterContext && pairedAfterEl) targets.push(pairedAfterEl)
    return targets
  }
  return []
}

const fold = useHeightFold(getFoldTargets)
const folded = computed(() => collapsible.value && !open.value)
const clipped = computed(() => folded.value || fold.moving.value)

const fadeMaskStyle = computed(() => {
  const openness = fold.openness.value
  const edge = openness === undefined ? (folded.value ? 0 : 1) : openness
  if (edge >= 1) return {}
  // Fade the lower half of the cut row (0.55rem): full lines above and the peeking glyphs stay crisp.
  const gradient = `linear-gradient(to bottom, black calc(100% - 0.55rem), rgb(0 0 0 / ${+edge.toFixed(3)}) 100%)`
  return { maskImage: gradient, WebkitMaskImage: gradient }
})

const singleFoldStyle = computed(() => {
  if (foldPlan.value.mode !== 'single') return {}
  return {
    '--edit-fold-h': foldPlan.value.outerMaxHeight,
    ...(collapsible.value ? fadeMaskStyle.value : {}),
  }
})

const bandFoldClass = (hunkIdx: number, key: BandKey) => {
  if (hunkIdx !== 0 || foldPlan.value.mode !== 'paired') return ''
  if (key === 'old') {
    return [folded.value ? 'max-h-(--edit-fold-h)' : '', clipped.value ? 'overflow-hidden' : '']
  }
  if (key === 'new' && foldPlan.value.addedMaxHeight) {
    return [folded.value ? 'max-h-(--edit-fold-h)' : '', clipped.value ? 'overflow-hidden' : '']
  }
  if (key === 'after' && foldPlan.value.collapseAfterContext) {
    return [folded.value ? 'max-h-0' : '', clipped.value ? 'overflow-hidden' : '']
  }
  return ''
}

const bandFoldStyle = (hunkIdx: number, key: BandKey) => {
  if (hunkIdx !== 0 || foldPlan.value.mode !== 'paired') return undefined
  if (key === 'old') {
    return {
      '--edit-fold-h': foldPlan.value.removedMaxHeight,
      ...(collapsible.value ? fadeMaskStyle.value : {}),
    }
  }
  if (key === 'new' && foldPlan.value.addedMaxHeight) {
    return {
      '--edit-fold-h': foldPlan.value.addedMaxHeight,
      ...(collapsible.value ? fadeMaskStyle.value : {}),
    }
  }
  return undefined
}

const bandsOf = (hunk: TrimmedEditHunk): DiffBand[] => {
  const bands: DiffBand[] = []
  if (hunk.beforeContext.length) {
    bands.push({
      key: 'before',
      diff: 'context',
      sign: ' ',
      lines: hunk.beforeContext,
      fadeNew: false,
      bandClass: '',
      signClass: 'text-ink-3',
      textClass: 'text-ink-3',
      inlineClass: '',
    })
  }
  if (hunk.removed.length) {
    bands.push({
      key: 'old',
      diff: 'old',
      sign: '-',
      lines: hunk.removed,
      fadeNew: true,
      bandClass: 'bg-danger-soft',
      signClass: 'text-danger-ink',
      textClass: 'text-ink-soft',
      inlineClass: 'rounded-sm bg-danger-soft text-ink',
    })
  }
  if (hunk.added.length) {
    bands.push({
      key: 'new',
      diff: 'new',
      sign: '+',
      lines: hunk.added,
      fadeNew: true,
      bandClass: 'bg-ok-soft',
      signClass: 'text-ok-ink',
      textClass: 'text-ink-soft',
      inlineClass: 'rounded-sm bg-ok-soft text-ink',
    })
  }
  if (hunk.afterContext.length) {
    bands.push({
      key: 'after',
      diff: 'context',
      sign: ' ',
      lines: hunk.afterContext,
      fadeNew: false,
      bandClass: '',
      signClass: 'text-ink-3',
      textClass: 'text-ink-3',
      inlineClass: '',
    })
  }
  return bands
}

const toggleFold = () => {
  void fold.toggle(() => {
    open.value = !open.value
  })
}

// Lines that arrive while streaming fade in where they append; lines present at mount do not.
const mounted = new Set<string>()
const lineKey = (hunkIndex: number, band: BandKey, index: number) => `${hunkIndex}:${band}:${index}`
for (const hunk of hunks.value) {
  hunk.removed.forEach((_, i) => mounted.add(lineKey(hunk.index, 'old', i)))
  hunk.added.forEach((_, i) => mounted.add(lineKey(hunk.index, 'new', i)))
}

const rowGridClass = (hasLineNumbers: boolean) =>
  hasLineNumbers
    ? 'grid min-h-5 grid-cols-[2.25rem_1rem_minmax(0,1fr)] gap-1 px-2 py-0.5'
    : 'grid min-h-5 grid-cols-[1rem_minmax(0,1fr)] gap-1 pl-1 pr-2 py-0.5'

const hasSegments = (line: EditDiffLine) => !!line.segments && line.segments.length > 0
</script>

<template>
  <div class="min-w-0" :data-diff-fold="foldPlan.mode" :data-folded="folded ? 'true' : 'false'">
    <div v-if="hunks.length === 1 && hunks[0]?.replaceAll" class="mb-1 flex items-center">
      <span
        data-diff-replace-all
        class="inline-flex items-center rounded-sm bg-fill-1 px-1 text-meta leading-4 text-ink-3"
      >
        全部替换
      </span>
    </div>

    <div
      ref="outerWellEl"
      class="tool-code-well overflow-hidden py-1"
      :class="foldPlan.mode === 'single' && folded ? 'max-h-(--edit-fold-h)' : ''"
      :style="singleFoldStyle"
    >
      <div
        v-for="(hunk, hunkIdx) in hunks"
        :key="hunk.index"
        :class="hunkIdx > 0 ? 'mt-1 border-t border-line pt-1' : ''"
        :data-edit-hunk="hunk.index"
      >
        <div v-if="hunks.length > 1 && hunk.replaceAll" class="mb-1 flex items-center px-2">
          <span
            data-diff-replace-all
            class="inline-flex items-center rounded-sm bg-fill-1 px-1 text-meta leading-4 text-ink-3"
          >
            全部替换
          </span>
        </div>

        <div
          v-for="band in bandsOf(hunk)"
          :key="band.key"
          :ref="hunkIdx === 0 ? pairedSetters[band.key] : undefined"
          :class="[band.bandClass, bandFoldClass(hunkIdx, band.key)]"
          :style="bandFoldStyle(hunkIdx, band.key)"
          :data-diff="band.diff"
        >
          <div
            v-for="(line, idx) in band.lines"
            :key="lineKey(hunk.index, band.key, idx)"
            :class="[
              rowGridClass(hunk.hasLineNumbers),
              band.fadeNew && !mounted.has(lineKey(hunk.index, band.key, idx))
                ? 'tool-append-fade'
                : '',
            ]"
          >
            <span
              v-if="hunk.hasLineNumbers"
              class="select-none text-right font-mono text-meta leading-4 tabular-nums text-ink-3"
              >{{ line.lineNumber || ' ' }}</span
            >
            <span
              class="select-none text-center font-mono text-xs leading-4"
              :class="band.signClass"
              >{{ band.sign }}</span
            >
            <span
              class="block min-w-0 whitespace-pre-wrap font-mono text-xs leading-4 [overflow-wrap:anywhere] [tab-size:4]"
              :class="band.textClass"
              ><template v-if="hasSegments(line)"
                ><span
                  v-for="(seg, segIdx) in line.segments"
                  :key="segIdx"
                  :data-diff-inline="seg.changed ? '' : undefined"
                  :class="seg.changed ? band.inlineClass : undefined"
                  >{{ seg.text }}</span
                ></template
              ><template v-else>{{ line.text || ' ' }}</template></span
            >
          </div>
        </div>
      </div>
    </div>

    <button
      v-if="collapsible"
      type="button"
      data-share-ui="true"
      class="my-1 flex cursor-pointer items-center gap-1 text-xs text-ink-3 hover:text-ink-soft"
      :aria-expanded="open"
      :aria-label="open ? '收起更改' : `展开全部更改（共 ${foldPlan.totalLines} 行）`"
      @click="toggleFold"
    >
      <ChevronDown v-if="!open" class="h-3.5 w-3.5" aria-hidden="true" />
      <ChevronUp v-else class="h-3.5 w-3.5" aria-hidden="true" />
      {{ open ? '收起' : `展开（共 ${foldPlan.totalLines} 行）` }}
    </button>
  </div>
</template>
