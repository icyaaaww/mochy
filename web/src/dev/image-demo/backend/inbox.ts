import { kindOf, type RunConfig } from './config'
import type { FileStore } from './files'
import type { Turn } from './nodes'

// The branch inbox, with the server's rules (inbox/domain, run/app/admit.go):
// a turn queued under a pure-image run, or one whose own model makes only images,
// waits for a run end; an image-only turn is isolated and runs alone; at a model
// call boundary every pending turn that is not waiting for a run end is delivered.

export interface InboxItem {
  item: string
  seq: number
  branch: string
  key: string
  deliver: 'next_call' | 'run_end'
  status: 'queued' | 'delivered' | 'withdrawn'
  turn: Turn
  queuedAt: string
  /** The config its request resolved, for the run that delivers it. */
  config: RunConfig
  isolated: boolean
  settledAt?: number
}

export interface InboxSnapshot {
  items: InboxItem[]
  seq: number
}

const CLAIM_BATCH = 8
const LISTED_SETTLED = 5

export const inboxMessageId = (seq: number) => `inbox_${seq}`

export function createInbox(files: FileStore) {
  const items: InboxItem[] = []
  let seq = 0

  const pending = (branch: string) =>
    items
      .filter((it) => it.branch === branch && it.status === 'queued')
      .sort((a, b) => a.seq - b.seq)

  const view = (it: InboxItem) => ({
    item: it.item,
    branch: it.branch,
    seq: it.seq,
    deliver: it.deliver,
    status: it.status,
    key: it.key,
    ...(it.status === 'delivered' ? { message_id: inboxMessageId(it.seq) } : {}),
    message: {
      text: it.turn.text,
      ...(it.turn.images.length
        ? {
            images: it.turn.images.map((image) => {
              const url = files.sign(image.key)
              return {
                key: image.key,
                ...(url ? { url } : {}),
                mime_type: image.mime,
                ...(image.quotedRef ? { quoted_ref: image.quotedRef } : {}),
              }
            }),
          }
        : {}),
    },
    queued_at: it.queuedAt,
    model: it.config.model,
    ...(it.config.imageParams ? { image_params: it.config.imageParams } : {}),
    ...(it.isolated ? { isolated: true } : {}),
  })

  const settle = (it: InboxItem, status: 'delivered' | 'withdrawn') => {
    it.status = status
    it.settledAt = Date.now()
  }

  return {
    view,
    pending,
    snapshot: (): InboxSnapshot => ({ items: [...items], seq }),
    restore(snapshot: InboxSnapshot) {
      items.push(...snapshot.items)
      seq = snapshot.seq
    },
    find: (id: string) => items.find((it) => it.item === id),
    byKey: (branch: string, key: string) =>
      items.find((it) => it.branch === branch && it.key === key),
    queue(
      branch: string,
      key: string,
      turn: Turn,
      config: RunConfig,
      asked: string,
      underPureImageRun: boolean
    ) {
      const isolated = kindOf(config) === 'pure-image'
      const n = ++seq
      const it: InboxItem = {
        item: `item-${n}`,
        seq: n,
        branch,
        key,
        deliver: isolated || underPureImageRun || asked === 'run_end' ? 'run_end' : 'next_call',
        status: 'queued',
        turn,
        queuedAt: new Date().toISOString(),
        config,
        isolated,
      }
      items.push(it)
      return it
    },
    list(branch: string, key?: string) {
      const own = items.filter((it) => it.branch === branch)
      if (key) return own.filter((it) => it.key === key).map(view)
      const settled = own
        .filter((it) => it.status !== 'queued')
        .sort((a, b) => (b.settledAt ?? 0) - (a.settledAt ?? 0))
        .slice(0, LISTED_SETTLED)
      return [...pending(branch), ...settled].sort((a, b) => a.seq - b.seq).map(view)
    },
    /** Changes when a pending turn is delivered; an error code when it cannot. */
    setDelivery(it: InboxItem, deliver: string): 'not_pending' | 'not_promotable' | undefined {
      if (it.status !== 'queued') return 'not_pending'
      if (it.isolated && deliver !== 'run_end') return 'not_promotable'
      it.deliver = deliver === 'run_end' ? 'run_end' : 'next_call'
      return undefined
    },
    withdraw(it: InboxItem) {
      if (it.status !== 'queued') return false
      settle(it, 'withdrawn')
      return true
    },
    /** What a model call boundary of a running run takes. */
    claimAtBoundary(branch: string) {
      const claimed = pending(branch)
        .filter((it) => it.deliver === 'next_call')
        .slice(0, CLAIM_BATCH)
      for (const it of claimed) settle(it, 'delivered')
      return claimed
    },
    /** What a new run takes at admission: an isolated turn alone, else the turns before one. */
    claimAtAdmission(branch: string) {
      const queued = pending(branch)
      const first = queued[0]
      if (!first) return []
      const stop = queued.findIndex((it) => it.isolated)
      const claimed = first.isolated
        ? [first]
        : queued.slice(0, Math.min(stop < 0 ? queued.length : stop, CLAIM_BATCH))
      for (const it of claimed) settle(it, 'delivered')
      return claimed
    },
  }
}

export type Inbox = ReturnType<typeof createInbox>
