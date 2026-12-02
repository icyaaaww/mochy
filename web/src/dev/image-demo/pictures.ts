// Sample pictures for the demo's simulated image model. Nothing in the demo depends on what a
// picture shows, so each one is a seeded gradient with a soft glow and a horizon: pictures of one
// batch differ, brightness varies by prompt, and the same request always paints the same bytes.

export interface PaintRequest {
  prompt: string
  /** 'W:H' such as '1:1', '16:9', '9:16', '3:2', '2:3', '4:3', '3:4', '21:9'; default '1:1'. Unknown or malformed values fall back to '1:1'. */
  aspectRatio?: string
  /** 0-based position in the batch, and the batch size. */
  index: number
  total: number
  /** Paint the subject on a transparent background (background: transparent). */
  transparent?: boolean
  /** Output type; default 'image/png' when transparent, else 'image/jpeg'. */
  mime?: 'image/png' | 'image/jpeg' | 'image/webp'
  /** Long side in pixels; default 1024. */
  size?: number
}

export interface Painted {
  blob: Blob
  mime: string
  width: number
  height: number
}

type Ctx2D = CanvasRenderingContext2D
type Rand = () => number

interface Look {
  hue: number
  sat: number
  light: number
  rand: Rand
}

const QUALITY = 0.9

/** Picture colours are computed: hue in degrees, saturation and lightness in percent. */
const tint = (h: number, s: number, l: number, a = 1) =>
  `hsl(${(((h % 360) + 360) % 360).toFixed(1)} ${s.toFixed(1)}% ${l.toFixed(1)}% / ${a.toFixed(3)})`

function hashText(text: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

function random(seed: number): Rand {
  let a = seed
  return () => {
    a = (a + 0x6d2b79f5) | 0
    let t = Math.imul(a ^ (a >>> 15), 1 | a)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const between = (rand: Rand, lo: number, hi: number) => lo + rand() * (hi - lo)

function parseRatio(value: string | undefined): [number, number] {
  const m = /^\s*(\d+(?:\.\d+)?)\s*:\s*(\d+(?:\.\d+)?)\s*$/.exec(value ?? '')
  const w = Number(m?.[1])
  const h = Number(m?.[2])
  return w > 0 && h > 0 ? [w, h] : [1, 1]
}

/** The prompt picks the colours and a dark, middle or bright band; the index turns the hue and moves the shapes. */
function lookOf(prompt: string, index: number): Look {
  const style = random(hashText(prompt))
  const band = [18, 44, 70][Math.floor(style() * 3)] ?? 44
  return {
    hue: style() * 360 + index * 67,
    sat: between(style, 40, 75),
    light: band + style() * 10,
    rand: random(hashText(`${prompt}\u0000${index}`)),
  }
}

/** A tilted three-stop gradient, a large soft glow, and a darker ground below a soft horizon. */
function drawPicture(ctx: Ctx2D, w: number, h: number, { hue, sat, light, rand }: Look) {
  const sky = ctx.createLinearGradient(between(rand, 0, w), 0, between(rand, 0, w), h)
  sky.addColorStop(0, tint(hue, sat, light + 14))
  sky.addColorStop(0.55, tint(hue + 35, sat, light))
  sky.addColorStop(1, tint(hue + 80, sat * 0.8, light - 12))
  ctx.fillStyle = sky
  ctx.fillRect(0, 0, w, h)

  const x = between(rand, 0.2, 0.8) * w
  const y = between(rand, 0.15, 0.5) * h
  const r = between(rand, 0.25, 0.45) * Math.max(w, h)
  const glow = ctx.createRadialGradient(x, y, 0, x, y, r)
  glow.addColorStop(0, tint(hue - 40, 90, Math.min(light + 26, 96), 0.7))
  glow.addColorStop(1, tint(hue - 40, 90, Math.min(light + 26, 96), 0))
  ctx.fillStyle = glow
  ctx.fillRect(0, 0, w, h)

  const top = between(rand, 0.55, 0.73) * h
  const ground = ctx.createLinearGradient(0, top, 0, h)
  const colour = (a: number) => tint(hue + 160, sat * 0.6, Math.max(light - 22, 4), a)
  ground.addColorStop(0, colour(0))
  ground.addColorStop(0.12, colour(0.8))
  ground.addColorStop(1, colour(0.95))
  ctx.fillStyle = ground
  ctx.fillRect(0, top, w, h - top)
}

/** The centred square that multi-image grids crop to (object-fit: cover). */
const frameOf = (w: number, h: number) => {
  const s = Math.min(w, h)
  return { x: (w - s) / 2, y: (h - s) / 2, s }
}

/** An opaque disc of the picture on a clear ground, so the checkerboard behind it shows. */
function drawSticker(ctx: Ctx2D, w: number, h: number, look: Look) {
  const r = frameOf(w, h).s * 0.3
  ctx.save()
  ctx.beginPath()
  ctx.arc(w / 2, h / 2, r, 0, Math.PI * 2)
  ctx.clip()
  ctx.translate(w / 2 - r, h / 2 - r)
  drawPicture(ctx, 2 * r, 2 * r, look)
  ctx.restore()
}

function encode(canvas: HTMLCanvasElement, type: string): Promise<Blob> {
  return new Promise((resolve, reject) => {
    const done = (blob: Blob | null) =>
      blob ? resolve(blob) : reject(new Error('canvas encoding failed'))
    canvas.toBlob(done, type, QUALITY)
  })
}

/** Deterministic: the same request gives the same picture. */
export async function paint(req: PaintRequest): Promise<Painted> {
  const [rw, rh] = parseRatio(req.aspectRatio)
  const long = req.size ?? 1024
  const width = Math.max(1, Math.round(rw >= rh ? long : (long * rw) / rh))
  const height = Math.max(1, Math.round(rh >= rw ? long : (long * rh) / rw))
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('2D canvas is unavailable')
  const look = lookOf(req.prompt, req.index)
  if (req.transparent) drawSticker(ctx, width, height, look)
  else drawPicture(ctx, width, height, look)
  const mime = req.mime ?? (req.transparent ? 'image/png' : 'image/jpeg')
  const blob = await encode(canvas, mime)
  // Browsers that cannot encode the requested type fall back to PNG; report what was made.
  return { blob, mime: blob.type || mime, width, height }
}
