import { readJsonCache } from '@/shared/lib/storage/jsonCache'
import type { AskUserAnswerPayload } from './api/chatApi'
import type { AskUserDraft } from './composables/useAskUserCard'
import type { AskUserStatus } from './types'

interface QuestionRecovery {
  drafts: AskUserDraft[]
  submitted?: AskUserAnswerPayload[]
}

const prefix = 'eino_flow_ui:v1:question_recovery:'
export function questionRecovery(conversation: string, call: string) {
  const user = readJsonCache<{ sub: string }>('authUser')?.sub ?? 'anonymous'
  const key = prefix + JSON.stringify([user, conversation, call])
  return {
    read(): QuestionRecovery | undefined {
      try {
        const value = JSON.parse(sessionStorage.getItem(key) ?? 'null')
        return Array.isArray(value?.drafts) ? value : undefined
      } catch {
        return undefined
      }
    },
    write(value?: QuestionRecovery) {
      try {
        if (value) sessionStorage.setItem(key, JSON.stringify(value))
        else sessionStorage.removeItem(key)
      } catch {
        // The mounted card still owns its draft and retries while open.
      }
    },
  }
}

// What this tab kept for a question goes once the server settled it (status no longer
// pending): its outcome is then the answer. The only place a kept answer is dropped
// for a settlement, whether or not a card is mounted or saw the question open.
export function forgetSettledQuestion(conversation: string, call: string, status?: AskUserStatus) {
  if (status && status !== 'pending') questionRecovery(conversation, call).write()
}

export function clearQuestionRecovery() {
  try {
    for (const key of Object.keys(sessionStorage)) {
      if (key.startsWith(prefix)) sessionStorage.removeItem(key)
    }
  } catch {
    return
  }
}
