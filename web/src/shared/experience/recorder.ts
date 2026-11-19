import axios from 'axios'
import { ref } from 'vue'
import { getRuntimeApiOrigin, getRuntimeApiUrl, isAuthEnabled } from '@/shared/api/base'
import { decorateTransport, transportFetch, type Transport } from '@/shared/api/transport'
import { SseParser } from '@/shared/api/sse/parser'
import type { SseMessage } from '@/shared/api/sse/types'
import { randomUUID } from '@/shared/utils/randomUUID'
import {
  encodeBytes,
  redactSecrets,
  requestKey,
  SCHEMA_VERSION,
  type ClientKind,
  type Identity,
  type RecordingEvent,
  type SnapshotExchange,
} from '@/shared/experience/types'

// A recording is one turn: a send/regenerate/continue/edit call until its
// promise settles. It holds where the turn started (its session's history),
// the actions on its conversation, the chat streams of its run and its
// session's history reads, and uploads as one PUT once sealed.
const wallNow = Date.now.bind(Date)
const monotonicNow = performance.now.bind(performance)
const origin = monotonicNow()
const page = randomUUID()
const encoder = new TextEncoder()

export const RECORDING_LIMITS = {
  // Encoded size of one turn; the upload must stay under the 20MB body limit.
  turnBytes: 16 << 20,
  // Sessions whose last history read is kept for the next turn's snapshot.
  stateSessions: 20,
}

export interface TurnEntry {
  conversationId: string
  treeId?: string
  // The branch the run names; undefined for a conversation the server has not seen.
  sessionId?: string
}
export interface TurnSummary {
  title: string
  preview: string
  model: string
}
interface Turn extends TurnEntry {
  id: string
  owner: string
  // Every id the turn's conversation goes by: entry, promoted entry, session, tree.
  ids: Set<string>
  runId?: string
  claimed: boolean
  started: boolean
  paused: boolean
  truncated: boolean
  sealed: boolean
  bytes: number
  events: RecordingEvent[]
  summary: (ids: Set<string>) => TurnSummary
}
interface TurnUpload {
  schema_version: typeof SCHEMA_VERSION
  summary: TurnSummary
  events: RecordingEvent[]
}
interface TurnRow {
  id: string
  owner: string
  upload: TurnUpload
}

let disabled = false
let sequence = 0
let owner = () => ''
let snapshot = (_conversationId: string): unknown => ({})
let device = ''
export const recordingError = ref('')
const ownerKey = () => `${getRuntimeApiOrigin()}|${owner()}`

// Consent is bound to the account it was confirmed for; before that it is unknown.
let confirmed: { owner: string; enabled: boolean } | undefined
const consentOn = () => confirmed?.owner === owner() && confirmed.enabled

// Open turns in the order they opened (claims bind the earliest).
const open = new Set<Turn>()

function build(
  kind: ClientKind,
  body?: Uint8Array,
  meta?: Record<string, unknown>,
  identity: Identity = {},
  connectionID?: string
): RecordingEvent {
  let metadata: Record<string, unknown> | undefined
  try {
    // Snapshot now: Vue proxies cannot be stored in IndexedDB, and mutable
    // caller-owned metadata must not change before the turn is sealed.
    metadata = meta ? (JSON.parse(JSON.stringify(meta)) as Record<string, unknown>) : undefined
  } catch (error) {
    metadata = { recording_error: `Metadata snapshot failed: ${String(error)}` }
  }
  return {
    ...identity,
    id: randomUUID(),
    recording_id: '',
    source: 'client',
    kind,
    connection_id: connectionID,
    device_id: device,
    page_id: page,
    sequence: ++sequence,
    at: new Date(wallNow()).toISOString(),
    offset_ms: monotonicNow() - origin,
    ...(body ? { body: encodeBytes(body) } : {}),
    meta: metadata,
  }
}
const recording = (turn: Turn) => !turn.sealed && !turn.paused
// Past the size limit no more bodies are kept; the seal marks the turn truncated.
function append(turn: Turn, event: RecordingEvent) {
  if (!recording(turn)) return
  if (event.body !== undefined) {
    if (turn.truncated) return
    const bytes = encoder.encode(JSON.stringify(event)).byteLength
    if (turn.bytes + bytes > RECORDING_LIMITS.turnBytes) {
      turn.truncated = true
      return
    }
    turn.bytes += bytes
  } else {
    turn.bytes += encoder.encode(JSON.stringify(event)).byteLength
  }
  turn.events.push(event)
}
const turnsOf = (id: string | undefined) =>
  id ? [...open].filter((turn) => recording(turn) && turn.ids.has(id)) : []

