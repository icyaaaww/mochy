export type EnvironmentKind = 'container' | 'user_machine'

export interface ContainerInfo {
  id: string
  image: string
  // 'running' | 'exited' | …; user machines report 'running' (online) or 'offline'.
  state: string
  status: string
  created: number
  // Absent on older backends, which only list Docker containers.
  kind?: EnvironmentKind
  name?: string
  os?: string
  arch?: string
  hostname?: string
}

export const isUserMachine = (env: Pick<ContainerInfo, 'kind'>): boolean =>
  env.kind === 'user_machine'

export interface ContainerDetail extends ContainerInfo {
  work_dir: string
  network_mode: string
  owner_id?: string
  tree_id?: string
}

export interface ContainerFileEntry {
  name: string
  path: string
  is_dir: boolean
  size: number
  modified_at: string
  content_type: string
  preview_kind: string
  previewable: boolean
}

export interface ContainerFileListResponse {
  current_path: string
  parent_path: string
  entries: ContainerFileEntry[]
  next_cursor: string
  truncated: boolean
}
