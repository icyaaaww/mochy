import type { Message, MessageBranchInfo } from '../types'

/**
 * The branch switcher of each turn, by the id of every assistant message in it: the
 * first message of the turn that has siblings (branch.total > 1). A turn runs from a
 * user message to the next one that does not continue the run.
 */
export function turnBranches(messages: readonly Message[]): Map<string, MessageBranchInfo> {
  const branches = new Map<string, MessageBranchInfo>()
  let turn: string[] = []
  let branch: MessageBranchInfo | undefined
  const close = () => {
    if (branch) for (const id of turn) branches.set(id, branch)
    turn = []
    branch = undefined
  }
  for (const message of messages) {
    if (message.role === 'user' && !message.continuesRun) close()
    if (message.role !== 'assistant') continue
    turn.push(message.id)
    if (!branch && message.branch && message.branch.total > 1) branch = message.branch
  }
  close()
  return branches
}