/** Record a chat action into the open turns of its conversation. */
export function recordAction(
  action: string,
  args: unknown[],
  conversationId: string | undefined,
  identity: Identity = {}
) {
  if (disabled) return
  const turns = turnsOf(conversationId)
  if (!turns.length) return
  const event = build('ui_action', undefined, { action, args }, identity)
  for (const turn of turns) append(turn, event)
}

/**
 * Open a turn for an entry call, when consent is on for this account. The
 * returned seal is called once the call's promise settles.
 */
export function openTurn(
  entry: TurnEntry,
  action: string,
  args: unknown[],
  summary: (ids: Set<string>) => TurnSummary,
  identity: Identity = {}
): () => void {
  if (disabled || !consentOn()) {
    recordAction(action, args, entry.conversationId, identity)
    return () => {}
  }
  const ids = [entry.conversationId, entry.sessionId, entry.treeId].filter(
    (id): id is string => !!id
  )
  const turn: Turn = {
    ...entry,
    id: randomUUID(),
    owner: ownerKey(),
    ids: new Set(ids),
    claimed: false,
    started: false,
    paused: false,
    truncated: false,
    sealed: false,
    bytes: 0,
    events: [],
    summary,
  }
  append(
    turn,
    build('client_snapshot', undefined, {
      state: snapshot(entry.conversationId),
      api: startingHistory(entry.sessionId),
      viewport: { width: innerWidth, height: innerHeight, dpr: devicePixelRatio },
      version: import.meta.env.VITE_COMMIT_HASH ?? 'development',
    })
  )
  open.add(turn)
  recordAction(action, args, entry.conversationId, identity)
  return () => seal(turn)
}

// A value the client draws at random (an id it sends). A constructed scenario
// scripts it, and replay hands it back in order, so replayed requests and the
// state they key match the scenario. A recorded turn does not keep it.
let recordedValues: ((name: string) => string | undefined) | undefined
/** Replay installs the scripted values; undefined restores drawing. */
export function setRecordedValueSource(source?: (name: string) => string | undefined) {
  recordedValues = source
}
export function recordedValue(name: string, draw: () => string): string {
  return recordedValues?.(name) ?? draw()
}

/**
 * Apply the consent the server confirmed for the current account. Turning it
 * off pauses this account's open turns: they keep what they hold and upload.
 */
export function setRecordingConsent(enabled: boolean) {
  if (disabled) return
  const who = owner()
  const was = confirmed?.owner === who ? confirmed.enabled : undefined
  confirmed = { owner: who, enabled }
  if (was && !enabled)
    for (const turn of open)
      if (turn.owner === ownerKey() && recording(turn)) {
        append(turn, build('recording_paused', undefined, { reason: 'consent disabled' }))
        turn.paused = true
      }
  void flushRecordings()
}
export function disableRecordingForReplay() {
  disabled = true
  confirmed = undefined
  open.clear()
}
/** Who records, and the minimal client state a turn starts from. */
export function configureRecording(
  getOwner: () => string,
  getSnapshot: (conversationId: string) => unknown
) {
  owner = getOwner
  snapshot = getSnapshot
  device = localStorage.getItem('experience-device-id') ?? randomUUID()
  localStorage.setItem('experience-device-id', device)
}

