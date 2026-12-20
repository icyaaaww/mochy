import { inject, provide, type InjectionKey } from 'vue'
import type { BranchFileItem } from '@/features/chat/api/branchFilesApi'

export interface SessionFilesHost {
  branchOf: (id?: string | null) => string | undefined
  fetchFiles: (id?: string | null, signal?: AbortSignal) => Promise<BranchFileItem[]>
}

export const SESSION_FILES_HOST_KEY: InjectionKey<SessionFilesHost> = Symbol('session-files-host')

export function provideSessionFilesHost(host: SessionFilesHost): void {
  provide(SESSION_FILES_HOST_KEY, host)
}

export function injectSessionFilesHost(): SessionFilesHost | undefined {
  return inject(SESSION_FILES_HOST_KEY, undefined)
}
