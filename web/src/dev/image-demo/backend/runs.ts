import type { ActivityRun, NativeMessageNode, NativeMessageRow } from '@/shared/types'
import type { DemoFault } from '../protocol'
import type { Activity } from './activity'
import { kindOf, type RunConfig, type RunKind } from './config'
import type { Branch, Conversations } from './conversations'
import type { FileStore } from './files'
import { custom, type RunEvent } from './events'
import { sseData, textStream, type TextSink } from './http'
import { inboxMessageId, type Inbox, type InboxItem } from './inbox'
import { userNode, withRefs, type Turn } from './nodes'

// A run streams its events to every follower and keeps them, so a follower that
// joins late (a reload, a run the server started) replays the run or its current
// round. Rows are committed as each model call or tool ends, as the server does.
export interface Run {
  id: string
  exec: string
  branch: Branch
  config: RunConfig
  kind: RunKind
  startedAt: string
  events: RunEvent[]
  roundStart: number
  sinks: Set<TextSink>
  ended: boolean
  cancelled: boolean
  waits: Set<{ timer: ReturnType<typeof setTimeout>; reject: (e: Error) => void }>
  /** What a cancel keeps of the model call in progress. */
  draft?: () => NativeMessageNode | undefined
}

export class Cancelled extends Error {}

/** A run that ends with RUN_ERROR, as an upstream failure ends it. */
export class RunFailure extends Error {
  constructor(
    message: string,
    readonly code = 'upstream_error'
  ) {
    super(message)
  }
}

export interface RunContext {
  run: Run
  config: RunConfig
  /** The turns this run answers: one, or the ones a wake delivered together. */
  turns: Turn[]
  /** This run's attempt number: a repeated prompt paints other details. */
  variant: number
  /** How the image generation starting now ends; a script takes it as it generates. */
  takeFault(): DemoFault
  files: FileStore
  emit(event: RunEvent): void
  /** Drops every connection following the run, as a network outage does; the run goes on. */
  dropStreams(): void
  wait(ms: number): Promise<void>
  /** Throws once the run was stopped (after work that cannot be interrupted). */
  check(): void
  nodeId(prefix?: string): string
  commit(node: NativeMessageNode): NativeMessageRow
  /** A new model call: the turns waiting for one are delivered first. */
  nextRound(): InboxItem[]
  /** The model call boundary at the end of a reply: the turns waiting for it, if any. */
  pendingRound(): InboxItem[]
  /** Rows on the branch so far, for the token counts a call reports. */
  pathLength(): number
}

export type RunScript = (ctx: RunContext) => Promise<void>

export interface RunDeps {
  convos: Conversations
  activity: Activity
  inbox: Inbox
  files: FileStore
  scripts: Record<RunKind, RunScript>
  takeFault(): DemoFault
}

// A wake waits this long after the run end it follows, as the server's worker does.
const WAKE_DELAY_MS = 700

