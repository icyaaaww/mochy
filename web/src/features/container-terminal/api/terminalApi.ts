import { getRuntimeApiOrigin } from '@/shared/api/base'
import { fetchContainerDetail } from '@/features/container-inspector'

export const preflightTerminal = async (containerId: string): Promise<void> => {
  const container = await fetchContainerDetail(containerId)
  if (container.state !== 'running') {
    throw new Error('The container is not running.')
  }
}

export const buildTerminalWebSocketUrl = (
  containerId: string,
  cols: number,
  rows: number,
  locationValue: Location = window.location
): string => {
  const configuredBase = getRuntimeApiOrigin()
  const base = configuredBase || locationValue.origin
  const url = new URL(
    `/api/environments/${encodeURIComponent(containerId)}/terminal`,
    base || locationValue.href
  )
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('cols', String(cols))
  url.searchParams.set('rows', String(rows))
  return url.toString()
}
