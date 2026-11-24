export interface ModelRefEntry {
  id: string
  catalogId?: string
}

export type ModelResolver = (id: string | undefined) => string | undefined

/** Indexes entries by the refs that name them: a canonical model key or a server catalogId
 * (`mdl_...`). An exact key wins over a catalog id, and an earlier entry over a later one. */
export function modelRefIndex<T extends ModelRefEntry>(
  models: readonly T[]
): (ref: string | undefined) => T | undefined {
  const byRef = new Map<string, T>()
  for (const m of models) if (!byRef.has(m.id)) byRef.set(m.id, m)
  for (const m of models) if (m.catalogId && !byRef.has(m.catalogId)) byRef.set(m.catalogId, m)
  return (ref) => (ref ? byRef.get(ref) : undefined)
}

/** Looks up one ref without allocating an index; a caller looking up many builds modelRefIndex once. */
export function findModelByRef<T extends ModelRefEntry>(
  models: readonly T[],
  ref: string | undefined
): T | undefined {
  if (!ref) return undefined
  return models.find((m) => m.id === ref) ?? models.find((m) => m.catalogId === ref)
}