export function createRuns(deps: RunDeps) {
  const { convos, activity, inbox, files } = deps
  const runs = new Map<string, Run>()
  let seq = 0

  const touch = (branch: Branch) => activity.touch(convos.treeOf(branch))
  const runRef = (run: Run, status: ActivityRun['status']): ActivityRun => ({
    run_id: run.id,
    session_id: run.branch.id,
    status,
    final_message_id: run.branch.head,
  })

  // An event's id is the cursor after it ("gen.offset"); a reconnect names the last it read.
  const cursorAt = (offset: number) => `1.${offset}`
  const offsetOf = (cursor: string) => {
    const match = /^1\.(\d+)$/.exec(cursor)
    return match ? Number(match[1]) : undefined
  }

  const emit = (run: Run, event: RunEvent) => {
    run.events.push(event)
    for (const sink of run.sinks) sink.push(sseData(event, cursorAt(run.events.length)))
  }

  const wait = (run: Run, ms: number) =>
    new Promise<void>((resolve, reject) => {
      if (run.cancelled) return reject(new Cancelled())
      const entry = {
        timer: setTimeout(() => {
          run.waits.delete(entry)
          resolve()
        }, ms),
        reject,
      }
      run.waits.add(entry)
    })

  const deliveredEvent = (it: InboxItem) =>
    custom('inbox_delivered', {
      item: it.item,
      seq: it.seq,
      kind: 'user_message',
      key: it.key,
      message_id: inboxMessageId(it.seq),
      message: { id: inboxMessageId(it.seq), role: 'user', content: it.turn.text },
      ...(it.turn.images.length ? { files: it.turn.images.map((i) => `${i.mime};${i.key}`) } : {}),
      // Aligned with files, '' for an image that quotes nothing; only when one quotes.
      ...(it.turn.images.some((i) => i.quotedRef)
        ? { quoted_refs: it.turn.images.map((i) => i.quotedRef ?? '') }
        : {}),
    })

  // Delivered turns become user rows of the branch; a pure-image run marks them so.
  const appendTurns = (branch: Branch, items: InboxItem[], pureImage: boolean) => {
    for (const it of items) {
      const id = `n${++seq}`
      convos.append(
        branch,
        userNode(id, it.turn, {
          clientId: inboxMessageId(it.seq),
          inboxSeq: it.seq,
          ...(pureImage ? { display: { pure_image: true } } : {}),
        })
      )
      it.turn = withRefs(id, it.turn)
    }
  }

  const context = (run: Run, turns: Turn[]): RunContext => {
    const boundary = (always: boolean) => {
      const items = inbox.claimAtBoundary(run.branch.id)
      if (!always && !items.length) return items
      run.roundStart = run.events.length
      appendTurns(run.branch, items, run.kind === 'pure-image')
      if (items.length) touch(run.branch)
      for (const it of items) emit(run, deliveredEvent(it))
      return items
    }
    return {
      run,
      config: run.config,
      turns,
      variant: ++seq,
      takeFault: deps.takeFault,
      files,
      emit: (event) => emit(run, event),
      dropStreams: () => {
        for (const sink of run.sinks) sink.fail()
        run.sinks.clear()
      },
      wait: (ms) => wait(run, ms),
      check: () => {
        if (run.cancelled) throw new Cancelled()
      },
      nodeId: (prefix = 'msg') => `${prefix}_${run.id.slice(-6)}_${++seq}`,
      commit: (node) => {
        run.draft = undefined
        const row = convos.append(run.branch, node)
        touch(run.branch)
        return row
      },
      nextRound: () => boundary(true),
      pendingRound: () => boundary(false),
      pathLength: () => convos.path(run.branch).length,
    }
  }

  const finish = (run: Run, status: ActivityRun['status']) => {
    run.ended = true
    for (const sink of run.sinks) sink.close()
    run.sinks.clear()
    const branch = run.branch
    const ref = runRef(run, status)
    branch.activeRun = undefined
    branch.latestRun = ref
    if (status !== 'cancelled') branch.unreadRuns = [...branch.unreadRuns, ref]
    branch.updatedAt = new Date().toISOString()
    touch(branch)
    setTimeout(() => wake(branch), WAKE_DELAY_MS)
  }

  const execute = async (run: Run, ctx: RunContext) => {
    try {
      await deps.scripts[run.kind](ctx)
      emit(run, { type: 'RUN_FINISHED', threadId: run.branch.tree, runId: run.id })
      finish(run, 'succeeded')
    } catch (error) {
      if (error instanceof Cancelled) {
        const kept = run.draft?.()
        if (kept) ctx.commit({ ...kept, incomplete: true })
        emit(run, {
          type: 'RUN_FINISHED',
          threadId: run.branch.tree,
          runId: run.id,
          outcome: { type: 'cancelled' },
        })
        finish(run, 'cancelled')
        return
      }
      if (!(error instanceof RunFailure)) console.error('[image-demo] run failed', error)
      const failure =
        error instanceof RunFailure ? error : new RunFailure(String(error), 'internal')
      emit(run, { type: 'RUN_ERROR', code: failure.code, message: failure.message })
      finish(run, 'failed')
    }
  }

  /** Starts a run on `branch` answering `turns`; `delivered` are inbox turns it took. */
  const start = (
    branch: Branch,
    config: RunConfig,
    turns: Turn[],
    opts: { key?: string; delivered?: InboxItem[] } = {}
  ): Run => {
    const kind = kindOf(config)
    const id = opts.key || `run_${Date.now().toString(36)}${++seq}`
    const run: Run = {
      id,
      exec: `exec_${id}`,
      branch,
      config,
      kind,
      startedAt: new Date().toISOString(),
      events: [],
      roundStart: 0,
      sinks: new Set(),
      ended: false,
      cancelled: false,
      waits: new Set(),
    }
    runs.set(id, run)
    branch.activeRun = runRef(run, 'running')
    branch.latestRun = branch.activeRun
    touch(branch)
    const params = config.imageParams
    const imageRun = params && (kind === 'pure-image' || kind === 'multimodal')
    emit(run, {
      type: 'RUN_STARTED',
      threadId: branch.tree,
      runId: id,
      protocolVersion: '1.0',
      metadata: {
        'mochy.profile': 3,
        'mochy.sessionId': branch.id,
        'mochy.execId': run.exec,
        'mochy.mode': config.mode,
        'mochy.model': config.model,
        ...(config.agentId
          ? { 'mochy.agentId': config.agentId, 'mochy.agentName': config.agentName }
          : {}),
        ...(imageRun
          ? {
              'mochy.imageParams': {
                ...(params.aspect_ratio ? { aspectRatio: params.aspect_ratio } : {}),
                ...(params.resolution ? { resolution: params.resolution } : {}),
                ...(params.quality ? { quality: params.quality } : {}),
                ...(params.background ? { background: params.background } : {}),
                ...(params.n ? { n: params.n } : {}),
              },
            }
          : {}),
        'mochy.startedAt': run.startedAt,
      },
    })
    for (const it of opts.delivered ?? []) emit(run, deliveredEvent(it))
    void execute(run, context(run, turns))
    return run
  }

  /** After a run end: what waited in the inbox starts the branch's next run. */
  const wake = (branch: Branch) => {
    if (branch.deleted || branch.activeRun) return
    const items = inbox.claimAtAdmission(branch.id)
    const first = items[0]
    if (!first) return
    appendTurns(branch, items, kindOf(first.config) === 'pure-image')
    start(
      branch,
      first.config,
      items.map((it) => it.turn),
      { delivered: items }
    )
  }

  return {
    start,
    wakeSoon: (branch: Branch) => setTimeout(() => wake(branch), WAKE_DELAY_MS),
    get: (id: string) => runs.get(id),
    active: (branchId: string) =>
      [...runs.values()].find((run) => run.branch.id === branchId && !run.ended),
    cancel(run: Run) {
      if (run.ended || run.cancelled) return
      run.cancelled = true
      for (const entry of run.waits) {
        clearTimeout(entry.timer)
        entry.reject(new Cancelled())
      }
      run.waits.clear()
    },
    /**
     * The run's events as SSE: all of them, RUN_STARTED and the round in progress, or what
     * came after `cursor`. A cursor resume says where it resumed and where the stream head
     * was (resumeCursor, liveCursor), and marks the end of the backlog with replay_end; a
     * cursor the run never gave is a lost one: resumeCursor alone, and the client resyncs.
     */
    follow(run: Run, from: 'start' | 'round', cursor?: string) {
      const [started, ...rest] = run.events as [RunEvent, ...RunEvent[]]
      const after = cursor === undefined ? undefined : offsetOf(cursor)
      return textStream((sink) => {
        const send = (event: RunEvent, offset: number) =>
          sink.push(sseData(event, cursorAt(offset)))
        if (cursor !== undefined) {
          const known = after !== undefined && after <= run.events.length
          const live = cursorAt(run.events.length)
          sink.push(
            sseData({
              ...started,
              metadata: {
                ...(started.metadata as object),
                'mochy.resumeCursor': cursor,
                ...(known ? { 'mochy.liveCursor': live } : {}),
              },
            })
          )
          if (known) {
            for (let i = Math.max(1, after); i < run.events.length; i++)
              send(run.events[i] as RunEvent, i + 1)
            if (after < run.events.length) sink.push(sseData(custom('replay_end', {})))
          }
        } else {
          const first = from === 'round' ? Math.max(1, run.roundStart) : 1
          send(started, 1)
          rest.slice(first - 1).forEach((event, i) => send(event, first + i + 1))
        }
        if (run.ended) return sink.close()
        run.sinks.add(sink)
        return () => run.sinks.delete(sink)
      })
    },
  }
}

export type Runs = ReturnType<typeof createRuns>
