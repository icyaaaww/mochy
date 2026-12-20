export type TerminalStatus = 'connecting' | 'ready' | 'exited' | 'error' | 'disconnected'

export type TerminalScope = 'chat' | 'env'

export interface ContainerTerminalTab {
  containerId: string
  label: string
  status: TerminalStatus
  error: string
  exitCode: number | null
  generation: number
  scope?: TerminalScope
}

export interface TerminalServerMessage {
  type: 'ready' | 'exit' | 'error'
  code?: string
  message?: string
  exitCode?: number
}
