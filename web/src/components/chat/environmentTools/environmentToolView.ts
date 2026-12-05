import { getStringField, isPlainObject } from '../toolCallFormat'

// '' when the backend states nothing (containers, or a machine seen through use_environment).
export type FriendlyEnvironmentState = 'offline' | 'mounted' | 'unmounted' | ''

export interface FriendlyEnvironmentInfo {
  id: string
  isMachine: boolean
  name: string
  // os/arch for a machine, image for a container.
  platform: string
  workDir: string
  state: FriendlyEnvironmentState
}

export interface FriendlyEnvironmentView {
  kind: 'environment'
  displayName: '切换环境'
  // A switch names its target; a create learns its id from the result.
  environmentId: string
  isMachine: boolean
  info: FriendlyEnvironmentInfo | null
}

export interface FriendlyEnvironmentListView {
  kind: 'environment-list'
  displayName: '查看环境'
  environmentId: string
  allSessions: boolean
  environments: FriendlyEnvironmentInfo[]
  hasResult: boolean
}

export const ENVIRONMENT_LIST_TOOL_NAME = 'query_environments'
export const ENVIRONMENT_TOOL_NAME = 'use_environment'
// The backend's MachineIDPrefix: tells a machine from a container before the result.
const MACHINE_ID_PREFIX = 'm-'

// One EnvironmentInfo {ID, Kind, WorkDir, Meta} (Go field names). A machine's Meta
// carries status ("online"/"offline") and mounted ("true"/"false") when listed.
function buildEnvironmentInfo(info: Record<string, unknown>): FriendlyEnvironmentInfo {
  const meta = isPlainObject(info.Meta) ? info.Meta : {}
  const isMachine = getStringField(info, ['Kind']) === 'user_machine'
  const mounted = getStringField(meta, ['mounted'])
  let state: FriendlyEnvironmentState = ''
  if (isMachine && getStringField(meta, ['status']) === 'offline') state = 'offline'
  else if (isMachine && mounted) state = mounted === 'true' ? 'mounted' : 'unmounted'
  return {
    id: getStringField(info, ['ID']),
    isMachine,
    name: getStringField(meta, ['name']),
    platform: isMachine
      ? [getStringField(meta, ['os']), getStringField(meta, ['arch'])].filter(Boolean).join('/')
      : getStringField(meta, ['image']),
    workDir: getStringField(info, ['WorkDir']),
    state,
  }
}

// Result is {environment_id, info: EnvironmentInfo}, or {error}.
export function buildEnvironmentView(
  parsedArgs: unknown,
  parsedResult: unknown
): FriendlyEnvironmentView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const info = isPlainObject(result.info) ? buildEnvironmentInfo(result.info) : null
  const environmentId =
    getStringField(result, ['environment_id']) || getStringField(args, ['environment_id'])
  return {
    kind: 'environment',
    displayName: '切换环境',
    environmentId,
    isMachine: info ? info.isMachine : environmentId.startsWith(MACHINE_ID_PREFIX),
    info,
  }
}

// Result is {environments: EnvironmentInfo[], count}, or {error}.
export function buildEnvironmentListView(
  parsedArgs: unknown,
  parsedResult: unknown
): FriendlyEnvironmentListView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const list =
    isPlainObject(parsedResult) && Array.isArray(parsedResult.environments)
      ? parsedResult.environments
      : null
  return {
    kind: 'environment-list',
    displayName: '查看环境',
    environmentId: getStringField(args, ['environment_id']),
    allSessions: getStringField(args, ['scope']) === 'all',
    environments: (list ?? []).filter(isPlainObject).map(buildEnvironmentInfo),
    hasResult: list !== null,
  }
}
