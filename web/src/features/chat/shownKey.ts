import { useChatStore } from './stores/chatStore'
import { useDraftStore, type Draft } from './stores/draftStore'
import type { EntryView, HeldSend, Message } from './types'

// The content shows a key: a new conversation's draft by its key, or an entry by its id.
// What it shows and holds is resolved here, the one place both kinds meet.

/** What a key shows, as one identity: its draft, else the view over the entry, else the entry. */
export type Shown = Draft | EntryView | string | null
export const shownOn = (key: string | null | undefined): Shown =>
  useDraftStore().get(key) ?? useChatStore().viewOf(key) ?? key ?? null

/**
 * The screen that showed `was` goes on as `now`, not a switch: a held send going on as the
 * branch its 202 named, or an entry going on as a view of all it showed with an exchange
 * after it (a send from the demo goes from such a view).
 */
export const goesOnAs = (was: Shown, now: Shown): boolean => {
  if (typeof was !== 'string') return !!was?.branch && was.branch === now
  const view = typeof now === 'object' && now && 'sourceId' in now ? now : undefined
  return view?.sourceId === was && view.path.at(-1)?.id === useChatStore().messages[was]?.at(-1)?.id
}

/** The send held on screen under a key until its 202: a draft's, or the view's a send went from. */
export const heldOn = (key: string | null | undefined): HeldSend | undefined =>
  useDraftStore().get(key) ?? useChatStore().heldView(key)

/** What shows under a key: a draft's exchange, the view over an entry, else its messages. */
export const shownMessages = (key: string | null | undefined): Message[] | undefined => {
  const chat = useChatStore()
  return useDraftStore().get(key)?.messages ?? chat.viewMessages(key) ?? chat.messages[key ?? '']
}
