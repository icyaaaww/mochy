// How runs carry and learn a conversation's machine mount. The machines feature
// provides the implementation and the application shell registers it, so chat
// does not depend on machines (which itself depends on chat's neighbours).
export interface MachineMountHooks {
  // machineId for the next run; undefined = keep the server-side mount.
  pendingMount: (conversationId: string) => string | undefined
  // The backend accepted a run carrying machineId.
  markSynced: (conversationId: string, machineId: string) => void
  // The server changed the mount during a run (machine_mount event).
  applyServerMount: (conversationId: string, machineId: string) => void
  // A local_* conversation was promoted to its backend thread id.
  moveMount: (fromId: string, toId: string) => void
}

let registered: MachineMountHooks | undefined

// Returns an unregister function; a later registration replaces an earlier one.
export function registerMachineMountHooks(hooks: MachineMountHooks): () => void {
  registered = hooks
  return () => {
    if (registered === hooks) registered = undefined
  }
}

export const machineMountHooks = (): MachineMountHooks | undefined => registered
