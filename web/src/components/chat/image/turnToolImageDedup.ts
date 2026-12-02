import { computed, inject, provide, type ComputedRef, type InjectionKey } from 'vue'
import type { Message } from '@/features/chat/types'
import { startsTurn } from '@/features/chat/utils/turns'
import { supersededInterrupted } from '@/features/chat/utils/runContinuation'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'

/**
 * By tool call id: the pictures (server origin keys) an earlier tool of the same turn
 * already shows. A tool missing here repeats nothing.
 */
export type ToolImageRepeats = ReadonlyMap<string, ReadonlySet<string>>

const repeatsKey: InjectionKey<ComputedRef<ToolImageRepeats>> = Symbol('toolImageRepeats')

/**
 * Within a turn, the first tool that shows a picture keeps its thumbnail; every later tool
 * showing the same picture repeats it. Only the server's origin key says two images are
 * one picture: an image without it is never a repeat. Pictures stay apart across turns,
 * a reply's own images and the user's attachments take no part, and an attempt folded away
 * as superseded shows nothing to repeat. Walking forward, a later tool never turns an
 * earlier one into a repeat.
 */
export function turnToolImageRepeats(messages: readonly Message[]): ToolImageRepeats {
  const superseded = supersededInterrupted([...messages])
  const repeats = new Map<string, Set<string>>()
  // Origin key → id of the first tool of this turn that shows it.
  let owners = new Map<string, string>()
  for (const message of messages) {
    if (startsTurn(message)) owners = new Map()
    if (superseded.has(message)) continue
    for (const call of message.tool_calls ?? []) {
      for (const { originKey } of call.imageItems ?? []) {
        if (!originKey) continue
        const owner = owners.get(originKey)
        if (owner === undefined) owners.set(originKey, call.id)
        else if (owner !== call.id)
          repeats.set(call.id, (repeats.get(call.id) ?? new Set()).add(originKey))
      }
    }
  }
  return repeats
}

/** A tool's pictures without those an earlier tool of its turn shows. */
export function shownToolImages(
  items: MessageImageItem[],
  repeated: ReadonlySet<string> | undefined
): MessageImageItem[] {
  if (!repeated?.size) return items
  return items.filter((item) => !item.originKey || !repeated.has(item.originKey))
}

/** The conversation's tool views learn which of their pictures their turn already shows. */
export function provideToolImageRepeats(messages: () => readonly Message[]) {
  provide(
    repeatsKey,
    computed(() => turnToolImageRepeats(messages()))
  )
}

/** Repeated pictures by tool call id; none where no conversation provides them. */
export function injectToolImageRepeats(): ComputedRef<ToolImageRepeats> {
  return inject(repeatsKey, () => computed(() => new Map()), true)
}
