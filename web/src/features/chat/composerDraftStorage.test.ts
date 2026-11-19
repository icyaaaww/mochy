import { describe, expect, it } from 'vitest'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import {
  clearComposerDrafts,
  readComposerDrafts,
  writeComposerDrafts,
} from './composerDraftStorage'

describe('composer draft storage', () => {
  it('keeps drafts per user and clears them on sign-out', () => {
    writeJsonCache('authUser', { sub: 'user-a' })
    writeComposerDrafts({ tree: 'unfinished' })
    expect(readComposerDrafts()).toEqual({ tree: 'unfinished' })
    writeJsonCache('authUser', { sub: 'user-b' })
    expect(readComposerDrafts()).toEqual({})
    clearComposerDrafts()
    writeJsonCache('authUser', { sub: 'user-a' })
    expect(readComposerDrafts()).toEqual({})
  })

  it('reads a malformed entry as no drafts', () => {
    writeJsonCache('authUser', { sub: 'user-c' })
    sessionStorage.setItem('eino_flow_ui:v1:composer_drafts:user-c', '[1]')
    expect(readComposerDrafts()).toEqual({})
    sessionStorage.setItem('eino_flow_ui:v1:composer_drafts:user-c', '{')
    expect(readComposerDrafts()).toEqual({})
  })
})
