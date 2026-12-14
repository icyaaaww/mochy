import { inject, provide, type InjectionKey, type Ref } from 'vue'
import type { ResolvedAttachment } from '@/features/chat/wire'

export interface SessionImageRefreshHost {
  refreshSessionImages: (conversationId?: string | null) => Promise<void>
  /** Counts the refreshes asked for: what only the server resolved is resolved again. */
  refreshes: Readonly<Ref<number>>
  /**
   * Resolves attachment:/ references on the branch the conversation shows (a map node's,
   * while one is open) to fresh links or inline bytes. A reference the branch cannot see
   * is absent from the result; a conversation not yet on the server resolves nothing.
   */
  resolveAttachments: (
    conversationId: string | null | undefined,
    refs: readonly string[]
  ) => Promise<Record<string, ResolvedAttachment>>
}

export const SESSION_IMAGE_REFRESH_KEY: InjectionKey<SessionImageRefreshHost> =
  Symbol('session-image-refresh')

export function provideSessionImageRefresh(host: SessionImageRefreshHost): void {
  provide(SESSION_IMAGE_REFRESH_KEY, host)
}

export function injectSessionImageRefresh(): SessionImageRefreshHost | undefined {
  return inject(SESSION_IMAGE_REFRESH_KEY, undefined)
}
