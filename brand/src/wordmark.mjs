// The Mochy wordmark: its source. The word set in Plus Jakarta Sans (OFL, the
// app's own UI face; src/fonts), shaped by HarfBuzz so kerning is the font's own,
// and outlined from the font's glyphs. Change the word here, then run the build.

import fs from 'node:fs'
import * as hb from 'harfbuzzjs'

const TEXT = 'Mochy'
const WEIGHT = 700
const TRACKING = -0.02 // em, after every glyph but the last
const FONT = new URL('./fonts/PlusJakartaSans[wght].ttf', import.meta.url)

const must = (p, what) => {
  if (!p) throw new Error(`${what} failed`)
  return p
}

/**
 * The outlined word as a CanvasKit Path in font units, y down, baseline at 0,
 * and its cap height (the ink height of "H" at this weight), which the lockup
 * sizes the mark against.
 */
export function buildWordmark(CK) {
  const data = fs.readFileSync(FONT)
  const face = new hb.Face(new hb.Blob(data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength)))
  const font = new hb.Font(face)
  font.setVariations([new hb.Variation('wght', WEIGHT)])

  const shape = (text, tracking) => {
    const buf = new hb.Buffer()
    buf.addText(text)
    buf.guessSegmentProperties()
    hb.shape(font, buf)
    const out = new CK.PathBuilder()
    const pos = buf.getGlyphPositions()
    let x = 0
    buf.getGlyphInfos().forEach((g, i) => {
      const glyph = must(CK.Path.MakeFromSVGString(font.glyphToPath(g.codepoint)), `glyph ${JSON.stringify(text[i])}`)
      out.addPath(glyph, CK.Matrix.multiply(CK.Matrix.translated(x + pos[i].xOffset, 0), CK.Matrix.scaled(1, -1)))
      x += pos[i].xAdvance + tracking
    })
    return out.snapshot()
  }

  const [, top, , bottom] = shape('H', 0).computeTightBounds()
  return { path: shape(TEXT, TRACKING * face.upem), capHeight: bottom - top }
}
