import type { Router } from 'vue-router'

// A new conversation's draft key stays in this client: a recording names the draft it shows,
// and the one its actions are on, by this key instead, which a replay opens as its draft.
export const RECORDED_DRAFT_KEY = 'new'

/** The address a recorded turn starts from: a draft's under the recorded key. */
export const recordedPath = (router: Router): string => {
  const { name, query, hash, fullPath } = router.currentRoute.value
  if (name !== 'draft') return fullPath
  return router.resolve({ name, params: { key: RECORDED_DRAFT_KEY }, query, hash }).fullPath
}
