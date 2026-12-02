// The image demo is two same-origin dev pages: the guide (image-demo.html) and,
// in an iframe, the real chat app (image-demo-frame.html) running on a simulated
// backend under the transport seam. These are the only messages between them, and
// APP_STORAGE_KEY the one storage key they share.

/** How the simulated backend ends the next image generation. */
export type DemoFault =
  /** Every requested image arrives. */
  | 'none'
  /** One image of a batch of two or more does not arrive; the rest do. */
  | 'partial'
  /** The generation fails with an upstream error. */
  | 'fail'
  /** The generation takes about 15 s, long enough to queue messages during it. */
  | 'slow'
  /** The first image's link cannot be signed: it arrives, and stays in history, without a URL. */
  | 'unsigned'
  /** The connection following the run drops right after the first image; the app reconnects. */
  | 'drop'

/**
 * The origin's localStorage key that holds the frame app's whole localStorage, as a JSON
 * map of key to value: the frame never writes the app's own keys, which the dev app on
 * this origin uses. The guide's 清空记忆 removes it.
 */
export const APP_STORAGE_KEY = 'image-demo:app-storage'

/** A seeded conversation the guide can open. */
export interface DemoConversation {
  /** Branch id; the app route is `/chat/c/<id>`. */
  id: string
  title: string
}

export const DEMO_CONVERSATIONS = {
  /** Empty chat-mode conversation whose last responder is the pure-image model. */
  draw: { id: 'demo-draw', title: '画图（Chat 模式）' },
  /** History with generated grids, user attachments, a partial failure, an expired image and usage. */
  history: { id: 'demo-history', title: '历史记录里的图片' },
  /** Agent conversation with generate_image, a Read of its attachment, a Read of an image and a failed generate_image. */
  agent: { id: 'demo-agent', title: 'Agent 画图工具' },
} as const satisfies Record<string, DemoConversation>

export type GuideToFrame =
  /** Navigate the app's router (for example `/chat/c/demo-draw` or `/chat/settings/agents/demo-agent-preset`). */
  | { type: 'demo:open'; path: string }
  /** Set how the next image generation ends; it resets to 'none' after it is used. */
  | { type: 'demo:fault'; fault: DemoFault }
  /** Switch the app's theme. */
  | { type: 'demo:theme'; dark: boolean }
  /**
   * Reload the app page as the browser does, on the route it shows; the simulated server
   * keeps its conversations, files and inbox across it (a run in progress does not survive).
   */
  | { type: 'demo:reload' }

export type FrameToGuide =
  /** The app is mounted and the backend answers. */
  | { type: 'demo:ready' }
  /** The app's route changed. */
  | { type: 'demo:route'; path: string }
  /** The fault the next generation will use (sent after every change, including the reset after use). */
  | { type: 'demo:fault'; fault: DemoFault }
  /** A write the app sent to the backend, or a run stream it followed, for the guide's request log. */
  | { type: 'demo:request'; method: string; path: string; body?: unknown }

export const isDemoMessage = (data: unknown): data is { type: string } =>
  typeof data === 'object' &&
  data !== null &&
  typeof (data as { type?: unknown }).type === 'string' &&
  (data as { type: string }).type.startsWith('demo:')
