import type { NativeMessageNode, NativeMessagePart } from '@/shared/types'
import type { ImageParams } from '@/shared/models/imageCapabilities'
import { DEMO_CONVERSATIONS } from '../protocol'
import { PRESET_ID, findModel, type DemoModel } from './catalog'
import type { RunConfig } from './config'
import type { Conversations } from './conversations'
import type { FileStore, StoredImage } from './files'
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
  userNode,
  type NodeOrigin,
  type StoredFile,
} from './nodes'
import { NO_IMAGE_MODEL_REPLY } from './replies'

// The conversations the guide opens, as stored history. Each is a tree with one
// branch whose id is the conversation's.

// Seeds draw only with catalog models.
const catalogModel = (key: string) => findModel(key) as DemoModel
const GPT = catalogModel('gpt-image')
const IMAGEN = catalogModel('imagen')
const GEMINI = catalogModel('gemini-image')

interface SeedDeps {
  convos: Conversations
  files: FileStore
  configs: Map<string, RunConfig>
}

function conversation(deps: SeedDeps, id: string, title: string, minutesAgo: number) {
  let at = Date.now() - minutesAgo * 60_000
  const branch = deps.convos.createTree(id, title, new Date(at).toISOString())
  const append = (node: NativeMessageNode) => {
    at += 40_000
    return deps.convos.append(branch, node, new Date(at).toISOString())
  }
  const finish = (run: string, config: RunConfig) => {
    branch.latestRun = {
      run_id: run,
      session_id: id,
      status: 'succeeded',
      final_message_id: branch.head,
    }
    branch.readUpTo = branch.head
    deps.configs.set(id, config)
  }
  return {
    user: (node: string, text: string, images: StoredImage[] = [], files: StoredFile[] = []) =>
      append(userNode(node, { text, files, images }, { clientId: node })),
    /** A model call's row, with the usage the call reports for writing `parts`. */
    reply: (
      node: string,
      parts: NativeMessagePart[],
      origin: NodeOrigin,
      display?: Record<string, unknown>
    ) =>
      append(
        assistantNode(node, parts, origin, {
          usage: callUsage(deps.convos.path(branch).length, origin.model, parts),
          ...(display ? { display } : {}),
        })
      ),
    append,
    finish,
  }
}

const chatOrigin = (run: string, model: string): NodeOrigin => ({ run, mode: 'chat', model })

interface Drawn {
  model: DemoModel
  prompt: string
  params: ImageParams
  images: StoredImage[]
  references?: number
}

/** A pure-image model's reply row in run `run`. */
const pureImageReply = (id: string, run: string, drawn: Drawn) =>
  assistantNode(id, imageParts(id, drawn.images), chatOrigin(run, drawn.model.key), {
    usage: imageUsage(drawn.model.key, drawn.images.length, drawn.references ?? 0),
    display: {
      image_gen: {
        ...imageGenOf(drawn.model, drawn.prompt, drawn.params, drawn.images.length),
        pure_image: true,
      },
    },
  })

async function seedDraw(deps: SeedDeps) {
  const { id, title } = DEMO_CONVERSATIONS.draw
  const c = conversation(deps, id, title, 60)
  const prompt = '一只在窗台上晒太阳的橘猫，水彩风格'
  const params = { aspect_ratio: '1:1' }
  const images = await paintBatch(deps.files, { prompt, params, count: 1 })
  c.user('seed-draw-u1', prompt)
  c.append(pureImageReply('seed-draw-a1', 'seed-run-draw', { model: GPT, prompt, params, images }))
  c.finish('seed-run-draw', { mode: 'chat', model: GPT.key, tools: [], imageParams: params })
}

