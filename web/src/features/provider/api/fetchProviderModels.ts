import { probeChannel } from './providerApi'
import type { ChannelModel, ProbeError, ProbeTarget } from '../types'

/** A channel's list could not be read; the server's read says why. */
export class ChannelReadError extends Error {
  constructor(readonly probe: ProbeError) {
    super(`channel read failed: ${probe.kind}`)
    this.name = 'ChannelReadError'
  }
}

/** The models a read lists, by ID; a read that listed none says why, if it can. */
export const listedModels = (r: {
  models: ChannelModel[]
  modelsError?: ProbeError
  error?: ProbeError
}) => {
  const why = r.modelsError ?? (r.models.length ? undefined : r.error)
  if (why) throw new ChannelReadError(why)
  return [...r.models].sort((a, b) => a.id.localeCompare(b.id))
}

/**
 * A channel's models, read by the server as it sends: with the channel's key (or the
 * draft's), from where it sends, at each format's own address.
 */
export async function fetchProviderModels(
  target: ProbeTarget,
  signal?: AbortSignal
): Promise<ChannelModel[]> {
  return listedModels(await probeChannel(target, signal))
}
