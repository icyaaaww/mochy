import { computed, type ComputedRef } from 'vue'
import type { ToolCallState } from '@/features/chat/types'
import {
  cachedFormatValue,
  formatToolResult,
  isCollapsible,
  isMultiline,
  isPlainObject,
  parseToolCallPayload,
} from '@/components/chat/toolCall/toolCallFormat'
import {
  useStreamingText,
  type UseStreamingTextResult,
} from '@/components/chat/messageBubble/useStreamingText'

export const OUTPUT_BUDGET = 500

export interface UseRawToolStreamOptions {
  fastForward?: () => boolean
}

export interface UseRawToolStreamResult {
  parsedArgs: ComputedRef<unknown>
  parsedResult: ComputedRef<unknown>
  hasArgs: ComputedRef<boolean>
  hasResult: ComputedRef<boolean>
  blockArgs: ComputedRef<Array<[string, unknown]> | null>
  inlineArgsText: ComputedRef<string>
  argsStreaming: ComputedRef<boolean>
  displayInlineArgs: ComputedRef<string>
  displayOutput: ComputedRef<string>
  argsComplete: ComputedRef<boolean>
}

/**
 * Shared raw tool-call stream state: parses args/result once and paces inline
 * scalar arguments and tool output through `useStreamingText`.
 */
export function useRawToolStream(
  toolCall: () => ToolCallState,
  options?: UseRawToolStreamOptions
): UseRawToolStreamResult {
  const parsedArgs = computed(() => parseToolCallPayload(toolCall(), 'args'))
  const parsedResult = computed(() => parseToolCallPayload(toolCall(), 'result'))
  const hasArgs = computed(() => parsedArgs.value !== undefined && parsedArgs.value !== '')
  const hasResult = computed(() => parsedResult.value !== undefined && parsedResult.value !== '')

  const argEntries = computed(() => {
    const data = parsedArgs.value
    return isPlainObject(data) ? Object.entries(data) : null
  })

  const inlineArgs = computed(
    () => argEntries.value?.filter(([, val]) => !isMultiline(val) && !isCollapsible(val)) ?? null
  )
  const blockArgs = computed(
    () => argEntries.value?.filter(([, val]) => isMultiline(val) || isCollapsible(val)) ?? null
  )
  const inlineScalarArg = computed(() =>
    !argEntries.value &&
    hasArgs.value &&
    !isMultiline(parsedArgs.value) &&
    !isCollapsible(parsedArgs.value)
      ? cachedFormatValue(parsedArgs.value)
      : null
  )

  const inlineArgsText = computed(() => {
    if (inlineScalarArg.value !== null) return inlineScalarArg.value
    const entries = inlineArgs.value
    if (!entries?.length) return ''
    return entries.map(([key, val]) => `${key} ${cachedFormatValue(val)}`).join(' · ')
  })

  const outputText = computed(() => (hasResult.value ? formatToolResult(parsedResult.value) : ''))
  const isStreamRunning = computed(() => toolCall().status === 'running')
  const argsStreaming = computed(
    () => toolCall().status === 'running' && !toolCall().awaitingResult
  )
  const fastForward = () => options?.fastForward?.() === true

  let stream: UseStreamingTextResult | undefined
  const argsComplete = computed(
    () => stream?.contentComplete.value ?? toolCall().status !== 'running'
  )

  stream = useStreamingText({
    rawContent: inlineArgsText,
    rawReasoning: outputText,
    isStreaming: isStreamRunning,
    content: {
      finish: () => hasResult.value || fastForward(),
      rawSettled: () => toolCall().status !== 'running',
    },
    reasoning: {
      gate: () => argsComplete.value,
      finish: fastForward,
      budgetMs: OUTPUT_BUDGET,
      rawSettled: () => toolCall().status !== 'running',
    },
  })

  return {
    parsedArgs,
    parsedResult,
    hasArgs,
    hasResult,
    blockArgs,
    inlineArgsText,
    argsStreaming,
    displayInlineArgs: stream.displayContent,
    displayOutput: stream.displayReasoning,
    argsComplete,
  }
}