// A turn whose run never started (queued, joined a running branch, refused,
// failed) has nothing to show and is dropped.
function seal(turn: Turn) {
  if (turn.sealed) return
  open.delete(turn)
  turn.sealed = true
  if (!turn.started) return
  if (turn.truncated)
    turn.events.push(build('recording_error', undefined, { recording_error: 'truncated' }))
  const thread = turn.treeId
  const events = turn.events.map((event) => ({
    ...event,
    recording_id: turn.id,
    ...(!event.thread_id && thread ? { thread_id: thread } : {}),
  }))
  const row: TurnRow = {
    id: turn.id,
    owner: turn.owner,
    upload: { schema_version: SCHEMA_VERSION, summary: turn.summary(turn.ids), events },
  }
  sealed.set(row.id, row)
  persist(row)
  void flushRecordings()
}

const OUTBOX_FLAG = 'experience-outbox-used'
// Non-participants never open IndexedDB; the flag survives reloads so turns
// sealed before a reload still upload.
function outboxUsed(): boolean {
  try {
    return localStorage.getItem(OUTBOX_FLAG) === '1'
  } catch {
    return false
  }
}
function setOutboxUsed(used: boolean) {
  try {
    if (used) localStorage.setItem(OUTBOX_FLAG, '1')
    else localStorage.removeItem(OUTBOX_FLAG)
  } catch {
    /* Storage blocked: sealed turns still upload from memory. */
  }
}
let database: Promise<IDBDatabase> | undefined
function db(): Promise<IDBDatabase> {
  return (database ??= new Promise((resolve, reject) => {
    const request = indexedDB.open('experience-turns-v2', 1)
    request.onupgradeneeded = () =>
      request.result.createObjectStore('turns', { keyPath: 'id' }).createIndex('owner', 'owner')
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => {
      database = undefined
      reject(request.error)
    }
  }))
}
function outbox<T>(mode: IDBTransactionMode, run: (store: IDBObjectStore) => IDBRequest<T>) {
  return db().then(
    (database) =>
      new Promise<T>((resolve, reject) => {
        const tx = database.transaction('turns', mode)
        const request = run(tx.objectStore('turns'))
        tx.oncomplete = () => resolve(request.result)
        tx.onerror = () => reject(tx.error)
        tx.onabort = () => reject(tx.error)
      })
  )
}

// Sealed turns not yet uploaded; the outbox copy survives a reload.
const sealed = new Map<string, TurnRow>()
function persist(row: TurnRow) {
  setOutboxUsed(true)
  void outbox('readwrite', (store) => store.put(row))
    .then(() => {
      // Uploaded while it was being written: the copy is stale.
      if (!sealed.has(row.id)) return forget(row.id)
    })
    .catch((error: unknown) => {
      recordingError.value = `录制暂存失败：${String(error)}`
    })
}
async function forget(id: string) {
  sealed.delete(id)
  if (!outboxUsed()) return
  // A copy left behind uploads again; the PUT is idempotent.
  await outbox('readwrite', (store) => store.delete(id)).catch(() => undefined)
}

// Transient failures back off from 1s, doubling up to a minute. Direct
// triggers (a seal, consent, online, visibility) try at once.
const RETRY_MAX_MS = 60_000
let retryDelay = 0
let retryTimer: ReturnType<typeof setTimeout> | undefined
function retryLater(reason: string) {
  retryDelay = Math.min(RETRY_MAX_MS, Math.max(1000, retryDelay * 2))
  recordingError.value = `录制等待重传：${reason}`
  clearTimeout(retryTimer)
  retryTimer = setTimeout(() => void flushRecordings(), retryDelay)
}
// Worth retrying: the turn may be accepted later. Any other non-2xx is a verdict.
const retryable = (status: number) =>
  status === 401 || status === 408 || status === 429 || status >= 500
const retryReason = (status: number) =>
  status === 401 ? '登录已失效，重新登录后继续上传' : `HTTP ${status}`

