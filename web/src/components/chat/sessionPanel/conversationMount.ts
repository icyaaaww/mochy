import { computed } from 'vue'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'

// The machine a mount control shows and sets for a conversation. A new
// conversation (a draft, with no id; or the demo, which a send turns into one)
// shows and sets the owner's default machine, which its first message mounts;
// any other shows and sets its own mount.
export function useConversationMount(conversationId: () => string | null | undefined) {
  const machines = useMachineStore()
  const isNew = computed(() => {
    const id = conversationId()
    return !id || isEphemeralConversationId(id)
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
    if (isNew.value) await machines.chooseDefault(machineId)
    else if (id) await machines.commitMount(id, machineId)
  }
  return { isNew, mountedId, mounted, error, choose }
}
