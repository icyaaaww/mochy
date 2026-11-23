import type {
  NativeMessageExtras,
  NativeMessageOrigin,
  NativeMessagePart,
  NativeMessageRow,
  NativeMessageTiming,
  NativeSiblings,
  NativeTokenUsage,
} from '@/shared/types'

export interface NativeRowInput {
  no?: number
  parent_no?: number
  branch_id?: string
  created_at?: string
  starts_branch?: boolean
  siblings?: NativeSiblings
  id?: string
  role: 'user' | 'assistant' | 'system' | 'tool' | 'injection'
  text?: string
  reasoning?: string
  parts?: NativeMessagePart[]
  origin?: NativeMessageOrigin
  extras?: NativeMessageExtras
  display?: Record<string, unknown>
  timing?: NativeMessageTiming
  usage?: NativeTokenUsage
  finish_reason?: string
  reasoning_ms?: number
  client_id?: string
  continues_run?: boolean
  incomplete?: boolean
  superseded?: boolean
}

export function nativeRow(input: NativeRowInput): NativeMessageRow {
  const parts: NativeMessagePart[] = input.parts ? [...input.parts] : []
  if (!input.parts) {
    if (input.reasoning) parts.push({ t: 'reasoning', text: input.reasoning })
    if (input.text) parts.push({ t: 'text', text: input.text })
  }
  return {
    no: input.no ?? 0,
    parent_no: input.parent_no ?? 0,
    branch_id: input.branch_id ?? 'b1',
    created_at: input.created_at ?? '',
    starts_branch: input.starts_branch ?? false,
    ...(input.siblings ? { siblings: input.siblings } : {}),
    node: {
      ...(input.id ? { id: input.id } : {}),
      role: input.role,
      ...(parts.length > 0 ? { parts } : {}),
      ...(input.origin ? { origin: input.origin } : {}),
      ...(input.extras ? { extras: input.extras } : {}),
      ...(input.display ? { display: input.display } : {}),
      ...(input.timing ? { timing: input.timing } : {}),
      ...(input.usage ? { usage: input.usage } : {}),
      ...(input.finish_reason ? { finish_reason: input.finish_reason } : {}),
      ...(input.reasoning_ms !== undefined ? { reasoning_ms: input.reasoning_ms } : {}),
      ...(input.client_id ? { client_id: input.client_id } : {}),
      ...(input.continues_run ? { continues_run: true } : {}),
      ...(input.incomplete ? { incomplete: true } : {}),
      ...(input.superseded ? { superseded: true } : {}),
    },
  }
}

export function nativeToolResultRow(
  call: string,
  text: string,
  extra: Omit<NativeRowInput, 'role' | 'parts' | 'text'> & {
    name?: string
    images?: NativeMessagePart[]
  } = {}
): NativeMessageRow {
  const { name, images, ...rest } = extra
  return nativeRow({
    ...rest,
    role: 'tool',
    parts: [{ t: 'tool_result', call, ...(name ? { name } : {}), text }, ...(images ?? [])],
  })
}
