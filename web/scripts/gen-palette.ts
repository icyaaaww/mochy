// Regenerates the static default palette: bun scripts/gen-palette.ts
// The default preset ships as CSS so the first frame is already painted; other presets are
// injected at runtime by applyAccentPreset().
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { defaultPaletteFile } from '../src/shared/theme/palette'

const out = fileURLToPath(
  new URL('../src/assets/styles/tokens/palette-default.css', import.meta.url)
)
writeFileSync(out, defaultPaletteFile())
console.log(`wrote ${out}`)
