import type { Turn } from './nodes'

// The simulated text model's replies: fixed copy picked by the prompt, so the same
// message always gets the same answer.
export const shortText = (text: string, max = 18) => {
  const runes = [...text.replace(/\s+/g, ' ').trim()]
  return runes.length > max ? `${runes.slice(0, max).join('')}…` : runes.join('')
}

const pick = <T>(items: readonly T[], seed: string): T => {
  let hash = 0
  for (const ch of seed) hash = (hash * 31 + ch.charCodeAt(0)) >>> 0
  return items[hash % items.length] as T
}

const BODIES = [
  (topic: string) =>
    `关于「${topic}」，可以从三个方面把画面描述清楚：\n\n1. **主体**：画什么、在做什么；\n2. **环境**：时间、天气和光线；\n3. **风格**：水彩、胶片、插画或 3D。\n\n想直接出图的话，把模型换成 GPT Image 或 Imagen 就行。`,
  (topic: string) =>
    `好的。如果要拿去画图，可以这样写：\n\n> ${topic}，黄昏侧光，浅景深，胶片质感\n\n选一个画图模型发送这段描述，就能得到图片。`,
  (topic: string) =>
    `「${topic}」这个方向不错。建议先出 2 到 4 张小图挑一张，再在灯箱里点「引作参考图」，基于它继续细化。`,
]

const imagesNote = (turns: Turn[]) => {
  const images = turns.reduce((n, t) => n + t.images.length, 0)
  return images ? `看到了你发来的 ${images} 张图片。` : ''
}

/** The reply to the turns a run answers. */
export function replyText(turns: Turn[]): string {
  const text = turns
    .map((t) => t.text)
    .join(' ')
    .trim()
  const topic = shortText(text) || '这张图'
  const lead = [
    turns.length > 1 ? `你连着发了 ${turns.length} 条消息，我一起回复。` : '',
    imagesNote(turns),
  ].join('')
  const body = pick(BODIES, text)(topic)
  return lead ? `${lead}\n\n${body}` : body
}

/** The reply after generate_image failed because the run has no image model. */
export const NO_IMAGE_MODEL_REPLY =
  '这次没能画：当前没有选择画图模型。请在会话面板的「能力」里打开「画图」并选一个画图模型，再让我画一次。'

/** The reply to turns delivered into a run that was already answering. */
export function followUpText(turns: Turn[]): string {
  const topic = turns
    .map((t) => shortText(t.text))
    .filter(Boolean)
    .join('」「')
  return `${imagesNote(turns)}收到你补充的「${topic || '图片'}」，我按这个继续。`
}
