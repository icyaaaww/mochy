import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView, type FriendlySkillView } from './toolCallFriendly'

const done = { status: 'done', resultAvailable: true } as const

function skillView(...args: Parameters<typeof buildFriendlyToolView>): FriendlySkillView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'skill') throw new Error(`expected skill view, got ${view?.kind}`)
  return view
}

// What formatSkillContent writes.
const skillDocument = [
  '<skill_content name="pdf">',
  '# PDF',
  'Mention <file>not-a-resource</file> in the body.',
  '',
  'Skill directory: /skills/pdf',
  'Relative paths in this skill are relative to the skill directory.',
  '',
  '<skill_resources>',
  '  <file>scripts/fill.py</file>',
  '  <file>docs/a&amp;b &lt;v2&gt;.md</file>',
  '</skill_resources>',
  '</skill_content>',
].join('\n')

describe('activate_skill friendly view', () => {
  it('names the skill while it loads', () => {
    expect(skillView('activate_skill', { name: 'pdf' }, undefined, { status: 'running' })).toEqual({
      kind: 'skill',
      displayName: '启用技能',
      name: 'pdf',
      directory: '',
      resources: [],
      hasResult: false,
      hasBundle: false,
    })
  })

  it('shows the directory and bundled files, not the instructions', () => {
    const view = skillView('activate_skill', { name: 'pdf' }, skillDocument, done)
    expect(view).toMatchObject({
      name: 'pdf',
      directory: '/skills/pdf',
      resources: ['scripts/fill.py', 'docs/a&b <v2>.md'],
    })
  })

  it('reads a skill with no directory or resources', () => {
    const view = skillView(
      'activate_skill',
      { name: 'tone' },
      '<skill_content name="tone">\nBe brief.\n</skill_content>',
      done
    )
    expect(view).toMatchObject({ name: 'tone', directory: '', resources: [] })
  })

  it('keeps the view of an unknown skill, naming it', () => {
    const view = skillView(
      'activate_skill',
      { name: 'nope' },
      { error: 'skill "nope" not found' },
      done
    )
    expect(view).toMatchObject({ name: 'nope', hasResult: false })
  })

  it('falls back to the raw view for a result that is not a skill document', () => {
    for (const result of ['loaded', { ok: true }]) {
      expect(buildFriendlyToolView('activate_skill', { name: 'pdf' }, result, done)).toBeNull()
    }
  })
})
