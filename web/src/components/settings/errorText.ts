import { normalizeApiError } from '@/shared/api/errors'

/** What a failed save says: what failed, and the server's own words when it gave some. */
export const errorText = (what: string, err: unknown) => {
  const e = normalizeApiError(err)
  if (e.kind === 'network' || e.kind === 'timeout') return `${what}：网络异常，请重试`
  return e.message && e.kind !== 'unknown' ? `${what}：${e.message}` : what
}
