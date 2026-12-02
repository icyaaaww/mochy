import type { NativeTokenUsage } from '@/shared/types'
import type { ImageParams } from '@/shared/models/imageCapabilities'
import type { DemoFault } from '../protocol'
import { findModel, type DemoModel } from './catalog'
import type { RunKind } from './config'
import type { StoredImage } from './files'
import { custom, exitImage, imageContent, toolResult } from './events'
import { paintBatch, paintOne } from './images'
import {
  NO_IMAGE_MODEL,
  NEEDS_MODEL_DISPLAY,
  assistantNode,
  callUsage,
  generateResultText,
  imageGenOf,
  imageParts,
  imageRef,
  imageUsage,
  originKeyOf,
  readAttachmentText,
  revisedOf,
  textPart,
  toolCallPart,
  toolNode,
  type NodeOrigin,
  type Turn,
} from './nodes'
import { NO_IMAGE_MODEL_REPLY, replyText, followUpText, shortText } from './replies'
import { RunFailure, type RunContext, type RunScript } from './runs'

// How each kind of run unfolds over time, event by event, in the shapes the server
// streams (run/sse, run/app/loop/media.go, tools/app/generate_image.go).
const GENERATE_MS = 3000
const SLOW_MS = 15000
const FAIL_AFTER_MS = 2000
// How long after its first picture a multimodal reply sends its second.
const LATER_IMAGE_MS = 1400
const UPSTREAM_ERROR = '上游返回 503：图片服务繁忙，请稍后重试'

const lastTurn = (ctx: RunContext): Turn => ctx.turns.at(-1) ?? { text: '', images: [] }

const modelOf = (ctx: RunContext) => {
  const model = findModel(ctx.config.model)
  if (!model) throw new RunFailure(`unknown model ${ctx.config.model}`, 'invalid_request')
  return model
}

const origin = (ctx: RunContext): NodeOrigin => ({
  run: ctx.run.id,
  mode: ctx.config.mode,
  model: ctx.config.model,
  ...(ctx.config.agentId ? { agent: ctx.config.agentId, agent_name: ctx.config.agentName } : {}),
})

/** The index of a batch of `count` that `fault` keeps from arriving: one of two or more. */
const skipOf = (fault: DemoFault, count: number) =>
  fault === 'partial' && count >= 2 ? count - 1 : undefined

async function streamText(ctx: RunContext, id: string, text: string) {
  let shown = ''
  ctx.run.draft = () => (shown ? assistantNode(id, [textPart(shown)], origin(ctx)) : undefined)
  ctx.emit({ type: 'TEXT_MESSAGE_START', messageId: id, role: 'assistant' })
  const chars = [...text]
  for (let i = 0; i < chars.length; i += 3) {
    const delta = chars.slice(i, i + 3).join('')
    shown += delta
    ctx.emit({ type: 'TEXT_MESSAGE_CONTENT', messageId: id, delta })
    await ctx.wait(45)
  }
  ctx.emit({ type: 'TEXT_MESSAGE_END', messageId: id })
}

async function streamToolCall(
  ctx: RunContext,
  parent: string,
  call: string,
  name: string,
  args: Record<string, unknown>
) {
  ctx.emit({
    type: 'TOOL_CALL_START',
    toolCallId: call,
    toolCallName: name,
    parentMessageId: parent,
  })
  const json = JSON.stringify(args)
  for (let i = 0; i < json.length; i += 14) {
    ctx.emit({ type: 'TOOL_CALL_ARGS', toolCallId: call, delta: json.slice(i, i + 14) })
    await ctx.wait(60)
  }
  ctx.emit({ type: 'TOOL_CALL_END', toolCallId: call })
}

/**
 * Streams reply `id`'s images one by one, `gap` ms apart; under 'drop' the connection drops
 * after the first.
 */
const emitImages = async (
  ctx: RunContext,
  id: string,
  images: StoredImage[],
  fault: DemoFault,
  gap = 160
) => {
  for (const [i, image] of images.entries()) {
    if (i > 0) await ctx.wait(gap)
    ctx.emit(imageContent(id, exitImage(ctx.files, id, i, image)))
    if (i === 0 && fault === 'drop') ctx.dropStreams()
  }
}

/** Under 'unsigned' the first image's link cannot be signed: it keeps its identity, not a URL. */
const applySigningFault = (ctx: RunContext, images: StoredImage[], fault: DemoFault) => {
  const [first] = images
  if (first && fault === 'unsigned') ctx.files.refuseSigning(first.key)
}

const finishCall = (ctx: RunContext, id: string, usage: NativeTokenUsage) =>
  ctx.emit(custom('message_usage', { message_id: id, usage }))

/** One model call that answers in text. */
async function answer(ctx: RunContext, text: string) {
  const id = ctx.nodeId()
  await ctx.wait(600)
  await streamText(ctx, id, text)
  const parts = [textPart(text)]
  const usage = callUsage(ctx.pathLength(), ctx.config.model, parts)
  finishCall(ctx, id, usage)
  ctx.commit(assistantNode(id, parts, origin(ctx), { usage }))
}

