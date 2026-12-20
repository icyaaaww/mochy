import type { DraftConfig, PresetOverride } from './overrideSchema'
import type { AgentEnvPolicy } from './types'
export type { AgentEnvPolicy, WorkMode } from './types'
export type { DraftConfig, PresetOverride, SessionOverrideKey } from './overrideSchema'

export interface SaveTargetSnapshot {
  targetId: string | null
  baseVersion: number | null
  initialAction: 'update' | 'new'
  initialName: string
  overrideSnapshot: PresetOverride
  draftSnapshot: DraftConfig
  instructionPreview: string
  baseDescription?: string
  baseMode?: 'agent' | 'chat'
  baseMemorySections?: string[]
  baseEnvPolicy?: AgentEnvPolicy
}

export interface ToolOption {
  id: string
  name: string
  description: string
}
export const toolLabels: Record<string, Omit<ToolOption, 'id'>> = {
  agent: { name: '子 Agent 能力', description: '将独立任务分派给子 Agent 并行处理' },
  web: { name: '联网搜索', description: '搜索与读取网页' },
  s3: { name: '云端文件', description: '读取与管理云端文件' },
  runner: { name: '工作环境', description: '执行代码、读写文件与运行任务' },
  image: { name: '画图', description: '按需生成与编辑图片' },
}
