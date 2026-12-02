import type {
  NativeMessageNode,
  NativeMessagePart,
  NativeMessageRow,
  NativeTokenUsage,
} from '@/shared/types'
import type { ImageParams } from '@/shared/models/imageCapabilities'
import { formatAttachmentUri } from '@/shared/uri/resourceUri'
import type { DemoModel } from './catalog'
import type { StoredImage } from './files'

// History nodes in the server's stored-row shape (conversation/httpapi messages.go):
// image parts keep their durable key, canonical ref and origin key; the URL is signed
// on read.

export const imageRef = (nodeId: string, idx: number) => formatAttachmentUri({ node: nodeId, idx })

/** The key every copy of `image` shares, as the server forms it from a stored key. */
export const originKeyOf = (image: StoredImage) => `key:${image.key}`

/** A Read of an attachment: the original it scaled, and that original's origin key. */
export interface ReadSource {
  ref: string
  originKey: string
}

export const imagePart = (
  nodeId: string,
  idx: number,
  image: TurnImage,
  source?: ReadSource
): NativeMessagePart => ({
  t: 'image',
  key: image.key,
  mime: image.mime,
  ref: imageRef(nodeId, idx),
  ...(source ? { source_ref: source.ref } : {}),
  ...(image.quotedRef ? { quoted_ref: image.quotedRef } : {}),
  // A quote stores the original's key, so it merges with the original as the server's does.
  origin_key: source?.originKey ?? originKeyOf(image),
})

export const imageParts = (nodeId: string, images: StoredImage[], from = 0) =>
  images.map((image, i) => imagePart(nodeId, from + i, image))

export interface NodeOrigin {
  run?: string
  mode: 'chat' | 'agent'
  model: string
  agent?: string
  agent_name?: string
}

/** A user turn's image: a new one, or a quote of `quotedRef`, an image already in the conversation. */
export type TurnImage = StoredImage & { quotedRef?: string }

/** A file a user node carries; history can hold them, a client sends none. */
export interface StoredFile {
  key: string
  name: string
  mime: string
}

export interface Turn {
  text: string
  /** Stored ahead of the images, which are numbered after them (attachment:/<node>/<n> counts both). */
  files?: StoredFile[]
  images: TurnImage[]
  /** The images' refs in history, once the turn is a row. */
  refs?: string[]
}

const firstImageIdx = (turn: Turn) => turn.files?.length ?? 0

/** `turn` as stored in node `id`: its images carry that node's refs. */
export const withRefs = (id: string, turn: Turn): Turn => ({
  ...turn,
  refs: turn.images.map((_, i) => imageRef(id, firstImageIdx(turn) + i)),
})

export const userNode = (
  id: string,
  turn: Turn,
  opts: { clientId?: string; inboxSeq?: number; display?: Record<string, unknown> } = {}
): NativeMessageNode => ({
  id,
  role: 'user',
  parts: [
    ...(turn.text ? [{ t: 'text', text: turn.text }] : []),
    ...(turn.files ?? []).map((file) => ({ t: 'file', ...file })),
    ...turn.images.map((image, i) => imagePart(id, firstImageIdx(turn) + i, image)),
  ],
  ...(opts.clientId ? { client_id: opts.clientId } : {}),
  ...(opts.display ? { display: opts.display } : {}),
  view: {
    ...(opts.clientId ? { uid: opts.clientId } : {}),
    ...(opts.inboxSeq ? { inbox_seq: opts.inboxSeq } : {}),
  },
})

export const assistantNode = (
  id: string,
  parts: NativeMessagePart[],
  origin: NodeOrigin,
  opts: { usage?: NativeTokenUsage; display?: Record<string, unknown>; incomplete?: boolean } = {}
): NativeMessageNode => ({
  id,
  role: 'assistant',
  parts,
  origin,
  ...(opts.usage ? { usage: opts.usage } : {}),
  ...(opts.display ? { display: opts.display } : {}),
  ...(opts.incomplete ? { incomplete: true } : {}),
  view: { uid: id },
})

export const textPart = (text: string): NativeMessagePart => ({ t: 'text', text })

export const toolCallPart = (call: string, name: string, args: unknown): NativeMessagePart => ({
  t: 'tool_call',
  call,
  name,
  args: typeof args === 'string' ? args : JSON.stringify(args),
})

