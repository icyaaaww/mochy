import { computed } from 'vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useMachineStore } from '@/features/machines/stores/machineStore'

// The machine a mount control shows and sets for a conversation. A new
// conversation shows and sets the owner's default machine, which its first
// message mounts; any other shows and sets its own mount.
export function useConversationMount(conversationId: () => string | null | undefined) {
  const machines = useMachineStore()
  const chat = useChatStore()
  const isNew = computed(() => {
    const id = conversationId()
    return !!id && chat.isUnbacked(id)
  })
  const mountedId = computed(() =>
    isNew.value ? machines.defaultMachineId : machines.mountOf(conversationId())
  )
  const error = computed(() =>
    isNew.value ? machines.defaultError : machines.mountError(conversationId())
  )
  const mounted = computed(() => machines.machineView(mountedId.value))
  const choose = async (machineId: string) => {
    const id = conversationId()
    if (!id) return
    if (isNew.value) await machines.chooseDefault(machineId)
    else await machines.chooseMount(id, machineId)
  }
  return { isNew, mountedId, mounted, error, choose }
}
