// Renders every output listed in rules.mjs from the two sources (mark.mjs,
// wordmark.mjs) into brand/dist. No shapes or design values here.
//
//   bun run build

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import CanvasKitInit from 'canvaskit-wasm'
import { buildMark } from './mark.mjs'
import { buildWordmark } from './wordmark.mjs'
import { LOCKUP, OUTPUTS, TILES } from './rules.mjs'

const DIST = path.join(path.dirname(path.dirname(fileURLToPath(import.meta.url))), 'dist')

const CK = await CanvasKitInit()
const mark = buildMark(CK)
const word = buildWordmark(CK)

const must = (p, what) => {
  if (!p) throw new Error(`${what} failed`)
  return p
}
const placed = (p, m) => new CK.PathBuilder().addPath(p, m).snapshot()
const svgPath = (p) => p.toSVGString().replace(/-?\d+\.\d+/g, (n) => String(+(+n).toFixed(2)))
const bounds = (p) => [...p.computeTightBounds()]
const union = (paths) => {
  const b = paths.map(bounds)
  return [Math.min(...b.map((v) => v[0])), Math.min(...b.map((v) => v[1])), Math.max(...b.map((v) => v[2])), Math.max(...b.map((v) => v[3]))]
}
const onTile = (tile) => placed(mark, CK.Matrix.multiply(
  CK.Matrix.translated(50, 50), CK.Matrix.scaled(tile.scale, tile.scale), CK.Matrix.translated(-50, -50)))

// The lockup, in word units: the mark's ink centred on the cap height, then the word.
function lockup() {
  const cap = word.capHeight
  const [mx0, my0, mx1, my1] = bounds(mark)
  const h = LOCKUP.markHeight * cap
  const k = h / (my1 - my0)
  const m = placed(mark, CK.Matrix.multiply(CK.Matrix.translated(-mx0 * k, -cap / 2 - h / 2 - my0 * k), CK.Matrix.scaled(k, k)))
  const shift = (mx1 - mx0) * k + LOCKUP.gap * cap - bounds(word.path)[0]
  return [m, placed(word.path, CK.Matrix.translated(shift, 0))]
}

// ---- SVG --------------------------------------------------------------------

const svg = (viewBox, body) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${viewBox.map((v) => +v.toFixed(2)).join(' ')}" role="img" aria-label="Mochy"><title>Mochy</title>${body}</svg>\n`
const pathEl = (p, fill) => `<path fill="${fill}" d="${svgPath(p)}"/>`
function fitted(paths, fill) {
  const pad = LOCKUP.padding * word.capHeight
  const [x0, y0, x1, y1] = union(paths)
  return svg([x0 - pad, y0 - pad, x1 - x0 + 2 * pad, y1 - y0 + 2 * pad], paths.map((p) => pathEl(p, fill)).join(''))
}
function tileSvg({ tile, bg, fg, edge }) {
  const t = TILES[tile]
  const border = edge ? ` stroke="${edge.color}" stroke-opacity="${edge.opacity}" stroke-width="1" vector-effect="non-scaling-stroke"` : ''
  return svg([0, 0, 100, 100], `<rect width="100" height="100" rx="${t.radius}" fill="${bg}"${border}/>` + pathEl(onTile(t), fg))
}

// A wide card for the top of a README: the lockup centred at its given spot,
// and the mark large and faint, cropped by the card's rounded edge.
function bannerSvg({ width, height, radius, bg, fg, edge, lockup: lk, mark: mk, markOpacity }) {
  const card = new CK.PathBuilder().addRRect(CK.RRectXY(CK.LTRBRect(0, 0, width, height), radius, radius)).snapshot()
  const parts = lockup()
  const [x0, y0, x1, y1] = union(parts)
  const k = (lk.height * height) / (y1 - y0)
  const centre = CK.Matrix.multiply(CK.Matrix.translated(width * lk.x, height / 2), CK.Matrix.scaled(k, k), CK.Matrix.translated(-(x0 + x1) / 2, -(y0 + y1) / 2))
  const w = mk.size * height
  const big = placed(mark, CK.Matrix.multiply(CK.Matrix.translated(width * mk.x - w / 2, height * mk.y - w / 2), CK.Matrix.scaled(w / 100, w / 100)))
  const faint = must(CK.Path.MakeFromOp(big, card, CK.PathOp.Intersect), 'banner mark crop')
  return svg([0, 0, width, height],
    `<rect width="${width}" height="${height}" rx="${radius}" fill="${bg}"/>` +
    `<path fill="${fg}" fill-opacity="${markOpacity}" d="${svgPath(faint)}"/>` +
    parts.map((p) => pathEl(placed(p, centre), fg)).join('') +
    `<rect x="0.5" y="0.5" width="${width - 1}" height="${height - 1}" rx="${radius - 0.5}" fill="none" stroke="${edge.color}" stroke-opacity="${edge.opacity}"/>`)
}

// ---- raster -----------------------------------------------------------------

function tilePng({ tile, bg, fg }, size) {
  const t = TILES[tile]
  const surface = CK.MakeSurface(size, size)
  const canvas = surface.getCanvas()
  canvas.clear(CK.TRANSPARENT)
  canvas.scale(size / 100, size / 100)
  const paint = new CK.Paint()
  paint.setAntiAlias(true)
  paint.setColor(CK.parseColorString(bg))
  canvas.drawRRect(CK.RRectXY(CK.LTRBRect(0, 0, 100, 100), t.radius, t.radius), paint)
  paint.setColor(CK.parseColorString(fg))
  canvas.drawPath(onTile(t), paint)
  const png = Buffer.from(surface.makeImageSnapshot().encodeToBytes())
  surface.delete()
  return png
}

// ICO whose images are PNGs (read by every current browser and OS).
function ico(spec) {
  const pngs = spec.sizes.map((s) => [s, tilePng(spec, s)])
  const dir = Buffer.alloc(6 + 16 * pngs.length)
  dir.writeUInt16LE(1, 2)
  dir.writeUInt16LE(pngs.length, 4)
  let offset = dir.length
  pngs.forEach(([size, png], i) => {
    const e = 6 + 16 * i
    dir.writeUInt8(size % 256, e)
    dir.writeUInt8(size % 256, e + 1)
    dir.writeUInt16LE(1, e + 4)
    dir.writeUInt16LE(32, e + 6)
    dir.writeUInt32LE(png.length, e + 8)
    dir.writeUInt32LE(offset, e + 12)
    offset += png.length
  })
  return Buffer.concat([dir, ...pngs.map(([, png]) => png)])
}

// ---- outputs ----------------------------------------------------------------

const render = {
  mark: (s) => svg([0, 0, 100, 100], pathEl(mark, s.fill)),
  wordmark: (s) => fitted([word.path], s.fill),
  lockup: (s) => fitted(lockup(), s.fill),
  tile: (s) => (s.size ? tilePng(s, s.size) : tileSvg(s)),
  banner: bannerSvg,
  ico,
}

fs.rmSync(DIST, { recursive: true, force: true })
for (const [name, spec] of Object.entries(OUTPUTS)) {
  const file = path.join(DIST, name)
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, render[spec.kind](spec))
}
console.log(`brand/dist: ${Object.keys(OUTPUTS).length} files`)
