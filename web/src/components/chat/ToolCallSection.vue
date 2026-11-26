<script setup lang="ts">
import { computed } from 'vue'
import CollapsibleContent from './CollapsibleContent.vue'
import { cachedFormatValue, isMultiline, isPlainObject, isCollapsible } from './toolCallFormat'

const props = defineProps<{
  label: string
  data: unknown
}>()

const entries = computed(() => {
  if (isPlainObject(props.data)) return Object.entries(props.data)
  return null
})
</script>

<template>
  <!-- No card of its own: the 1px border stays, transparent, so the section keeps its box. -->
  <div class="border border-transparent overflow-hidden">
    <div class="px-3 pt-0.75 pb-0.5">
      <span class="text-meta font-medium uppercase tracking-wider text-ink-3">{{ label }}</span>
    </div>
    <div class="tool-code-well mx-3 mb-2.5 px-3 py-2">
      <template v-if="entries">
        <template v-for="([key, val], idx) in entries" :key="key">
          <div
            :class="['text-xs', idx > 0 ? 'pt-1.5' : '', idx < entries.length - 1 ? 'pb-1.5' : '']"
          >
            <template v-if="isMultiline(val)">
              <div class="font-mono text-meta text-ink-3 mb-0.5">{{ key }}</div>
              <CollapsibleContent
                :retain-name="`${label}:${key}`"
                :text="cachedFormatValue(val)"
                :collapsible="isCollapsible(val)"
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
                  :retain-name="`${label}:${key}`"
                  :text="cachedFormatValue(val)"
                  :collapsible="true"
                  content-class="text-xs text-ink-soft [overflow-wrap:anywhere]"
                />
              </div>
              <div v-else class="flex gap-3 min-w-0">
                <span class="font-mono text-meta text-ink-3 shrink-0">{{ key }}</span>
                <span class="text-ink-soft [overflow-wrap:anywhere] min-w-0">{{
                  cachedFormatValue(val)
                }}</span>
              </div>
            </template>
          </div>
          <div v-if="idx < entries.length - 1" class="border-b border-edge mx-1.5" />
        </template>
      </template>
      <template v-else>
        <CollapsibleContent
          :retain-name="label"
          :text="cachedFormatValue(data)"
          :collapsible="isCollapsible(data)"
          content-class="text-xs text-ink-soft whitespace-pre-wrap [overflow-wrap:anywhere]"
        />
      </template>
    </div>
  </div>
</template>
