import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import type { DraftConfig, WorkMode } from './sessionTypes'
import { readThinking } from './thinking'

// The selector as the user last left it, so a new conversation starts from it: the mode, the
// instance, the temporary Agent's model and the instances' unsaved edits.
export interface RememberedSelection {
  mode: WorkMode
  /** A saved preset; absent means the temporary Agent. */
  agentId?: string
  /** The temporary Agent's model; the name finds it again if its ID changes. */
  modelId?: string
  modelName?: string
  /** The temporary Agent's edits to its defaults; its model is the one above. */
  temporary?: Omit<DraftConfig, 'model'>
  /** Saved presets' unsaved edits, by preset ID. */
  copies: Record<string, DraftConfig>
}

// Edits remembered before thinking had levels hold the switch: on reads as high.
const withThinking = <T extends { thinking?: unknown }>(edits: T): T => ({
  ...edits,
  thinking: readThinking(edits.thinking),
})

// Earlier records ({ type: 'model', modelId, modelName }) read as the model alone.
export function readRememberedSelection(): RememberedSelection {
  try {
    const saved = JSON.parse(readAppStorage('lastManualChatSelection') || '{}')
    return {
      mode: saved.mode === 'chat' ? 'chat' : 'agent',
      agentId: typeof saved.agentId === 'string' ? saved.agentId : undefined,
      modelId: typeof saved.modelId === 'string' ? saved.modelId : undefined,
      modelName: typeof saved.modelName === 'string' ? saved.modelName : undefined,
      temporary:
        saved.temporary && typeof saved.temporary === 'object'
          ? withThinking(saved.temporary)
          : undefined,
      copies:
        saved.copies && typeof saved.copies === 'object'
          ? Object.fromEntries(
              Object.entries(saved.copies as Record<string, DraftConfig>).map(([id, copy]) => [
                id,
                withThinking(copy),
              ])
            )
          : {},
    }
  } catch {
    return { mode: 'agent', copies: {} }
  }
}

export function writeRememberedSelection(selection: RememberedSelection): void {
  writeAppStorage('lastManualChatSelection', JSON.stringify(selection))
}

export function findRememberedModel<T extends { id: string; name: string }>(
  selection: RememberedSelection,
  models: T[]
): T | undefined {
  return models.find(
    (m) =>
      (selection.modelId && m.id === selection.modelId) ||
      (selection.modelName && m.name === selection.modelName)
  )
}
