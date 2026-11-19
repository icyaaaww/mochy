// A virtualized chat card mounts only rows near its viewport. A caller holding
// just a message id asks the cards to scroll that row into view, then finds it.
type Revealer = (match: (messageId: string) => boolean) => boolean

const revealers = new Set<Revealer>()

/** Returns the unregister function. */
export function registerMessageRevealer(revealer: Revealer): () => void {
  revealers.add(revealer)
  return () => revealers.delete(revealer)
}

/** True when some card holds a matching row and scrolled it into view. */
export function revealMessage(match: (messageId: string) => boolean): boolean {
  for (const revealer of revealers) if (revealer(match)) return true
  return false
}
