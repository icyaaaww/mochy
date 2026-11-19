import { computed, inject, provide, type ComputedRef, type InjectionKey, type Ref } from 'vue'
import type { ToolCallState } from '@/features/chat/types'

// Whether a run is active on the conversation tree, provided by the chat card.
const runActiveKey: InjectionKey<Ref<boolean>> = Symbol('runActive')

export function provideRunActive(active: Ref<boolean>): void {
  provide(runActiveKey, active)
}

/** A call without a result while no run is active never finished: it shows as "已中止". */
export function useToolAborted(tools: () => ToolCallState[]): ComputedRef<boolean> {
  const runActive = inject(runActiveKey, null)
  return computed(
    () => runActive?.value === false && tools().some((tool) => tool.result === undefined)
  )
}

/** A discarded model round never released its tool calls for execution. */
export function useUnexecutedLabel(tools: () => ToolCallState[]): ComputedRef<string | undefined> {
  return computed(() => {
    const calls = tools().filter((tool) => tool.notExecuted)
    if (!calls.length) return undefined
    const unfinished = calls.some((tool) => {
      if (tool.args === undefined) return true
      if (typeof tool.args !== 'string') return false
      try {
        JSON.parse(tool.args)
        return false
      } catch {
        return true
      }
    })
    return unfinished ? '未执行 · 参数未完成' : '未执行'
  })
}