let uploading = false
// A trigger during an upload (a turn sealed meanwhile) runs once more after it.
let again = false
/**
 * Upload sealed turns. Not gated by the current consent: what was captured
 * while consent was on still uploads (the server judges by capture time). Only
 * the authenticated account's own turns are sent, one PUT each.
 */
export async function flushRecordings() {
  if (disabled) return
  if (uploading) return void (again = true)
  const key = ownerKey()
  if (![...sealed.values()].some((row) => row.owner === key) && !outboxUsed()) return
  uploading = true
  try {
    let stored: IDBValidKey[] = []
    if (outboxUsed())
      try {
        stored = await outbox('readonly', (store) => store.index('owner').getAllKeys(key))
      } catch {
        /* Unreadable outbox: memory turns still upload. */
      }
    const ids = new Set([
      ...[...sealed.values()].filter((row) => row.owner === key).map((row) => row.id),
      ...stored.map(String),
    ])
    let refused = false
    for (const id of ids) {
      const row =
        sealed.get(id) ?? (await outbox<TurnRow | undefined>('readonly', (store) => store.get(id)))
      if (!row) continue
      // Signed into another account meanwhile: its turns wait for it.
      if (ownerKey() !== key) return
      const response = await transportFetch(
        getRuntimeApiUrl(`/api/v1/experience/turns/${encodeURIComponent(id)}`),
        {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          ...(isAuthEnabled ? { credentials: 'include' as const } : {}),
          // sent_at lets the server correct device clock skew when it judges each
          // event's capture time against the consent periods.
          body: JSON.stringify({ ...row.upload, sent_at: new Date(wallNow()).toISOString() }),
        }
      )
      if (retryable(response.status)) return retryLater(retryReason(response.status))
      await forget(id)
      if (!response.ok) {
        refused = true
        recordingError.value = `录制上传被服务端拒绝（HTTP ${response.status}）`
      }
    }
    retryDelay = 0
    if (!refused) recordingError.value = ''
    if (!sealed.size && outboxUsed()) {
      const left = await outbox('readonly', (store) => store.count())
      if (!left) setOutboxUsed(false)
    }
  } catch (error) {
    retryLater(String(error))
  } finally {
    uploading = false
    if (again) {
      again = false
      void flushRecordings()
    }
  }
}

// Chat streams: a run's POST and the resume of a branch's event stream. The
// activity feed and the preferences stream are not AI output.
const STREAM_URL = /\/api\/v1\/(chat|sessions\/(?!activity\/)[^/]+\/events)(\?|$)/
const bytesOf = (data: unknown) => {
  let value = data
  if (typeof data === 'string') {
    if (!data) return new Uint8Array()
    // Request bodies arrive serialized; credentials are masked either way.
    try {
      value = JSON.parse(data) as unknown
    } catch {
      return encoder.encode(data)
    }
  }
  return encoder.encode(JSON.stringify(redactSecrets(value ?? null)))
}

// The earliest open turn a run's POST belongs to: the one already holding the
// run (an admission retry), else the earliest unclaimed one of its session,
// else of its tree (a send from a map view names the node's branch).
function claim(input: { threadId?: string; sessionId?: string; runId?: string }) {
  const turns = [...open]
  const turn =
    turns.find((t) => !!input.runId && t.runId === input.runId) ??
    turns.find((t) => !t.claimed && t.sessionId === input.sessionId) ??
    turns.find((t) => !t.claimed && !!input.threadId && t.treeId === input.threadId)
  if (!turn) return undefined
  turn.claimed = true
  turn.runId = input.runId
  return turn
}

