<script setup lang="ts">
import { computed } from 'vue'
import type { ToolCallState } from '@/features/chat/types'
import type { ToolCallIndicatorStatus } from '@/features/chat/utils/toolCallDisplayStatus'
import CollapsibleContent from './CollapsibleContent.vue'
import ToolCallSection from './ToolCallSection.vue'
import { cachedFormatValue, isCollapsible } from './toolCallFormat'
import { provideRetainedScope } from '../retainedState'

const props = defineProps<{
  toolCall: ToolCallState
  framed?: boolean
  toolCallCompact: boolean
  status: ToolCallIndicatorStatus
  parsedArgs: unknown
  parsedResult: unknown
  hasArgs: boolean
  hasResult: boolean
  blockArgs: Array<[string, unknown]> | null
  displayInlineArgs: string
  displayOutput: string
  argsComplete: boolean
}>()

// A group bubble shows one raw view per call: each keeps its own folds.
provideRetainedScope(`raw:${props.toolCall.id}`)

const statusDotClass = computed(() => {
  switch (props.status) {
    case 'running':
      return 'bg-lamp-run tool-status-running'
    case 'waiting':
      return 'bg-primary'
    case 'done':
      return 'bg-lamp-ok'
    case 'error':
      return 'bg-lamp-err'
    default:
      return ''
  }
})
</script>

<template>
  <!-- Compact mode (E1 terminal block): brand left-rail + mono, args demoted
       to a faint subtitle line under the tool name, output below a divider. -->
  <template v-if="toolCallCompact">
    <div class="font-mono" :class="{ 'tool-term': framed }">
      <!-- Title row (inline flow so the args continue on the same line after
           the name and wrap full-width if long): status dot + prompt + tool
           name + faint inline scalar args. Complex values still fall through
           to collapsible blocks below. -->
      <div class="text-xs leading-relaxed [overflow-wrap:anywhere]">
        <span
          :class="['inline-block w-1.5 h-1.5 rounded-full align-middle mr-1.5', statusDotClass]"
        />
        <span class="text-primary">›</span>
        <span class="text-ink-2 ml-1">{{ toolCall.name }}</span>
        <!-- Args subtitle, typewriter-smoothed. inlineArgsText uses real spaces
             and " · " separators (no margin-only gaps) so the line can break
             BETWEEN args instead of gluing the whole run into one unbreakable
             block. -->
        <span v-if="displayInlineArgs" class="ml-3.5 text-meta text-ink-3 whitespace-pre-wrap"
          >{{ displayInlineArgs
          }}<span v-if="!argsComplete" class="tool-args-cursor" aria-hidden="true"
        /></span>
      </div>

      <!-- Complex args: each as a labelled collapsible block under the subtitle -->
      <div v-if="blockArgs?.length" class="mt-1 ml-[14px] space-y-1">
        <div v-for="[key, val] in blockArgs" :key="'blk-' + key" class="text-xs">
          <div class="text-meta text-ink-3 mb-0.5">{{ key }}</div>
          <CollapsibleContent
            :retain-name="`args:${key}`"
            :text="cachedFormatValue(val)"
            :collapsible="isCollapsible(val)"
            content-class="text-ink-soft whitespace-pre-wrap [overflow-wrap:anywhere]"
          />
        </div>
      </div>

      <!-- Output: plain text below a hairline divider. Rule 4: stays hidden
           until the input typewriter is view-complete (argsComplete); then it
           appears and types in via the budget-mode channel (displayOutput). -->
      <CollapsibleContent
        v-if="hasResult && argsComplete"
        retain-name="result"
        class="mt-1.5 pt-1.5 tool-term-divider"
        :text="displayOutput"
        :collapsible="isCollapsible(parsedResult)"
        content-class="text-xs text-ink-soft whitespace-pre-wrap [overflow-wrap:anywhere]"
      />
    </div>
  </template>

  <!-- Classic mode: tool name header + card sections -->
  <template v-else>
    <div class="flex items-center gap-1.5 mb-1.5 ml-0.5">
      <span :class="['inline-block w-1.5 h-1.5 rounded-full shrink-0', statusDotClass]" />
      <span class="font-mono text-xs text-ink-2">{{ toolCall.name }}</span>
    </div>
    <div v-if="hasArgs || hasResult" class="space-y-2">
      <ToolCallSection v-if="hasArgs" label="Input" :data="parsedArgs" />
      <ToolCallSection v-if="hasResult" label="Output" :data="parsedResult" />
    </div>
  </template>
</template>
