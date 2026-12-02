export interface JsonLine {
  text: string
  /** The line belongs to a key the guide points at (image params and model, queue and delivery) or to an image part of the user input. */
  hot: boolean
}

export interface BodyView {
  lines: JsonLine[]
  /** Short labels of the highlighted keys and image parts found, for the collapsed summary. */
  marks: string[]
}

const HOT_KEYS = new Set(['image_params', 'image_model', 'deliver', 'queue'])
const PARTS = 'parts'
// Uploads and inline images can carry megabytes of base64; the log shows only the head.
const MAX_STRING = 160

const pad = (depth: number) => '  '.repeat(depth)

// The client sends an image of the user message as { t: 'image', ... }: a stored key,
// inline data, or the attachment it quotes.
const isImagePart = (part: unknown): boolean =>
  typeof part === 'object' && part !== null && (part as { t?: unknown }).t === 'image'

const scalar = (value: unknown): string => {
  if (typeof value === 'string' && value.length > MAX_STRING) {
    return JSON.stringify(`${value.slice(0, MAX_STRING)}…（共 ${value.length} 字符）`)
  }
  return JSON.stringify(value) ?? 'null'
}

interface Walk {
  lines: JsonLine[]
  marks: string[]
}

interface Node {
  key?: string
  value: unknown
  hot: boolean
  /** Text after the node's last line: the comma between siblings. */
  trailing: string
}

function emit(walk: Walk, depth: number, { key, value, hot, trailing }: Node) {
  const head = pad(depth) + (key === undefined ? '' : `${JSON.stringify(key)}: `)
  const own = key !== undefined && HOT_KEYS.has(key)
  const lineHot = hot || own
  const isObject = typeof value === 'object' && value !== null
  if (own) walk.marks.push(isObject ? key : `${key}: ${String(value)}`)
  if (!isObject) {
    walk.lines.push({ text: head + scalar(value) + trailing, hot: lineHot })
    return
  }
  const isArray = Array.isArray(value)
  const entries: Array<[string | undefined, unknown]> = isArray
    ? value.map((child) => [undefined, child])
    : Object.entries(value)
  const [opening, closing] = isArray ? ['[', ']'] : ['{', '}']
  if (entries.length === 0) {
    walk.lines.push({ text: head + opening + closing + trailing, hot: lineHot })
    return
  }
  walk.lines.push({ text: head + opening, hot: lineHot })
  entries.forEach(([childKey, child], index) => {
    const imagePart = isArray && key === PARTS && isImagePart(child)
    if (imagePart) walk.marks.push('图片部分')
    emit(walk, depth + 1, {
      key: childKey,
      value: child,
      hot: lineHot || imagePart,
      trailing: index < entries.length - 1 ? ',' : '',
    })
  })
  walk.lines.push({ text: pad(depth) + closing + trailing, hot: lineHot })
}

/** Pretty-prints a request body as JSON lines, flagging the image-related ones. */
export function describeBody(body: unknown): BodyView {
  const walk: Walk = { lines: [], marks: [] }
  emit(walk, 0, { value: body, hot: false, trailing: '' })
  const counts = new Map<string, number>()
  for (const mark of walk.marks) counts.set(mark, (counts.get(mark) ?? 0) + 1)
  const marks = [...counts].map(([mark, n]) => (n > 1 ? `${mark} ×${n}` : mark))
  return { lines: walk.lines, marks }
}
