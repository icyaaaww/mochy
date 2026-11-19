export type TerminalStatus = 'connecting' | 'ready' | 'exited' | 'error' | 'disconnected'

export interface ContainerTerminalTab {
  containerId: string
  label: string
  status: TerminalStatus
  error: string
  exitCode: number | null
  generation: number
}

export interface TerminalServerMessage {
  type: 'ready' | 'exit' | 'error'
  code?: string
  message?: string
  exitCode?: number
}
