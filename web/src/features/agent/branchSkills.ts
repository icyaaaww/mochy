import { getRuntimeApiOrigin } from '@/shared/api/base'
import { accountStorageKey } from '@/shared/lib/storage/accountOwner'

// A Chat selection has no Agent fields. Keep only its inactive skill override,
// tied to the branch version acknowledged by the server, even after a Chat run.
export interface BranchSkills {
  presetId?: string
  /** Omitted for a preset whose live skill list is still authoritative. */
  skills?: string[]
}

export function branchSkills(branch: string) {
  const key =
    'eino_flow_ui:v1:branch_skills:' +
    JSON.stringify([getRuntimeApiOrigin(), accountStorageKey(), branch])
  function read(): (BranchSkills & { version: number }) | undefined {
    try {
      const saved = JSON.parse(localStorage.getItem(key) ?? 'null')
      if (!Number.isInteger(saved?.version)) return
      if (saved.presetId !== undefined && typeof saved.presetId !== 'string') return
      if (saved.skills === undefined ? saved.presetId : Array.isArray(saved.skills)) return saved
    } catch {
      // Storage may be unavailable. The server selection still applies.
    }
  }
  return {
    read(version: number) {
      const saved = read()
      return saved?.version === version ? saved : undefined
    },
    write(version: number, choice?: BranchSkills) {
      // A save can finish after leaving the branch and even after a newer save.
      const previous = read()
      if (previous && previous.version >= version) return
      try {
        if (choice) localStorage.setItem(key, JSON.stringify({ ...choice, version }))
        else if (previous) localStorage.removeItem(key)
      } catch {
        // The open session still retains its edits.
      }
    },
  }
}