async function seedHistory(deps: SeedDeps) {
  const { id, title } = DEMO_CONVERSATIONS.history
  const c = conversation(deps, id, title, 120)
  const run = 'seed-run-history'
  const paint = (prompt: string, params: ImageParams, count: number, extra = {}) =>
    paintBatch(deps.files, { prompt, params, count, ...extra })

  const neon = '雨夜霓虹街道，赛博朋克，四种不同构图'
  const grid = { aspect_ratio: '1:1', n: 4 }
  const photos = [
    ...(await paintBatch(deps.files, {
      prompt: '窗台上的橘猫，手机随手拍',
      params: { aspect_ratio: '4:3' },
      count: 1,
      mime: 'image/jpeg',
      dir: 'images/uploaded',
    })),
    ...(await paintBatch(deps.files, {
      prompt: '街角的霓虹灯牌特写',
      params: { aspect_ratio: '3:4' },
      count: 1,
      mime: 'image/jpeg',
      dir: 'images/uploaded',
    })),
  ]
  const poster = '把这两张合成一张海报，保留猫和霓虹'
  const posterParams = { aspect_ratio: '2:3' }
  const angles = '雨夜霓虹街道里的橘猫，四个不同角度'
  const wallpaper = '霓虹雨夜里的橘猫，竖版手机壁纸'
  const wallParams = { aspect_ratio: '9:16', resolution: '2K' }
  const breakfast = '画一张周末早餐的插画，并配一句文案'
  const breakfastParams = { aspect_ratio: '1:1' }
  const [neonImages, posterImages, angleImages, wallImages, breakfastImages] = await Promise.all([
    paint(neon, grid, 4),
    paint(poster, posterParams, 1),
    paint(angles, grid, 4, { skip: 3 }),
    paint(wallpaper, wallParams, 1),
    paint(breakfast, breakfastParams, 1),
  ])

  c.user('seed-h-u1', '帮我想三个适合做头像的画面主题')
  c.reply(
    'seed-h-a1',
    [
      textPart(
        '可以试试这三个方向：\n\n1. **窗边的猫**：午后阳光，暖色调，温柔一点；\n2. **雨夜霓虹**：赛博朋克街景，冷暖对比强，辨识度高；\n3. **山间晨雾**：大面积留白，安静、干净。\n\n选好后切到画图模型，直接描述画面就能出图。'
      ),
    ],
    chatOrigin(run, 'claude')
  )
  c.user('seed-h-u2', neon)
  c.append(
    pureImageReply('seed-h-a2', run, { model: GPT, prompt: neon, params: grid, images: neonImages })
  )
  // A file sent ahead of the photos takes attachment 0: the photos are /1 and /2.
  const brief = await deps.files.put(
    new Blob(['海报尺寸 60×90 cm，留出顶部标题区'], { type: 'text/plain' }),
    'text/plain',
    'uploads',
    '海报要求.txt'
  )
  c.user('seed-h-u3', poster, photos, [{ key: brief.key, name: '海报要求.txt', mime: brief.mime }])
  c.append(
    pureImageReply('seed-h-a3', run, {
      model: GPT,
      prompt: poster,
      params: posterParams,
      images: posterImages,
      references: photos.length,
    })
  )
  c.user('seed-h-u4', angles)
  c.append(
    pureImageReply('seed-h-a4', run, {
      model: GPT,
      prompt: angles,
      params: grid,
      images: angleImages,
    })
  )
  c.user('seed-h-u5', wallpaper)
  c.append(
    pureImageReply('seed-h-a5', run, {
      model: IMAGEN,
      prompt: wallpaper,
      params: wallParams,
      images: wallImages,
    })
  )
  for (const image of wallImages) deps.files.expire(image.key)
  c.user('seed-h-u6', breakfast)
  c.reply(
    'seed-h-a6',
    [
      textPart('给你一份周末早餐：\n\n> 慢一点也没关系，光会自己找到你。'),
      ...imageParts('seed-h-a6', breakfastImages),
    ],
    chatOrigin(run, GEMINI.key),
    { image_gen: imageGenOf(GEMINI, breakfast, breakfastParams, breakfastImages.length) }
  )
  c.finish(run, { mode: 'chat', model: GEMINI.key, tools: [] })
}

