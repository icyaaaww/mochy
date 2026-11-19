// Regenerates the motion tokens stylesheet: bun scripts/gen-motion.ts
// CSS animations read the springs as custom properties; scripts read them from
// src/shared/motion/tokens.ts, the one source of both.
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { motionCssFile } from '../src/shared/motion/tokens'

const out = fileURLToPath(new URL('../src/assets/styles/tokens/motion.css', import.meta.url))
writeFileSync(out, motionCssFile())
console.log(`wrote ${out}`)
