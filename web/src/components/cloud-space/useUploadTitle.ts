import { computed } from 'vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { CloudFile } from '@/features/cloud-space'

// The page contains labels for older trees outside the live conversation window.
// Only a server binding identifies a conversation folder, never the name alone.
export function useUploadTitle(entry: () => CloudFile) {
  const chat = useChatStore()
  return computed(() => {
    const folder = entry()
    if (!folder.session_tree || !folder.is_dir) return ''
    const tree = chat.treeActivities[folder.session_tree]
    if (!tree || tree.unchanged || tree.version < (folder.session_version ?? 0)) {
      return folder.session_title || ''
    }
    if (tree.deleted) return ''
    const branch = tree.branches.find((b) => b.primary) ?? tree.branches[0]
    return branch?.title || ''
  })
}
