import type { NativeAgentSelection, NativeMessageRow } from '@/shared/types'
import { imageInputLimit } from '@/shared/models/imageCapabilities'
import { formatAttachmentUri, parseAttachmentUri } from '@/shared/uri/resourceUri'
import { findModel } from './catalog'
import { resolveConfig, type RunConfig } from './config'
import { imageOn, titleOf, type Branch } from './conversations'
import type { FileStore } from './files'
import { bodyOf, failure, json, type DemoRequest, type DemoResponse } from './http'
import { userNode, withRefs, type Turn, type TurnImage } from './nodes'
import type { Run } from './runs'
import type { RouteDeps } from './routes'

// Run admission (run/app/admit.go): a turn on an idle branch starts a run; one
// queued while it runs waits in the inbox; regenerate and edit fork a new branch.
interface AdmitBody {
  key?: string
  message?: unknown
  client_id?: string
  agent?: NativeAgentSelection
  queue?: boolean
  deliver?: string
  at_no?: number
  from_no?: number
  from_root?: boolean
}

export type AdmitVerb = 'new' | 'fork' | 'messages' | 'regenerate' | 'continue'

interface NativeInputPart {
  t?: string
  text?: string
  key?: string
  data?: string
  mime?: string
  quoted?: { node?: unknown; idx?: unknown }
  source?: unknown
}

/** A refusal the server answers 400 with. */
class Refused extends Error {
  constructor(
    message: string,
    readonly code: 'invalid_request' | 'unsupported_content'
  ) {
    super(message)
  }
}

/** Where a message finds the images it quotes: the rows it is sent after, if it has any. */
type QuoteScope = readonly NativeMessageRow[] | undefined

/**
 * The image `quoted` names in `scope`, as the server stores a quote: a Read copy quotes
 * its original, a quote quotes what it quoted, and an image kept only inline has no
 * attachment to quote (run/app images.go original).
 */
function quoteOf(
  files: FileStore,
  scope: QuoteScope,
  quoted: NativeInputPart['quoted']
): TurnImage {
  const ref = parseAttachmentUri(
    typeof quoted?.node === 'string' && typeof quoted.idx === 'number'
      ? `attachment:/${quoted.node}/${quoted.idx}`
      : undefined
  )
  if (!ref) throw new Refused('quoted image is not an attachment', 'unsupported_content')
  if (!scope)
    throw new Refused('a new message has no history to quote an image from', 'unsupported_content')
  let part = imageOn(scope, ref)
  const copied = part?.source_ref ? parseAttachmentUri(part.source_ref) : undefined
  if (copied) part = imageOn(scope, copied)
  const stored = part?.key ? files.get(part.key) : undefined
  if (!part || !stored)
    throw new Refused(
      `quoted image ${formatAttachmentUri(copied ?? ref)}: image not found`,
      'unsupported_content'
    )
  return { ...stored, quotedRef: part.quoted_ref ?? formatAttachmentUri(copied ?? ref) }
}

/** The turn a request's native user message carries: its text and its images in order. */
export function turnOf(files: FileStore, message: unknown, scope: QuoteScope): Turn {
  const msg = (message ?? {}) as { content?: string; parts?: NativeInputPart[] }
  if (typeof msg.content === 'string') {
    if (msg.parts) throw new Refused('message: give content or parts, not both', 'invalid_request')
    return { text: msg.content, images: [] }
  }
  let text = ''
  const images: TurnImage[] = []
  for (const part of msg.parts ?? []) {
    if (part.t === 'text') text += part.text ?? ''
    else if (part.t !== 'image')
      throw new Refused('only text and image parts', 'unsupported_content')
    else if (part.source)
      throw new Refused('image part cannot name a source', 'unsupported_content')
    else if (part.quoted) {
      if (part.key || part.data)
        throw new Refused('a quoted image part cannot give a key or data', 'unsupported_content')
      images.push(quoteOf(files, scope, part.quoted))
    } else if (part.key) {
      const stored = files.get(part.key)
      if (!stored) throw new Refused(`image key ${part.key} not found`, 'invalid_request')
      images.push(stored)
    } else if (part.data) images.push(files.putBase64(part.data, part.mime || 'image/png'))
    else throw new Refused('image part needs a key, data or a quote', 'invalid_request')
  }
  return { text, images }
}

// A user row as a run answers it again (regenerate, continue): what it stored, quotes kept.
const turnOfRow = (files: FileStore, row: NativeMessageRow): Turn => {
  const parts = row.node.parts ?? []
  return {
    text: parts
      .filter((p) => p.t === 'text')
      .map((p) => p.text ?? '')
      .join(''),
    files: parts.flatMap((p) =>
      p.t === 'file' && p.key ? [{ key: p.key, name: p.name ?? '', mime: p.mime ?? '' }] : []
    ),
    images: parts.flatMap((p) => {
      const stored = p.t === 'image' && p.key ? files.get(p.key) : undefined
      return stored ? [{ ...stored, ...(p.quoted_ref ? { quotedRef: p.quoted_ref } : {}) }] : []
    }),
    refs: parts.flatMap((p) => (p.t === 'image' && p.ref ? [p.ref] : [])),
  }
}