/**
 * Generates the configured batch into reply `id`, under the fault taken now. `lead` is the
 * text a multimodal model wrote first; without one the reply is a pure-image model's,
 * which writes no text and reads only its prompt.
 */
async function deliverImages(ctx: RunContext, id: string, lead?: string) {
  const turn = lastTurn(ctx)
  const model = modelOf(ctx)
  const params = ctx.config.imageParams
  // A multimodal model takes no image count; asked for two, it draws a second one later.
  const count = lead && /两张/.test(turn.text) ? 2 : (params?.n ?? 1)
  const fault = ctx.takeFault()
  if (fault === 'fail') {
    await ctx.wait(FAIL_AFTER_MS)
    throw new RunFailure(UPSTREAM_ERROR)
  }
  // A multimodal model spent part of the time writing its lead.
  await ctx.wait(fault === 'slow' ? SLOW_MS : lead ? GENERATE_MS / 2 : GENERATE_MS)
  const images = await paintBatch(ctx.files, {
    prompt: turn.text,
    params,
    count,
    skip: skipOf(fault, count),
    variant: ctx.variant,
  })
  ctx.check()
  applySigningFault(ctx, images, fault)
  await emitImages(ctx, id, images, fault, lead ? LATER_IMAGE_MS : undefined)
  const imageGen = {
    ...imageGenOf(model, turn.text, params, images.length),
    ...(lead ? {} : { pure_image: true }),
  }
  ctx.emit(custom('message_display', { message_id: id, image_gen: imageGen }))
  const parts = [...(lead ? [textPart(lead)] : []), ...imageParts(id, images)]
  const usage = lead
    ? callUsage(ctx.pathLength(), model.key, parts)
    : imageUsage(model.key, images.length, turn.images.length)
  finishCall(ctx, id, usage)
  ctx.commit(assistantNode(id, parts, origin(ctx), { usage, display: { image_gen: imageGen } }))
}

const pureImage: RunScript = (ctx) => deliverImages(ctx, ctx.nodeId())

const multimodal: RunScript = async (ctx) => {
  const id = ctx.nodeId()
  const lead = `按「${shortText(lastTurn(ctx).text)}」画了一张，再配一句文案：\n\n> 慢一点也没关系，光会自己找到你。`
  await ctx.wait(700)
  await streamText(ctx, id, lead)
  await deliverImages(ctx, id, lead)
}

const text: RunScript = async (ctx) => {
  await answer(ctx, replyText(ctx.turns))
  // A turn queued for the next model call makes one more call in this run.
  for (let items = ctx.pendingRound(); items.length; items = ctx.pendingRound())
    await answer(ctx, followUpText(items.map((it) => it.turn)))
}

const ratioFor = (prompt: string, model: DemoModel) => {
  const ratios = model.official_image_capabilities?.aspect_ratios ?? []
  const asked = /(\d+)\s*[:：]\s*(\d+)/.exec(prompt)
  const wanted = asked
    ? `${asked[1]}:${asked[2]}`
    : /横/.test(prompt)
      ? '16:9'
      : /竖/.test(prompt)
        ? '9:16'
        : '1:1'
  return ratios.includes(wanted) ? wanted : (ratios[0] ?? '1:1')
}

// The last call answers what it was told on the way too: turns delivered at its boundaries.
const closing = (heard: Turn[], text: string) =>
  heard.length ? `${followUpText(heard)}\n\n${text}` : text

/** Settles a generate_image call that produced nothing, and says so. */
async function failTool(
  ctx: RunContext,
  call: string,
  toolId: string,
  error: string,
  reply: string,
  display?: Record<string, unknown>
) {
  const result = JSON.stringify({ error })
  ctx.emit(toolResult(toolId, call, result, { display }))
  ctx.commit(toolNode(toolId, call, 'generate_image', result, { display }))
  const heard = ctx.nextRound().map((it) => it.turn)
  await answer(ctx, closing(heard, reply))
}

