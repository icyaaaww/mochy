import type { WireEvent } from '@/shared/types'
import { createWireReader } from '@/shared/api/sse/mochyProfile'
import { createAgUiStreamHandler } from './agUiStreamHandler'
import type { StreamHandlerConfig } from './streamHandlerContract'

/**
 * A stream handler fed one stream's events of either profile, read as AG-UI
 * 1.0 on the way in: for event sources that hold profile 2, such as the demo
 * pages and recorded test streams.
 */
export const createWireStreamHandler = (config: StreamHandlerConfig) => {
  const handler = createAgUiStreamHandler(config)
  const read = createWireReader()
  const handleEvent = (wire: WireEvent) => {
    const event = read(wire)
    if (event) handler.handleEvent(event)
  }
  return { ...handler, handleEvent }
}

export type WireStreamHandler = ReturnType<typeof createWireStreamHandler>
