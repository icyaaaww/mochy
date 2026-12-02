import { ref, shallowRef } from 'vue'
import type ChatInput from '../ChatInput.vue'

type Composer = InstanceType<typeof ChatInput>

/**
 * The composers a chat card holds: the main one at the bottom, and the one a row opens
 * in its place while its message is edited. A picture the card is handed, dropped on it
 * or referenced from a lightbox, goes to the composer in use: the row being edited, else
 * the main one.
 */
export function useCardComposers() {
  // A handle to a component, not state of its own: held as is.
  const main = shallowRef<Composer | null>(null)
  const editingId = ref<string | null>(null)
  // Held by row, as each edited row opens its composer and hands it back when it closes.
  const editors = new Map<string, Composer>()

  const holdEditor = (messageId: string, composer: Composer | null) => {
    if (composer) editors.set(messageId, composer)
    else editors.delete(messageId)
  }

  const active = (): Composer | null =>
    (editingId.value ? editors.get(editingId.value) : main.value) ?? null

  return { main, editingId, holdEditor, active }
}
