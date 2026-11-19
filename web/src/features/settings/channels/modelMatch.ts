// Which model a channel's model ID stands for. A link is made only when the ID and the
// model name the same thing word for word, once spelling is set aside: case, separators,
// a vendor prefix ("x-ai/"), a date stamp, "-latest". Any word left over ("mini",
// "preview") may name another model, so such an ID is only ranked, never linked.

export interface Named {
  id: string
  name: string
}

/** The words a model is named by: "claude-haiku-5-5" and "Claude Haiku 5.5" alike. */
export const words = (s: string): string[] => {
  let t = s.toLowerCase().trim()
  // ":free" is a price, not a model; ":thinking" and the like are kept.
  t = t.slice(t.lastIndexOf('/') + 1).replace(/:free$/, '')
  t = t.replace(/[-_ @]?(?:latest|\d{4}-\d{2}-\d{2}|\d{8})$/, '')
  return t.split(/[^a-z0-9]+|(?<=[a-z])(?=\d)|(?<=\d)(?=[a-z])/).filter(Boolean)
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((w, i) => w === b[i])

/**
 * The one candidate the ID surely stands for: its ID verbatim, else the only one whose ID
 * has the same words, else the only one whose name does. None when nothing fits or a tie.
 */
export const sureMatch = <T extends Named>(apiId: string, candidates: T[]): T | undefined => {
  const exact = candidates.find((c) => c.id === apiId)
  if (exact) return exact
  const w = words(apiId)
  if (!w.length) return undefined
  const one = (hits: T[]) => (hits.length === 1 ? hits[0] : undefined)
  const byId = candidates.filter((c) => same(w, words(c.id)))
  return byId.length ? one(byId) : one(candidates.filter((c) => same(w, words(c.name))))
}

/** How many leading words the ID shares with the candidate, for ranking a list. */
export const closeness = (apiId: string, c: Named): number => {
  const w = words(apiId)
  const lead = (o: string[]) => {
    let n = 0
    while (n < w.length && n < o.length && w[n] === o[n]) n++
    return n
  }
  return Math.max(lead(words(c.id)), lead(words(c.name)))
}
