import { DEMO_CONVERSATIONS, type DemoFault } from '../protocol'

export type DeviceId = 'auto' | 'tablet' | 'phone' | 'narrow'

export const DEVICES: ReadonlyArray<{ value: DeviceId; label: string; width?: number }> = [
  { value: 'auto', label: '自适应' },
  { value: 'tablet', label: '平板 768', width: 768 },
  { value: 'phone', label: '手机 390', width: 390 },
  { value: 'narrow', label: '最窄 320', width: 320 },
]

export const FAULTS: ReadonlyArray<{ value: DemoFault; label: string }> = [
  { value: 'none', label: '正常' },
  { value: 'partial', label: '少出一张' },
  { value: 'fail', label: '失败' },
  { value: 'slow', label: '慢速 15 秒' },
  { value: 'unsigned', label: '首图签名失败' },
  { value: 'drop', label: '首图后断线' },
]

const chat = (id: string) => `/chat/c/${id}`

export const ROUTES = {
  draw: chat(DEMO_CONVERSATIONS.draw.id),
  history: chat(DEMO_CONVERSATIONS.history.id),
  agent: chat(DEMO_CONVERSATIONS.agent.id),
  list: '/chat',
  agentSettings: '/chat/settings/agents/demo-agent-preset',
  agentModel: '/chat/settings/agents/demo-agent-preset/model',
} as const

export const ROUTE_LABELS: Record<string, string> = {
  [ROUTES.draw]: DEMO_CONVERSATIONS.draw.title,
  [ROUTES.history]: DEMO_CONVERSATIONS.history.title,
  [ROUTES.agent]: DEMO_CONVERSATIONS.agent.title,
  [ROUTES.list]: '对话列表',
  [ROUTES.agentSettings]: 'Agent 设置',
  [ROUTES.agentModel]: 'Agent 主模型列表',
}

export type GuideAction =
  | { kind: 'open'; path: string }
  | { kind: 'fault'; fault: DemoFault }
  | { kind: 'device'; device: DeviceId }

export interface GuideItem {
  id: string
  name: string
  /** What differs from main, in one or two lines. */
  change: string
  steps: string[]
  /** A caveat worth knowing while looking (a quirk, a gap, a known issue). */
  note?: string
  actions?: GuideAction[]
}

export interface GuideChapter {
  id: string
  title: string
  items: GuideItem[]
}

export const open = (path: string): GuideAction => ({ kind: 'open', path })
export const fault = (value: DemoFault): GuideAction => ({ kind: 'fault', fault: value })
export const device = (value: DeviceId): GuideAction => ({ kind: 'device', device: value })

export function actionLabel(action: GuideAction): string {
  if (action.kind === 'open') return `打开「${ROUTE_LABELS[action.path] ?? action.path}」`
  if (action.kind === 'fault') {
    return `下一次：${FAULTS.find((f) => f.value === action.fault)?.label ?? action.fault}`
  }
  return `宽度：${DEVICES.find((d) => d.value === action.device)?.label ?? action.device}`
}
