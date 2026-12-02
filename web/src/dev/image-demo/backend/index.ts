import type { DemoFault } from '../protocol'
import { createActivity } from './activity'
import { initialAgents, type AgentRecord } from './catalog'
import type { RunConfig } from './config'
import { createConversations, type ConversationsSnapshot } from './conversations'
import { createFileStore, type FilesSnapshot } from './files'
import { createInbox, type InboxSnapshot } from './inbox'
import { createRoutes } from './routes'
import { createRuns } from './runs'
import { SCRIPTS } from './scripts'
import { seedConversations } from './seeds'
import { createDemoTransport, type DemoWrite } from './transport'

export type { DemoWrite }

/** The simulated server's state, as a demo reload carries it to the next page load. */
export interface ServerSnapshot {
  files: FilesSnapshot
  conversations: ConversationsSnapshot
  inbox: InboxSnapshot
  configs: Map<string, RunConfig>
  agents: AgentRecord[]
}

export interface DemoBackendOptions {
  /** Every write the app sends. */
  onWrite(write: DemoWrite): void
  /** The fault the next generation uses, after every change. */
  onFault(fault: DemoFault): void
  /** The state a demo reload carried over; without it the backend starts from the seeds. */
  carried?: ServerSnapshot
}

/** The simulated backend, seeded, behind a transport the app can be given. */
export async function createDemoBackend(options: DemoBackendOptions) {
  const files = createFileStore()
  const convos = createConversations(files)
  const activity = createActivity(convos)
  const inbox = createInbox(files)
  let fault: DemoFault = 'none'
  const setFault = (next: DemoFault) => {
    fault = next
    options.onFault(fault)
  }
  const runs = createRuns({
    convos,
    activity,
    inbox,
    files,
    scripts: SCRIPTS,
    // A fault applies to one generation only.
    takeFault: () => {
      const used = fault
      if (used !== 'none') setFault('none')
      return used
    },
  })
  const carried = options.carried
  const configs = new Map<string, RunConfig>(carried?.configs)
  const agents = carried?.agents ?? initialAgents()
  if (carried) {
    files.restore(carried.files)
    convos.restore(carried.conversations)
    inbox.restore(carried.inbox)
  } else await seedConversations({ convos, files, configs })
  const handle = createRoutes({ convos, activity, inbox, files, runs, agents, configs })
  return {
    transport: createDemoTransport(handle, options.onWrite),
    snapshot: (): ServerSnapshot => ({
      files: files.snapshot(),
      conversations: convos.snapshot(),
      inbox: inbox.snapshot(),
      configs,
      agents,
    }),
    setFault,
    fault: () => fault,
  }
}
