import type { RouterHistory } from 'vue-router'
import { readAppStorage } from '@/shared/lib/storage/appStorage'

// A cold start on the list (/chat is the home-screen start_url) reopens the conversation
// left open, with the list underneath it so a back gesture lands on the list. Leaving to
// the list clears the id, so a cold start after that opens the list.
//
// The history is rewritten before the router starts, so the first frame is the
// conversation. It does not wait for a frame first: a home-screen web app draws none
// until the page has content or has loaded, so any wait held the conversation until
// `load` (0.7–1.8s on a device). The cost is that a back swipe shows the snapshot taken
// when /chat was left, before anything was drawn: blank white, until the list replaces it.
export const restoreLastConversation = (history: RouterHistory): void => {
  if (history.location !== '/' && history.location !== '/chat') return
  const id = readAppStorage('lastConversationId')
  if (!id) return
  history.replace('/chat')
  history.push(`/chat/c/${encodeURIComponent(id)}`)
}
