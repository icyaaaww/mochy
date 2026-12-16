<script setup lang="ts">
import { computed } from 'vue'
import CollapsibleContent from './CollapsibleContent.vue'
import { cachedFormatValue, isMultiline, isPlainObject, isCollapsible } from './toolCallFormat'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  label?: string
  data: unknown
  streaming?: boolean
  nested?: boolean
  retainPrefix?: string
  depth?: number
}>()

const MAX_NESTED_DEPTH = 8
const currentDepth = computed(() => props.depth ?? 0)
const scopePrefix = computed(() => props.retainPrefix || props.label || 'section')

const entries = computed<[string, unknown][] | null>(() => {
  if (isPlainObject(props.data)) {
    const items = Object.entries(props.data)
    return items.length ? items : null
  }
  if (Array.isArray(props.data) && props.data.length > 0) {
    return props.data.map((item, idx) => [`[${idx}]`, item])
  }
  return null
})

const isNestedContainer = (val: unknown): boolean =>
  currentDepth.value < MAX_NESTED_DEPTH &&
  ((isPlainObject(val) && Object.keys(val).length > 0) || (Array.isArray(val) && val.length > 0))
</script>

<template>
  <!-- Nested containers omit the outer card chrome and recurse to leaf fields. -->
  <div :class="nested ? undefined : 'border border-transparent overflow-hidden'">
    <div v-if="!nested && label" class="px-3 pt-0.75 pb-0.5">
      <span class="text-meta font-medium uppercase tracking-wider text-ink-3">{{ label }}</span>
    </div>
    <div :class="nested ? 'border-l border-edge pl-2.5' : 'tool-code-well mx-3 mb-2.5 px-3 py-2'">
      <template v-if="entries">
        <template v-for="([key, val], idx) in entries" :key="key">
          <div
            :class="['text-xs', idx > 0 ? 'pt-1.5' : '', idx < entries.length - 1 ? 'pb-1.5' : '']"
          >
            <template v-if="isNestedContainer(val)">
              <div class="font-mono text-meta text-ink-3 mb-0.5">{{ key }}</div>
              <ToolCallSection
                nested
                :retain-prefix="`${scopePrefix}:${key}`"
                :data="val"
                :streaming="streaming"
                :depth="currentDepth + 1"
              />
            </template>
            <template v-else-if="isMultiline(val)">
              <div class="font-mono text-meta text-ink-3 mb-0.5">{{ key }}</div>
              <CollapsibleContent
                :retain-name="`${scopePrefix}:${key}`"
                :text="cachedFormatValue(val)"
                :collapsible="isCollapsible(val)"
                :streaming="streaming"
                :content-class="`text-ink-soft whitespace-pre-wrap [overflow-wrap:anywhere]${typeof val !== 'string' ? ' font-mono' : ''}`"
              />
            </template>
            <template v-else>
              <div v-if="isCollapsible(val)" class="min-w-0">
                <div class="flex gap-3 min-w-0">
                  <span class="font-mono text-meta text-ink-3 shrink-0">{{ key }}</span>
                </div>
                <CollapsibleContent
                  class="mt-0.5"
                  :retain-name="`${scopePrefix}:${key}`"
                  :text="cachedFormatValue(val)"
                  :collapsible="true"
                  :streaming="streaming"
                  content-class="text-xs text-ink-soft [overflow-wrap:anywhere]"
                />
              </div>
              <div v-else class="flex gap-3 min-w-0">
                <span class="font-mono text-meta text-ink-3 shrink-0">{{ key }}</span>
                <span class="text-ink-soft [overflow-wrap:anywhere] min-w-0"
                  ><ToolStreamText :text="cachedFormatValue(val)" :streaming="streaming"
                /></span>
              </div>
            </template>
          </div>
          <div v-if="idx < entries.length - 1" class="border-b border-edge mx-1.5" />
        </template>
      </template>
      <template v-else>
        <CollapsibleContent
          :retain-name="scopePrefix"
          :text="cachedFormatValue(data)"
          :collapsible="isCollapsible(data)"
          :streaming="streaming"
          content-class="text-xs text-ink-soft whitespace-pre-wrap [overflow-wrap:anywhere]"
        />
      </template>
    </div>
  </div>
</template>
