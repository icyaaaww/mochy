// The conversation list the page loads: one native activity snapshot, keyed by tree,
// each tree listing its entries (one per leaf branch). Each conversation here is
// a tree with a single branch whose id is the conversation's id.
export interface E2EConversation {
  id: string
  title: string
  last_message?: string
  created_at: string
  updated_at: string
  activity?: Record<string, unknown>
}

export interface NativeMessagePart {
  t: 'text' | 'reasoning' | 'image' | 'file' | 'tool_call' | 'tool_result'
  text?: string
  call?: string
  name?: string
  args?: string
  key?: string
  url?: string
  mime?: string
  data?: string
  ref?: string
  quoted_ref?: string
  source_ref?: string
  origin_key?: string
}

export interface NativeMessageRow {
  no: number
  parent_no: number
  branch_id: string
  created_at: string
  starts_branch: boolean
  node: {
    id: string
    role: 'user' | 'assistant' | 'tool' | 'system'
    parts: NativeMessagePart[]
    origin?: {
      run?: string
      mode?: string
      model?: string
      upstream?: string
      agent?: string
      agent_name?: string
    }
    client_id?: string
    usage?: {
      input: number
      cache_read: number
      cache_write: number
      output: number
      reasoning: number
      total: number
    }
    display?: Record<string, unknown>
    view: { uid?: string; notice?: boolean; inbox_seq?: number }
  }
}

export const activitySnapshot = (...conversations: E2EConversation[]) => ({
  trees: Object.fromEntries(
    conversations.map((c) => {
      const run = { running: false, has_unread: false, unread_runs: [], ...c.activity }
      return [
        `tree_${c.id}`,
        {
          version: 1,
          branches: [
            {
              branch_id: c.id,
              tree_id: `tree_${c.id}`,
              title: c.title,
              last_message: c.last_message ?? '',
              pinned: false,
              created_at: c.created_at,
              updated_at: c.updated_at,
              ...run,
            },
          ],
        },
      ]
    })
  ),
})

export const activityStreamBody = (snapshot: { trees: Record<string, unknown> }) =>
  `event: snapshot\ndata: ${JSON.stringify(snapshot)}\n\n`

// Matches native backend HTTP routes without catching Vite dev module URLs like /src/**/api/*.ts.
export const isApiRequest = (url: URL) => url.pathname.startsWith('/api/')

export const preferenceResponses: Record<string, unknown> = {
  '/api/memory/settings': { enabled: false, model: '' },
  '/api/experience/consent': { enabled: false },
  '/api/model/settings': { manual_channel_switch: false },
}

export const baseApiResponses: Record<string, unknown> = {
  '/api/capabilities': {
    form: 'single',
    identity: 'local',
    sandboxes: ['docker'],
    web_search: true,
    blob_public_url: false,
    cloud_space: true,
  },
  '/api/models': [],
  '/api/channels': [],
  '/api/channels/official': { channels: [] },
  '/api/request-formats': { formats: [] },
  ...preferenceResponses,
}

export const nativeUserRow = (
  branchId: string,
  no: number,
  text: string,
  opts: { parentNo?: number; createdAt?: string; clientId?: string; inboxSeq?: number } = {}
): NativeMessageRow => ({
  no,
  parent_no: opts.parentNo ?? (no > 1 ? no - 1 : 0),
  branch_id: branchId,
  created_at: opts.createdAt ?? '2026-09-24T00:00:00Z',
  starts_branch: false,
  node: {
    id: '',
    role: 'user',
    parts: text ? [{ t: 'text', text }] : [],
    ...(opts.clientId ? { client_id: opts.clientId } : {}),
    view: {
      ...(opts.clientId ? { uid: opts.clientId } : {}),
      ...(opts.inboxSeq ? { inbox_seq: opts.inboxSeq } : {}),
    },
  },
})

export const nativeAssistantRow = (
  branchId: string,
  no: number,
  text: string,
  opts: {
    parentNo?: number
    createdAt?: string
    id?: string
    model?: string
    mode?: string
    agent?: string
    agentName?: string
    parts?: NativeMessagePart[]
    usage?: NativeMessageRow['node']['usage']
  } = {}
): NativeMessageRow => ({
  no,
  parent_no: opts.parentNo ?? (no > 1 ? no - 1 : 0),
  branch_id: branchId,
  created_at: opts.createdAt ?? '2026-09-24T00:00:00Z',
  starts_branch: false,
  node: {
    id: opts.id ?? '',
    role: 'assistant',
    parts: opts.parts ?? (text ? [{ t: 'text', text }] : []),
    origin: {
      ...(opts.mode ? { mode: opts.mode } : {}),
      ...(opts.model ? { model: opts.model } : {}),
      ...(opts.agent ? { agent: opts.agent } : {}),
      ...(opts.agentName ? { agent_name: opts.agentName } : {}),
    },
    ...(opts.usage ? { usage: opts.usage } : {}),
    view: { ...(opts.id ? { uid: opts.id } : {}) },
  },
})

export const nativeToolRow = (
  branchId: string,
  no: number,
  callId: string,
  content: string,
  opts: { parentNo?: number; createdAt?: string; display?: Record<string, unknown> } = {}
): NativeMessageRow => ({
  no,
  parent_no: opts.parentNo ?? (no > 1 ? no - 1 : 0),
  branch_id: branchId,
  created_at: opts.createdAt ?? '2026-09-24T00:00:00Z',
  starts_branch: false,
  node: {
    id: '',
    role: 'tool',
    parts: [{ t: 'tool_result', call: callId, text: content }],
    ...(opts.display ? { display: opts.display } : {}),
    view: {},
  },
})

export const branchMessages = (
  branchId: string,
  treeId: string,
  messages: NativeMessageRow[],
  instructionsHash?: string
) => ({
  branch_id: branchId,
  tree_id: treeId,
  messages,
  context_start: null,
  ...(instructionsHash ? { instructions_hash: instructionsHash } : {}),
})

export const treeMessages = (treeId: string, branchId: string, messages: NativeMessageRow[]) => ({
  tree_id: treeId,
  branches: [{ branch_id: branchId, messages }],
})
