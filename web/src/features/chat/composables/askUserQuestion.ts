import { inject, provide, type InjectionKey, type Ref } from 'vue'
import { randomUUID } from '@/shared/utils/randomUUID'
import {
  answerQuestion,
  reportQuestionPresence,
  type AskUserAnswerOptions,
  type AskUserAnswerPayload,
  type AskUserAnswerResult,
  type AskUserPresencePayload,
} from '../api/chatApi'

export type { AskUserAnswerOptions, AskUserAnswerPayload, AskUserAnswerResult }

// What a card reports; the provider adds the client id and sequence number.
export type AskUserPresence = Omit<AskUserPresencePayload, 'client' | 'seq'>

// Calls for one card, already bound to the conversation that owns its run.
export interface AskUserTransport {
  conversationId: string
  answer: (
    questionId: string,
    answers: AskUserAnswerPayload[],
    options?: AskUserAnswerOptions
  ) => Promise<AskUserAnswerResult>
  presence: (questionId: string, presence: AskUserPresence) => Promise<void>
}

export interface AskUserContext {
  // Called once when a card is set up. Binding then, not per call, keeps a card's
  // reports on its own conversation after the view switches to another one.
  bind: () => AskUserTransport | undefined
}

export const askUserKey: InjectionKey<AskUserContext> = Symbol('askUserQuestion')

// One id per tab: the server keeps a lease per client, so two tabs on the same
// question are tracked separately and either one watching keeps it open.
export const askUserClientId = randomUUID()

// Per client instance, increasing on every report, so the server can drop a
// report that arrives after a newer one from the same tab.
let presenceSeq = 0
export const nextPresenceSeq = () => ++presenceSeq

export function bindAskUserTransport(conversationId: string): AskUserTransport {
  return {
    conversationId,
    answer: (questionId, answers, options) => answerQuestion(questionId, answers, options),
    presence: (questionId, presence) =>
      reportQuestionPresence(questionId, {
        client: askUserClientId,
        seq: nextPresenceSeq(),
        ...presence,
      }),
  }
}

export function provideAskUserQuestion(conversationId: Ref<string | null | undefined>) {
  provide(askUserKey, {
    bind: () => {
      const id = conversationId.value
      return id ? bindAskUserTransport(id) : undefined
    },
  })
}

export function injectAskUserQuestion(): AskUserContext | undefined {
  return inject(askUserKey, undefined)
}
