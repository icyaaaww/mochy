// The line naming a thought: how long it took once the server recorded it, else
// the generic name (older messages, and thoughts that could not be timed).
export function reasoningLabel(ms: number | undefined): string {
  if (!ms || ms <= 0) return '思考过程'
  const seconds = Math.max(1, Math.round(ms / 1000))
  if (seconds < 60) return `思考 ${seconds} 秒`
  return `思考 ${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`
}
