import { isPlainObject } from '../toolCallFormat'

export interface SessionToolView {
  kind: 'session'
  displayName: '列出会话' | '读取会话' | '发送消息'
  tool: 'ListSessions' | 'ReadSession' | 'SendMessage'
  context: string
  outcome: string
  rows: {
    label: string
    value: string
    pinned?: boolean
    role?: 'assistant' | 'user'
    field?: 'summary' | 'message'
  }[]
}

export function buildSessionToolView(
  tool: string,
  input: unknown,
  output: unknown
): SessionToolView | null {
  if (tool !== 'ListSessions' && tool !== 'ReadSession' && tool !== 'SendMessage') return null
  const args = isPlainObject(input) ? input : {}
  const result = isPlainObject(output) ? output : {}
  const text = (v: unknown) => (typeof v === 'string' ? v : '')
  const records = (v: unknown) => (Array.isArray(v) ? v.filter(isPlainObject) : [])
  if (tool === 'ListSessions') {
    const entries = [...records(result.pinnedSessions), ...records(result.sessions)]
    return {
      kind: 'session',
      tool,
      displayName: '列出会话',
      context: '',
      outcome: Array.isArray(result.sessions) ? `${entries.length} 个会话` : '',
      rows: entries.map((e) => ({
        label: '',
        pinned: e.pinned === true,
        value: text(e.title) || text(e.id),
      })),
    }
  }
  if (tool === 'ReadSession') {
    const turns = records(result.turns)
    const session = isPlainObject(result.session) ? result.session : {}
    const rows: SessionToolView['rows'] = turns.map((turn) => {
      const items = records(turn.items)
      const message =
        items.findLast((item) => item.type === 'assistant_message' && text(item.text)) ??
        items.findLast((item) => item.type === 'user_message' && text(item.text))
      return {
        label: message ? (message.type === 'assistant_message' ? '助手' : '用户') : '会话记录',
        role: message ? (message.type === 'assistant_message' ? 'assistant' : 'user') : undefined,
        value: text(message?.text) || `${items.length} 条记录`,
      }
    })
    return {
      kind: 'session',
      tool,
      displayName: '读取会话',
      context: text(session.title) || text(args.session_id),
      outcome: Array.isArray(result.turns) ? `${turns.length} 轮` : '',
      rows,
    }
  }
  const rows: SessionToolView['rows'] = [
    { label: '摘要', field: 'summary' as const, value: text(args.summary) },
    { label: '正文', field: 'message' as const, value: text(args.message) },
  ].filter((row) => row.value.trim())
  return {
    kind: 'session',
    tool,
    displayName: '发送消息',
    context: text(args.to) ? `@${text(args.to)}` : '',
    outcome: result.success === true ? '已排队' : '',
    rows,
  }
}
