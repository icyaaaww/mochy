import { readAppStorage, setAccountCacheAccess } from './appStorage'
import { readJsonCache } from './jsonCache'

// The account whose data the account-scoped storage holds; null when nobody's. It
// outlives an expired session, so the same account signing back in finds its data.
// Storage written before owners were recorded belongs to the identity it last confirmed.
export const readAccountOwner = (): string | null =>
  readAppStorage('accountOwner') ?? readJsonCache<{ sub: string }>('authUser')?.sub ?? null

// Storage writes may run after another tab has changed the shared login.
// Their owner is the identity this page loaded, until this page switches too.
let tabAccount: string | undefined
export const bindAccountStorage = (sub: string | null) => {
  tabAccount = sub ?? 'anonymous'
  setAccountCacheAccess(() => sub !== null && readAccountOwner() === sub)
}

export const accountStorageKey = (): string =>
  tabAccount ?? readJsonCache<{ sub: string }>('authUser')?.sub ?? 'anonymous'
