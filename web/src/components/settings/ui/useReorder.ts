import { nextTick } from 'vue'
import { useDragReorder } from '@/shared/composables/useDragReorder'

/**
 * Reorders a list by dragging its handle, or by focusing the handle and pressing
 * ↑/↓ (the handle keeps focus as its row moves).
 */
export function useReorder(onReorder: (from: number, to: number) => void, count: () => number) {
  const drag = useDragReorder(onReorder)
  const onHandleKey = (event: KeyboardEvent, index: number) => {
    const step = event.key === 'ArrowUp' ? -1 : event.key === 'ArrowDown' ? 1 : 0
    const to = index + step
    if (!step || to < 0 || to >= count()) return
    event.preventDefault()
    const list = (event.currentTarget as HTMLElement).closest('[data-reorder-list]')
    onReorder(index, to)
    nextTick(() => list?.querySelectorAll<HTMLElement>('[data-reorder-handle]')[to]?.focus())
  }
  return { ...drag, onHandleKey }
}
