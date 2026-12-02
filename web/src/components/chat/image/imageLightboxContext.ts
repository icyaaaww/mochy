import { inject, provide, type InjectionKey } from 'vue'
import type { ImageGenMeta, MessageImageItem } from '@/shared/models/imageCapabilities'

// composer: an image still waiting in the composer, not yet part of the conversation.
export type ImageLightboxSource = 'user' | 'assistant' | 'tool_gen' | 'tool_read' | 'composer'

export interface ImageLightboxRequest {
  /** Static array or reactive getter so session refresh updates open lightboxes live. */
  items: readonly MessageImageItem[] | (() => readonly MessageImageItem[])
  index: number
  source: ImageLightboxSource
  conversationId?: string | null
  imageGen?: ImageGenMeta | (() => ImageGenMeta | undefined)
  label?: string
}

export interface ImageLightboxHost {
  open: (request: ImageLightboxRequest) => void
}

export const IMAGE_LIGHTBOX_KEY: InjectionKey<ImageLightboxHost> = Symbol('image-lightbox')

export function provideImageLightbox(host: ImageLightboxHost): void {
  provide(IMAGE_LIGHTBOX_KEY, host)
}

export function injectImageLightbox(): ImageLightboxHost | undefined {
  return inject(IMAGE_LIGHTBOX_KEY, undefined)
}

export interface SessionToolsActionHost {
  openImageModelPicker: () => void
}

export const SESSION_TOOLS_ACTION_KEY: InjectionKey<SessionToolsActionHost> =
  Symbol('session-tools-action')

export function provideSessionToolsAction(host: SessionToolsActionHost): void {
  provide(SESSION_TOOLS_ACTION_KEY, host)
}

export function injectSessionToolsAction(): SessionToolsActionHost | undefined {
  return inject(SESSION_TOOLS_ACTION_KEY, undefined)
}