function streamRecorder(url: string, init: RequestInit) {
  const connection = randomUUID()
  const requestBody = typeof init.body === 'string' ? init.body : ''
  const path = new URL(url, location.origin)
  const resumed = path.pathname.match(/\/sessions\/([^/]+)\/events$/)
  let identity: Identity = {}
  let turn: Turn | undefined
  // A resume belongs to the turn whose run its first RUN_STARTED names; until
  // then its events wait here.
  let pending: RecordingEvent[] | undefined
  if (resumed?.[1]) {
    identity.session_id = decodeURIComponent(resumed[1])
    pending = []
  } else {
    try {
      const input = JSON.parse(requestBody) as {
        threadId?: string
        sessionId?: string
        runId?: string
      }
      identity = { thread_id: input.threadId, session_id: input.sessionId, run_id: input.runId }
      turn = claim(input)
    } catch {
      /* Not a run request. */
    }
    if (!turn) return undefined
  }
  const emit = (kind: ClientKind, body?: Uint8Array, meta?: Record<string, unknown>) => {
    if (!turn && !pending) return
    const event = build(kind, body, meta, identity, connection)
    if (turn) append(turn, event)
    else pending?.push(event)
  }
  const started = (event: Record<string, unknown>) => {
    const runId = String(event.runId ?? identity.run_id ?? '')
    identity = {
      ...identity,
      thread_id: String(event.threadId ?? identity.thread_id ?? ''),
      session_id: String(event.sessionId ?? identity.session_id ?? ''),
      run_id: runId,
    }
    if (!turn && pending) {
      turn = [...open].find((t) => t.claimed && !!runId && t.runId === runId)
      // Another run's stream (a wake, another tab) is not this turn's.
      if (turn) for (const held of pending) append(turn, { ...held, ...identity })
      pending = undefined
    }
    if (!turn || turn.runId !== runId) return
    turn.started = true
    if (identity.thread_id) {
      turn.treeId ??= identity.thread_id
      turn.ids.add(identity.thread_id)
    }
    if (identity.session_id) turn.ids.add(identity.session_id)
  }
  let parser: SseParser | undefined
  let decoder: TextDecoder | undefined
  let runError: Record<string, unknown> | undefined
  const message = (sse: SseMessage) => {
    try {
      const event = JSON.parse(sse.data) as Record<string, unknown>
      if (event.type === 'RUN_STARTED') {
        started(event)
        emit('stream_identity', undefined, { sse_id: sse.id })
      }
      // A stop is not an error of the run.
      if (event.type === 'RUN_ERROR' && event.code !== 'cancelled')
        runError = { message: event.message, code: event.code }
    } catch {
      /* Parsing belongs to the production parser; raw bytes were already saved. */
    }
  }
  let ended = false
  emit('stream_open', bytesOf(requestBody), {
    url: path.pathname + path.search,
    method: init.method ?? 'GET',
  })
  return {
    response(response: Response) {
      const meta = { status: response.status, content_type: response.headers.get('content-type') }
      emit('stream_response', undefined, meta)
    },
    chunk(bytes: Uint8Array) {
      if (!turn && !pending) return
      emit('stream_chunk', bytes)
      // Identity only: the production parser owns the stream.
      parser ??= new SseParser()
      decoder ??= new TextDecoder()
      parser.push(decoder.decode(bytes, { stream: true })).forEach(message)
    },
    end(error?: unknown) {
      if (ended) return
      ended = true
      emit('stream_end', undefined, {
        error: error ? String(error) : '',
        ...(runError ? { run_error: runError } : {}),
      })
    },
  }
}

function recordFetch(inner: typeof fetch): typeof fetch {
  return async (input, init = {}) => {
    const url = input instanceof Request ? input.url : String(input)
    // Only a turn already open can own a stream.
    if (!open.size || !STREAM_URL.test(url)) return inner(input, init)
    const method = init.method ?? (input instanceof Request ? input.method : 'GET')
    const recording = streamRecorder(url, { ...init, method })
    if (!recording) return inner(input, init)
    let response: Response
    try {
      response = await inner(input, init)
    } catch (error) {
      recording.end(error)
      throw error
    }
    recording.response(response)
    if (!response.body) {
      recording.end()
      return response
    }
    // Copy each chunk as reader.read() returns it, before decoding or SSE parsing.
    const reader = response.body.getReader()
    const body = new ReadableStream<Uint8Array>(
      {
        async pull(controller) {
          try {
            const { done, value } = await reader.read()
            if (done) {
              recording.end()
              controller.close()
              return
            }
            recording.chunk(value)
            controller.enqueue(value)
          } catch (error) {
            recording.end(error)
            controller.error(error)
          }
        },
        cancel(reason) {
          recording.end(reason ?? 'AbortError')
          return reader.cancel(reason)
        },
      },
      { highWaterMark: 0 }
    )
    return new Response(body, {
      status: response.status,
      statusText: response.statusText,
      headers: response.headers,
    })
  }
}