export const toolNode = (
  id: string,
  call: string,
  name: string,
  text: string,
  opts: { images?: StoredImage[]; source?: ReadSource; display?: Record<string, unknown> } = {}
): NativeMessageNode => ({
  id,
  role: 'tool',
  parts: [
    { t: 'tool_result', call, name, text },
    ...(opts.images ?? []).map((image, i) => imagePart(id, i, image, opts.source)),
  ],
  ...(opts.display ? { display: opts.display } : {}),
  view: {},
})

export const NO_IMAGE_MODEL =
  'no image generation model is configured for this run; ask the user to pick an image model in the session capabilities panel or agent settings'

/** The display of a generate_image failure the user resolves by choosing another image model. */
export const NEEDS_MODEL_DISPLAY = { image_gen: { needs_model: true } }

/** The prompt the image model reports it drew from `prompt`. */
export const revisedOf = (prompt: string) => `${prompt}，主体略偏左，前景留出呼吸感`

/** generate_image's result for `images`, stored in tool node `toolId`. */
export const generateResultText = (
  toolId: string,
  model: DemoModel,
  aspectRatio: string,
  revised: string,
  images: StoredImage[]
) =>
  [
    `Generated ${images.length} image(s) with ${model.name} (${model.key}).`,
    `Parameters: aspect_ratio=${aspectRatio}`,
    `Revised prompt: ${revised}`,
    'Images:',
    ...images.map((image, i) => `- ${imageRef(toolId, i)} (${image.mime})`),
    'These images show only in this tool card. To show one to the user, put ![](attachment:/<node_id>/<n>) on its own line in your reply; to examine one, Read its attachment:/ reference.',
  ].join('\n')

/** Read's result for the attachment `ref` (stored as `source`), seen through `scaled`. */
export const readAttachmentText = (ref: string, source: StoredImage, scaled: StoredImage) =>
  `Read image: ${ref} (${source.width}x${source.height} ${source.mime}, scaled to ${scaled.width}x${scaled.height} ${scaled.mime})`

/** The image_gen display of a generation with `params` that delivered `delivered` images. */
export const imageGenOf = (
  model: DemoModel,
  prompt: string,
  params: ImageParams | undefined,
  delivered: number
) => {
  const requested = params?.n ?? 1
  return {
    model: model.key,
    model_name: model.name,
    prompt,
    ...(params ? { params } : {}),
    ...(delivered < requested && delivered > 0 ? { requested_count: requested } : {}),
  }
}

// Output tokens a model bills per image; a model without an entry reports no tokens.
const IMAGE_TOKENS: Partial<Record<string, number>> = { 'gpt-image': 1056, 'gemini-image': 1290 }

const tokensOf = (text: string) => Math.ceil([...text].length * 1.4)

/** What a call by `model` reports for writing `parts` after reading the branch's first `rows` rows. */
export const callUsage = (
  rows: number,
  model: string,
  parts: NativeMessagePart[]
): NativeTokenUsage => {
  const input = 18_000 + rows * 160
  const output = parts.reduce(
    (sum, part) =>
      sum +
      (part.t === 'image' ? (IMAGE_TOKENS[model] ?? 0) : tokensOf(part.text ?? part.args ?? '')),
    0
  )
  const images = parts.filter((part) => part.t === 'image').length
  return {
    input,
    // The history it read comes mostly from the cache.
    cache_read: Math.floor(input * 0.82),
    output,
    total: input + output,
    ...(images ? { generated_images: images } : {}),
  }
}

/** What a pure-image call reports: it reads only its prompt and its `references` images. */
export const imageUsage = (model: string, images: number, references: number): NativeTokenUsage => {
  const perImage = IMAGE_TOKENS[model]
  if (!perImage) return { generated_images: images }
  const input = 48 + references * 258
  return {
    input,
    output: perImage * images,
    total: input + perImage * images,
    generated_images: images,
  }
}

/** The text a row shows in the conversation list. */
export const previewOf = (row: NativeMessageRow | undefined): string => {
  const parts = row?.node.parts ?? []
  const text = parts
    .filter((p) => p.t === 'text')
    .map((p) => p.text ?? '')
    .join('')
    .trim()
  if (text) return text
  return parts.some((p) => p.t === 'image') ? '[图片]' : ''
}
