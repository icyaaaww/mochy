import { mkdirSync, writeFileSync } from 'node:fs'
import path from 'node:path'

export const LIVE_SUMMARY_PATH = path.resolve(
  import.meta.dirname,
  '../../playwright-report/live/summary.json'
)

export default function globalSetup(): void {
  mkdirSync(path.dirname(LIVE_SUMMARY_PATH), { recursive: true })
  writeFileSync(LIVE_SUMMARY_PATH, `${JSON.stringify({ tests: [] }, null, 2)}\n`, 'utf8')
}
