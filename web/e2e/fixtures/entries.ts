// The conversation list the page loads: one activity snapshot, keyed by tree,
// each tree listing its entries (one per leaf branch). Each conversation here is
// a tree with a single branch whose id is the conversation's id.
export interface E2EConversation {
  id: string
  title: string
  last_message?: string
  created_at: string
  updated_at: string
  activity?: Record<string, unknown>
}

export const activitySnapshot = (...conversations: E2EConversation[]) => ({
  activities: Object.fromEntries(
    conversations.map((c) => {
      const run = { running: false, has_unread: false, unread_runs: [], ...c.activity }
      return [
        `tree_${c.id}`,
        {
          version: 1,
          branches: [
            {
              session_id: c.id,
              tree_id: `tree_${c.id}`,
              title: c.title,
              last_message: c.last_message ?? '',
              pinned: false,
              updated_at: c.updated_at,
              ...run,
            },
          ],
        },
      ]
    })
  ),
})