async function seedAgent(deps: SeedDeps) {
  const { id, title } = DEMO_CONVERSATIONS.agent
  const c = conversation(deps, id, title, 180)
  const first: NodeOrigin = {
    run: 'seed-run-agent-1',
    mode: 'agent',
    model: 'claude',
    agent: PRESET_ID,
    agent_name: '画图助手',
  }
  const second: NodeOrigin = { run: 'seed-run-agent-2', mode: 'agent', model: 'claude' }
  const prompt = '山间湖泊的日出，细节丰富，光线柔和'
  const ratio = '16:9'
  const params = { aspect_ratio: ratio }
  const batch = { prompt, params, count: 1 }
  const [lake, scaled, sketch] = await Promise.all([
    paintOne(deps.files, batch),
    paintOne(deps.files, { ...batch, mime: 'image/jpeg', size: 512, dir: 'images/scaled' }),
    paintOne(deps.files, {
      prompt: '湖泊构图草图，铅笔线稿',
      params: { aspect_ratio: '4:3' },
      count: 1,
      size: 640,
      mime: 'image/png',
      dir: 'workspace',
    }),
  ])
  // The Read thumbnail's link has expired: it shows 已过期 and opens the lightbox in its
  // expired state, which an expired cell of a chat grid does not.
  deps.files.expire(sketch.key)
  const lakeRef = imageRef('seed-a-t1', 0)
  const revised = revisedOf(prompt)

  c.user('seed-a-u1', '画一张山间湖泊的日出，再帮我检查一下构图')
  c.reply(
    'seed-a-a1',
    [
      textPart(`好的，我用 ${GPT.name} 来画。`),
      toolCallPart('seed-call-gen', 'generate_image', { prompt, aspect_ratio: ratio }),
    ],
    first
  )
  c.append(
    toolNode(
      'seed-a-t1',
      'seed-call-gen',
      'generate_image',
      generateResultText('seed-a-t1', GPT, ratio, revised, [lake]),
      {
        images: [lake],
        display: {
          image_gen: { ...imageGenOf(GPT, prompt, params, 1), revised_prompt: revised },
        },
      }
    )
  )
  c.reply('seed-a-a2', [toolCallPart('seed-call-look', 'Read', { file_path: lakeRef })], first)
  c.append(
    toolNode('seed-a-t2', 'seed-call-look', 'Read', readAttachmentText(lakeRef, lake, scaled), {
      images: [scaled],
      source: { ref: lakeRef, originKey: originKeyOf(lake) },
    })
  )
  c.reply(
    'seed-a-a3',
    [toolCallPart('seed-call-read', 'Read', { file_path: '/workspace/reference/sketch.png' })],
    first
  )
  c.append(
    toolNode(
      'seed-a-t3',
      'seed-call-read',
      'Read',
      `Read image: /workspace/reference/sketch.png (${sketch.width}x${sketch.height}, 86.4KB)`,
      { images: [sketch] }
    )
  )
  c.reply(
    'seed-a-a4',
    [textPart('画好了。成图和你的参考图 sketch.png 我都看过了，想调整色调或构图，直接告诉我。')],
    first
  )
  c.user('seed-a-u2', '再画一张夜景版本')
  c.reply(
    'seed-a-a5',
    [
      textPart('好的，我来调用画图工具。'),
      toolCallPart('seed-call-night', 'generate_image', {
        prompt: '山间湖泊的夜景，星空倒映在湖面，细节丰富，光线柔和',
        aspect_ratio: '1:1',
      }),
    ],
    second
  )
  c.append(
    toolNode(
      'seed-a-t5',
      'seed-call-night',
      'generate_image',
      JSON.stringify({ error: NO_IMAGE_MODEL }),
      { display: NEEDS_MODEL_DISPLAY }
    )
  )
  c.reply('seed-a-a6', [textPart(NO_IMAGE_MODEL_REPLY)], second)
  c.finish('seed-run-agent-2', { mode: 'agent', model: 'claude', tools: ['web', 'runner'] })
}

/** Paints and stores every seeded conversation. */
export const seedConversations = (deps: SeedDeps) =>
  Promise.all([seedDraw(deps), seedHistory(deps), seedAgent(deps)])
