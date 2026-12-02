import type { ThinkingLevel } from './thinking'
export type { WorkMode } from './types'
export interface DraftConfig {
  model: string
  imageModel?: string
  tools: string[]
  skills: string[]
  thinking: ThinkingLevel
  instruction: string
}
export interface ToolOption {
  id: string
  name: string
  description: string
}
export const toolLabels: Record<string, Omit<ToolOption, 'id'>> = {
  web: { name: '联网搜索', description: '搜索与读取网页' },
  s3: { name: '云端文件', description: '读取与管理云端文件' },
  runner: { name: '工作环境', description: '执行代码、读写文件与运行任务' },
  image: { name: '画图', description: '按需生成与编辑图片' },
}