// The one API call a turn records: its session's history (GET /sessions/:id,
// no subpath). Read when the turn opens, it is where the turn starts; read
// after the stream ends, it is where the turn lands.
const HISTORY_PATH = /^\/api\/v1\/sessions\/(?!(?:active|activity)$)([^/]+)$/
// Each session's last history read (20 sessions), kept whether or not anyone
// records. The raw reply is kept by reference (strings are immutable), so
// masking and encoding are paid only when a turn opens.
type History = { key: string; status: number; raw: string; at: number }
const histories = new Map<string, History>()
function remember(session: string, history: History) {
  histories.delete(session)
  histories.set(session, history)
  for (const oldest of histories.keys()) {
    if (histories.size <= RECORDING_LIMITS.stateSessions) break
    histories.delete(oldest)
  }
}
function startingHistory(sessionId?: string): SnapshotExchange[] {
  const history = sessionId ? histories.get(sessionId) : undefined
  if (!history) return []
  return [
    {
      key: history.key,
      status: history.status,
      body: encodeBytes(bytesOf(history.raw)),
      at: new Date(history.at).toISOString(),
    },
  ]
}

function recordAdapter(inner: Transport['adapter']): Transport['adapter'] {
  return async (config) => {
    const method = config.method?.toUpperCase() ?? 'GET'
    const path = new URL(config.url ?? '', location.origin).pathname
    const match = method === 'GET' ? path.match(HISTORY_PATH) : null
    if (!match?.[1]) return inner(config)
    const session = decodeURIComponent(match[1])
    const turns = turnsOf(session)
    const key = requestKey(method, config.url ?? '', config.params)
    const id = randomUUID()
    if (turns.length) {
      const meta = { url: config.url, method, params: config.params, key }
      const request = build('api_request', bytesOf(config.data), meta, {}, id)
      for (const turn of turns) append(turn, request)
    }
    const respond = (status: number, data: unknown) => {
      if (!turns.length) return
      const event = build('api_response', bytesOf(data), { url: config.url, status }, {}, id)
      for (const turn of turns) append(turn, event)
    }
    try {
      const response = await inner(config)
      // Only an immutable raw reply is kept; a parsed object may be changed in place.
      if (typeof response.data === 'string')
        remember(session, { key, status: response.status, raw: response.data, at: wallNow() })
      respond(response.status, response.data)
      return response
    } catch (error) {
      if (axios.isAxiosError(error) && error.response)
        respond(error.response.status, error.response.data)
      throw error
    }
  }
}
/** Recording is a decorator on the I/O seam; it wraps whatever implementation is active. */
const recordingDecorator = (inner: Transport): Transport => ({
  fetch: recordFetch(inner.fetch),
  adapter: recordAdapter(inner.adapter),
})

export function installRecording() {
  try {
    // The pre-turn outbox: started, never awaited.
    indexedDB.deleteDatabase('experience-recordings-v1')
  } catch {
    /* No IndexedDB: nothing to clear. */
  }
  const undecorate = decorateTransport(recordingDecorator)
  const flush = () => void flushRecordings()
  window.addEventListener('online', flush)
  document.addEventListener('visibilitychange', flush)
  return () => {
    undecorate()
    clearTimeout(retryTimer)
    window.removeEventListener('online', flush)
    document.removeEventListener('visibilitychange', flush)
  }
}