async function drawWithTool(ctx: RunContext, turn: Turn) {
  const imageModel = findModel(ctx.config.imageModel)
  // Told to draw straight away, the model calls the tool without a word first: the call
  // is its message's only part.
  const intro = /直接画/.test(turn.text)
    ? ''
    : imageModel
      ? `好的，我用 ${imageModel.name} 来画。`
      : '好的，我来调用画图工具。'
  const lead = ctx.nodeId()
  await ctx.wait(600)
  if (intro) await streamText(ctx, lead, intro)
  const ratio = imageModel ? ratioFor(turn.text, imageModel) : '1:1'
  const prompt = `${turn.text.trim() || '一幅安静的风景'}，细节丰富，光线柔和`
  const args = {
    prompt,
    aspect_ratio: ratio,
    ...(turn.refs?.length ? { reference_images: turn.refs } : {}),
  }
  const call = ctx.nodeId('call')
  await streamToolCall(ctx, lead, call, 'generate_image', args)
  const leadParts = [
    ...(intro ? [textPart(intro)] : []),
    toolCallPart(call, 'generate_image', args),
  ]
  const leadUsage = callUsage(ctx.pathLength(), ctx.config.model, leadParts)
  finishCall(ctx, lead, leadUsage)
  ctx.commit(assistantNode(lead, leadParts, origin(ctx), { usage: leadUsage }))
  const toolId = ctx.nodeId('tool')
  ctx.run.draft = () => toolNode(toolId, call, 'generate_image', 'Tool execution was cancelled.')
  if (!imageModel) {
    await ctx.wait(400)
    return failTool(ctx, call, toolId, NO_IMAGE_MODEL, NO_IMAGE_MODEL_REPLY, NEEDS_MODEL_DISPLAY)
  }
  const fault = ctx.takeFault()
  await ctx.wait(fault === 'slow' ? SLOW_MS : fault === 'fail' ? FAIL_AFTER_MS : GENERATE_MS)
  if (fault === 'fail')
    return failTool(
      ctx,
      call,
      toolId,
      `image model "${imageModel.key}" returned no images: ${UPSTREAM_ERROR}`,
      `${imageModel.name} 这次没有返回图片（上游服务繁忙），稍后再让我试一次吧。`
    )
  // The call asks for one image, so it arrives whole even when a batch would lose one.
  const params: ImageParams = { aspect_ratio: ratio }
  const batch = {
    prompt,
    params,
    count: 1,
    variant: ctx.variant,
  }
  const images = await paintBatch(ctx.files, { ...batch, skip: skipOf(fault, batch.count) })
  ctx.check()
  const [first] = images
  if (!first) throw new RunFailure('the image model returned no images')
  const revised = revisedOf(prompt)
  const imageGen = {
    ...imageGenOf(imageModel, prompt, params, images.length),
    revised_prompt: revised,
  }
  const result = generateResultText(toolId, imageModel, ratio, revised, images)
  applySigningFault(ctx, images, fault)
  ctx.emit(
    toolResult(toolId, call, result, {
      images: images.map((image, i) => exitImage(ctx.files, toolId, i, image)),
      display: { image_gen: imageGen },
    })
  )
  if (fault === 'drop') ctx.dropStreams()
  ctx.commit(
    toolNode(toolId, call, 'generate_image', result, { images, display: { image_gen: imageGen } })
  )

  // The next call looks at what it made: a Read of its attachment gives a scaled copy.
  const heard = ctx.nextRound().map((it) => it.turn)
  const look = ctx.nodeId()
  const ref = imageRef(toolId, 0)
  const source = { ref, originKey: originKeyOf(first) }
  const lookCall = ctx.nodeId('call')
  await ctx.wait(700)
  await streamToolCall(ctx, look, lookCall, 'Read', { file_path: ref })
  const lookParts = [toolCallPart(lookCall, 'Read', { file_path: ref })]
  const lookUsage = callUsage(ctx.pathLength(), ctx.config.model, lookParts)
  finishCall(ctx, look, lookUsage)
  ctx.commit(assistantNode(look, lookParts, origin(ctx), { usage: lookUsage }))
  const lookId = ctx.nodeId('tool')
  ctx.run.draft = () => toolNode(lookId, lookCall, 'Read', 'Tool execution was cancelled.')
  await ctx.wait(900)
  const scaled = await paintOne(ctx.files, {
    ...batch,
    pick: 0,
    mime: 'image/jpeg',
    size: 512,
    dir: 'images/scaled',
  })
  ctx.check()
  const viewed = readAttachmentText(ref, first, scaled)
  ctx.emit(
    toolResult(lookId, lookCall, viewed, {
      images: [exitImage(ctx.files, lookId, 0, scaled, source)],
    })
  )
  ctx.commit(toolNode(lookId, lookCall, 'Read', viewed, { images: [scaled], source }))

  // The picture shows to the user only where the reply writes its reference.
  heard.push(...ctx.nextRound().map((it) => it.turn))
  await answer(ctx, closing(heard, presentText(ratio, ref, imageRef(lookId, 0))))
}

/** The reply that shows generated `original` at top level and its Read copy `preview` in a quote. */
const presentText = (ratio: string, original: string, preview: string) =>
  [
    `画好了，按 ${ratio} 出的图：`,
    `![](${original})`,
    '我也用 Read 看过一遍，构图没问题。想换色调或构图，直接告诉我。',
    `> 检查时看的缩放预览：![](${preview})`,
  ].join('\n\n')

const agent: RunScript = async (ctx) => {
  if (ctx.config.tools.includes('image')) await drawWithTool(ctx, lastTurn(ctx))
  else await answer(ctx, replyText(ctx.turns))
  for (let items = ctx.pendingRound(); items.length; items = ctx.pendingRound())
    await answer(ctx, followUpText(items.map((it) => it.turn)))
}

export const SCRIPTS: Record<RunKind, RunScript> = {
  'pure-image': pureImage,
  multimodal,
  text,
  agent,
}
