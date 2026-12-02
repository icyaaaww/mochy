import { ref } from 'vue'
import { APP_STORAGE_KEY } from '../protocol'

const DONE_KEY = 'image-demo-guide:done'

function readDone(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(DONE_KEY) ?? '[]')
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === 'string') : []
  } catch {
    return []
  }
}

function writeDone(ids: Set<string>) {
  try {
    localStorage.setItem(DONE_KEY, JSON.stringify([...ids]))
  } catch (error) {
    console.warn('[image-demo] progress not saved', error)
  }
}

/** The ids of items the viewer marked as seen, remembered in this browser. */
export function useDoneItems() {
  const done = ref(new Set(readDone()))
  const setDone = (ids: string[], value: boolean) => {
    const next = new Set(done.value)
    for (const id of ids) {
      if (value) next.add(id)
      else next.delete(id)
    }
    done.value = next
    writeDone(next)
  }
  return { done, setDone }
}

// Everything the frame app remembers (its selection: mode, model, image model, per-model
// image params, unsaved Agent edits; its preferences and caches) is in its own copy, so
// 清空记忆 drops that copy; this page's progress and the dev app's keys stay.
export const forgetSelection = () => localStorage.removeItem(APP_STORAGE_KEY)
