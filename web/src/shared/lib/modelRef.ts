export interface ModelRefEntry {
  id: string
  catalogId?: string
}

export type ModelResolver = (id: string | undefined) => string | undefined

/** Looks up a model entry by canonical model key or server catalogId (`mdl_...`). */
export function findModelByRef<T extends ModelRefEntry>(
  models: readonly T[],
  ref: string | undefined
): T | undefined {
  if (!ref) return undefined
  return models.find((m) => m.id === ref) ?? models.find((m) => m.catalogId === ref)
}