/** Why `config`'s model refuses `turn`'s images, as admission checks it; '' when it takes them. */
const imageRefusal = (config: RunConfig, turn: Turn) => {
  if (!turn.images.length) return ''
  const limit = imageInputLimit(findModel(config.model))
  if (limit === 0) return `model ${config.model} does not accept image input`
  return turn.images.length > limit ? `model ${config.model} accepts at most ${limit} images` : ''
}

export function createAdmission(deps: RouteDeps) {
  const { convos, inbox, files, runs, agents, configs, activity } = deps
  let seq = 0
  const nextId = (prefix: string) => `${prefix}${Date.now().toString(36)}${++seq}`

  const accepted = (run: Run) =>
    json(
      { run: run.id, exec: run.exec, tree: run.branch.tree, branch: run.branch.id, queued: false },
      202
    )

  const start = (branch: Branch, config: RunConfig, turn: Turn, key: string) => {
    configs.set(branch.id, config)
    return accepted(runs.start(branch, config, [turn], { key }))
  }

  const appendTurn = (branch: Branch, turn: Turn, clientId?: string) => {
    const id = nextId('n')
    convos.append(branch, userNode(id, turn, { clientId: clientId || nextId('u') }))
    return withRefs(id, turn)
  }

  const lastUserRow = (branch: Branch) =>
    [...convos.path(branch)].reverse().find((r) => r.node.role === 'user')

  const queue = (branch: Branch, key: string, turn: Turn, config: RunConfig, deliver?: string) => {
    const active = runs.active(branch.id)
    const item =
      inbox.byKey(branch.id, key) ??
      inbox.queue(
        branch.id,
        key,
        turn,
        config,
        deliver ?? 'next_call',
        active?.kind === 'pure-image'
      )
    // Queued on an idle branch, the turn waits for the wake its queuing starts.
    if (!active) runs.wakeSoon(branch)
    activity.touch(convos.treeOf(branch))
    return json({ tree: branch.tree, queued: true, ...inbox.view(item) }, 202)
  }

  const admitOnce = (verb: AdmitVerb, id: string, req: DemoRequest): DemoResponse => {
    const body = bodyOf<AdmitBody>(req)
    const key = body.key || nextId('run_')
    // An admission sent again under its key answers what the first one did.
    const replay = runs.get(key)
    if (replay) return accepted(replay)

    if (verb === 'new') {
      const turn = turnOf(files, body.message, undefined)
      const config = resolveConfig(body.agent, agents)
      const refused = imageRefusal(config, turn)
      if (refused) return failure(400, refused, 'invalid_request')
      const branch = convos.createTree(nextId('c'), titleOf(turn.text))
      return start(branch, config, appendTurn(branch, turn, body.client_id), key)
    }

    if (verb === 'fork') {
      const tree = convos.trees.get(id) ?? convos.trees.get(convos.branch(id)?.tree ?? '')
      const source = tree?.branches.map((b) => convos.branch(b)).find(Boolean)
      if (!tree || !source) return failure(404, `tree ${id} not found`, 'not_found')
      const at = body.from_root ? 0 : (body.from_no ?? 0)
      // A fork quotes only what is at or before its cut; one from the root has nothing.
      const turn = turnOf(files, body.message, at ? convos.pathTo(source, at) : undefined)
      const config = resolveConfig(body.agent, agents, configs.get(source.id))
      const refused = imageRefusal(config, turn)
      if (refused) return failure(400, refused, 'invalid_request')
      const branch = convos.fork(source, at, nextId(`${source.id}-e`))
      return start(branch, config, appendTurn(branch, turn, body.client_id), key)
    }

    const source = convos.branch(id)
    if (!source) return failure(404, `branch ${id} not found`, 'not_found')
    const config = resolveConfig(body.agent, agents, configs.get(source.id))

    if (verb === 'regenerate') {
      const anchor = body.at_no !== undefined ? convos.row(source, body.at_no) : lastUserRow(source)
      if (anchor?.node.role !== 'user')
        return failure(400, 'nothing to regenerate', 'invalid_request')
      const branch = convos.fork(source, anchor.no, nextId(`${source.id}-r`))
      return start(branch, config, turnOfRow(files, anchor), key)
    }

    const active = runs.active(source.id)
    if (verb === 'continue') {
      if (active) return failure(409, 'branch is running', 'RUN_ACTIVE')
      const anchor = lastUserRow(source)
      return start(
        source,
        config,
        anchor ? turnOfRow(files, anchor) : { text: '', images: [] },
        key
      )
    }

    const turn = turnOf(files, body.message, convos.path(source))
    const refused = imageRefusal(config, turn)
    if (refused) return failure(400, refused, 'invalid_request')
    if (body.queue) return queue(source, key, turn, config, body.deliver)
    if (active) return failure(409, 'branch is running', 'RUN_ACTIVE')
    return start(source, config, appendTurn(source, turn, body.client_id), key)
  }

  const admit = (verb: AdmitVerb, id: string, req: DemoRequest): DemoResponse => {
    try {
      return admitOnce(verb, id, req)
    } catch (error) {
      if (error instanceof Refused) return failure(400, error.message, error.code)
      throw error
    }
  }

  return { admit }
}
