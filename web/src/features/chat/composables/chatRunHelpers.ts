import type { WorkMode } from '@/features/agent/types'
import type { ImageAttachment, LocalRunTiming, Message, QueuedInput } from '@/features/chat/types'
import { isPureImageModel, type ModelCapabilityLike } from '@/shared/models/imageCapabilities'
import type { NativeAgentSelection, TurnInputContentPart } from '@/shared/types'

export const selectionMode = (selection?: NativeAgentSelection): WorkMode | undefined =>
  selection ? (selection.chat ? 'chat' : 'agent') : undefined

export const selectionPresetId = (selection?: NativeAgentSelection): string | undefined =>
  selection?.kind === 'preset' && !selection.chat ? selection.presetId : undefined

export const selectionModel = (selection?: NativeAgentSelection): string | undefined =>
  selection?.kind === 'preset' ? selection.overrides.model : selection?.model

export const createOptimisticUserMessage = (
  conversationId: string,
  normalizedText: string,
  attachments: ImageAttachment[],
  model?: string
): Message => ({
  id: Date.now().toString(),
  conversationId,
  role: 'user',
  content: normalizedText,
  inputText: normalizedText,
  attachments: attachments.length > 0 ? attachments : undefined,
  timestamp: Date.now(),
  status: 'sending',
  model,
})

// The images in the order the composer holds them: a quote by what it quotes, an
// upload by its stored key, anything else by its bytes.
const imagePart = (attachment: ImageAttachment): TurnInputContentPart =>
  attachment.quotedRef
    ? { type: 'image_quote', quotedRef: attachment.quotedRef, mimeType: attachment.mimeType }
    : attachment.s3Key
      ? { type: 's3_key', s3Key: attachment.s3Key, mimeType: attachment.mimeType }
      : { type: 'binary', mimeType: attachment.mimeType, data: attachment.data }

export const buildRunInputContent = (
  text: string,
  attachments: ImageAttachment[]
): TurnInputContentPart[] => [
  ...(text.trim() ? [{ type: 'text' as const, text: text.trim() }] : []),
  ...attachments.map(imagePart),
]

export const runActivityKindForModel = (
  model: ModelCapabilityLike | null | undefined
): LocalRunTiming['activityKind'] => (isPureImageModel(model) ? 'image' : undefined)

export const buildQueueOptions = (
  selection: NativeAgentSelection | undefined,
  modelObj: ModelCapabilityLike | null | undefined
) => {
  const deliver: QueuedInput['deliver'] = isPureImageModel(modelObj) ? 'run_end' : 'next_call'
  return {
    agent: selection,
    queueOpts: {
      model: selectionModel(selection),
      imageParams: selection?.imageParams,
      agent: selection,
      deliver,
    },
  }
}
