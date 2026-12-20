import { describe, expect, it } from 'vitest'
import { parseToolArgs } from './toolCallFormat'
import type { FriendlyEnvironmentView } from './environmentTools/environmentToolView'
import { buildFriendlyToolView } from './toolCallFriendly'

function envView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyEnvironmentView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'environment') throw new Error(`expected environment view, got ${view?.kind}`)
  return view
}

const machineResult = {
  environment_id: 'm-19c0',
  info: {
    ID: 'm-19c0',
    Kind: 'user_machine',
    WorkDir: '/Users/me',
    Meta: { name: 'MacBook Pro', os: 'darwin', arch: 'arm64', mounted: 'true' },
  },
}

describe('use_environment friendly view', () => {
  it('shows a stable header before any args arrive', () => {
    const view = envView('use_environment', undefined, undefined, { status: 'running' })
    expect(view).toMatchObject({
      displayName: '切换环境',
      environmentId: '',
      isMachine: false,
      info: null,
    })
  })

  it('tells a machine target from its id while the switch is pending', () => {
    const view = envView('use_environment', parseToolArgs('{"environment_id":"m-19c0"}'))
    expect(view).toMatchObject({ environmentId: 'm-19c0', isMachine: true, info: null })
  })

  it('treats a non-machine id as a container', () => {
    const view = envView('use_environment', { environment_id: 'a1b2c3' })
    expect(view.isMachine).toBe(false)
  })

  it('reads the switched-to machine from the result', () => {
    const view = envView('use_environment', { environment_id: 'm-19c0' }, machineResult, {
      status: 'done',
      resultAvailable: true,
    })
    expect(view).toMatchObject({
      environmentId: 'm-19c0',
      isMachine: true,
      info: {
        id: 'm-19c0',
        isMachine: true,
        name: 'MacBook Pro',
        platform: 'darwin/arm64',
        workDir: '/Users/me',
        state: 'mounted',
      },
    })
  })

  it('takes a created container id from the result when no id was given', () => {
    const result = {
      environment_id: 'c-7f3a',
      info: { ID: 'c-7f3a', Kind: 'container', WorkDir: '/workspace', Meta: { image: 'alpine' } },
    }
    const view = envView('use_environment', {}, result, { status: 'done', resultAvailable: true })
    expect(view).toMatchObject({
      environmentId: 'c-7f3a',
      isMachine: false,
      info: {
        id: 'c-7f3a',
        isMachine: false,
        platform: 'alpine',
        workDir: '/workspace',
        state: '',
      },
    })
  })

  it('tolerates a result without Meta', () => {
    const result = { environment_id: 'c-1', info: { ID: 'c-1', Kind: 'container', WorkDir: '/w' } }
    const view = envView('use_environment', {}, result, { status: 'done', resultAvailable: true })
    expect(view.info).toMatchObject({ name: '', platform: '', workDir: '/w' })
  })

  it('keeps the view of a failed switch, naming its target', () => {
    const view = envView(
      'use_environment',
      { environment_id: 'm-19c0' },
      { error: 'the user declined' },
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({
      environmentId: 'm-19c0',
      isMachine: true,
      info: null,
    })
  })

  it('falls back to the raw view for an unrecognised final result', () => {
    for (const result of ['switched', { ok: true }]) {
      expect(
        buildFriendlyToolView('use_environment', { environment_id: 'm-1' }, result, {
          status: 'done',
          resultAvailable: true,
        })
      ).toBeNull()
    }
  })

  it('keeps the view of a switch whose mount approval answered in text', () => {
    const answer =
      'could not get permission to use "MacBook Pro": the user was away and did not answer'
    const view = envView('use_environment', { environment_id: 'm-19c0' }, answer, {
      status: 'done',
      resultAvailable: true,
      gated: true,
    })
    expect(view).toMatchObject({ environmentId: 'm-19c0', isMachine: true, info: null })
  })
})

describe('query_environments friendly view', () => {
  const done = { status: 'done', resultAvailable: true } as const
  const listed = {
    count: 3,
    environments: [
      {
        ID: 'm-1',
        Kind: 'user_machine',
        WorkDir: '/Users/me',
        Meta: {
          name: 'MacBook Pro',
          os: 'darwin',
          arch: 'arm64',
          status: 'online',
          mounted: 'true',
        },
      },
      {
        ID: 'm-2',
        Kind: 'user_machine',
        WorkDir: '',
        Meta: { name: 'Desktop', os: 'windows', arch: 'amd64', status: 'offline', mounted: 'true' },
      },
      { ID: 'c-1', Kind: 'container', WorkDir: '/workspace', Meta: { image: 'alpine:3.20' } },
    ],
  }

  function listView(...args: Parameters<typeof buildFriendlyToolView>) {
    const view = buildFriendlyToolView(...args)
    if (view?.kind !== 'environment-list') throw new Error(`expected list, got ${view?.kind}`)
    return view
  }

  it('reads the queried session and scope from the args', () => {
    expect(listView('query_environments', { environment_id: 'c-1' })).toMatchObject({
      displayName: '查看环境',
      environmentId: 'c-1',
      allSessions: false,
      hasResult: false,
    })
    expect(listView('query_environments', { scope: 'all' }).allSessions).toBe(true)
  })

  it('lists each environment with its platform and state', () => {
    const view = listView('query_environments', {}, listed, done)
    expect(view.hasResult).toBe(true)
    expect(view.environments).toEqual([
      {
        id: 'm-1',
        isMachine: true,
        name: 'MacBook Pro',
        platform: 'darwin/arm64',
        workDir: '/Users/me',
        state: 'mounted',
      },
      {
        id: 'm-2',
        isMachine: true,
        name: 'Desktop',
        platform: 'windows/amd64',
        workDir: '',
        state: 'offline',
      },
      {
        id: 'c-1',
        isMachine: false,
        name: '',
        platform: 'alpine:3.20',
        workDir: '/workspace',
        state: '',
      },
    ])
  })

  it('tells an unmounted machine', () => {
    const result = {
      environments: [
        { ID: 'm-3', Kind: 'user_machine', Meta: { status: 'online', mounted: 'false' } },
      ],
    }
    expect(listView('query_environments', {}, result, done).environments[0]?.state).toBe(
      'unmounted'
    )
  })

  it('reads an empty list as a result', () => {
    const view = listView('query_environments', {}, { environments: [], count: 0 }, done)
    expect(view).toMatchObject({ environments: [], hasResult: true })
  })

  it('keeps the view of a failed query', () => {
    const view = listView('query_environments', {}, { error: 'db down' }, done)
    expect(view).toMatchObject({ environments: [], hasResult: false })
  })

  it('falls back to the raw view for an unrecognised final result', () => {
    expect(buildFriendlyToolView('query_environments', {}, { environments: null }, done)).toBeNull()
  })
})

describe('Environment actions', () => {
  it('distinguishes creation from switching and identifies the current list entry', () => {
    expect(envView('Environment', { action: 'create' }, null).displayName).toBe('新建临时环境')
    expect(
      envView('Environment', { action: 'switch', environment_id: 'm-a' }, null).isMachine
    ).toBe(true)
    expect(
      buildFriendlyToolView(
        'Environment',
        { action: 'list' },
        {
          current: { ID: 'm-a' },
          environments: [{ ID: 'm-a', Kind: 'user_machine' }],
        }
      )
    ).toMatchObject({ kind: 'environment-list', currentId: 'm-a', environments: [{ id: 'm-a' }] })
  })

  it('reads lowercase type/id/work_dir/meta payloads for user_machine, workspace, and sandbox', () => {
    const view = buildFriendlyToolView(
      'Environment',
      { action: 'list' },
      {
        current: { id: 'w-1', type: 'workspace' },
        environments: [
          {
            id: 'w-1',
            type: 'workspace',
            work_dir: '/workspace',
            meta: { name: 'Development', image: 'debian:12' },
          },
          {
            id: 'sb-1',
            type: 'sandbox',
            work_dir: '/tmp/sb',
            meta: { image: 'alpine:3.20' },
          },
          {
            id: 'm-9',
            type: 'user_machine',
            work_dir: '/Users/me',
            meta: { name: 'Mac', os: 'darwin', arch: 'arm64', status: 'online', mounted: 'true' },
          },
        ],
      },
      { status: 'done', resultAvailable: true }
    )
    expect(view).toMatchObject({
      kind: 'environment-list',
      currentId: 'w-1',
      environments: [
        {
          id: 'w-1',
          isMachine: false,
          name: 'Development',
          platform: 'debian:12',
          workDir: '/workspace',
          state: '',
        },
        {
          id: 'sb-1',
          isMachine: false,
          name: '',
          platform: 'alpine:3.20',
          workDir: '/tmp/sb',
          state: '',
        },
        {
          id: 'm-9',
          isMachine: true,
          name: 'Mac',
          platform: 'darwin/arm64',
          workDir: '/Users/me',
          state: 'mounted',
        },
      ],
    })
  })
})
