import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView, type FriendlyListView } from './toolCallFriendly'

const done = { status: 'done', resultAvailable: true } as const

function treeView(...args: Parameters<typeof buildFriendlyToolView>): FriendlyListView {
  const view = buildFriendlyToolView(...args)
  if (view?.kind !== 'list') throw new Error(`expected list view, got ${view?.kind}`)
  return view
}

// What doCloudTree renders: root, sorted entries, a blank line, then the totals.
const tree = [
  'space:/',
  '├── docs/',
  '│   ├── drafts/',
  '│   │   └── v1.md  (812 B)',
  '│   └── plan.md  (2.4 KB)',
  '└── photo.png  (1.2 MB)',
  '',
  '3 files, 1.2 MB total',
].join('\n')

describe('cloud_tree friendly view', () => {
  it('names the cloud path while the call runs', () => {
    const view = treeView('cloud_tree', { path: 'docs/' }, undefined, { status: 'running' })
    expect(view).toMatchObject({
      displayName: '查看云端文件',
      path: '云端/docs/',
      entries: [],
    })
  })

  it('labels the whole space when no path is given', () => {
    expect(treeView('cloud_tree', {}).path).toBe('云端')
  })

  it('lists directories and files with their depth and size', () => {
    const view = treeView('cloud_tree', {}, tree, done)
    expect(
      view.entries.map(({ name, isDirectory, depth, size }) => ({ name, isDirectory, depth, size }))
    ).toEqual([
      { name: 'docs', isDirectory: true, depth: 0, size: undefined },
      { name: 'drafts', isDirectory: true, depth: 1, size: undefined },
      { name: 'v1.md', isDirectory: false, depth: 2, size: '812 B' },
      { name: 'plan.md', isDirectory: false, depth: 1, size: '2.4 KB' },
      { name: 'photo.png', isDirectory: false, depth: 0, size: '1.2 MB' },
    ])
    expect(view).toMatchObject({ entryCount: 5, noEntries: false, summary: '3 个文件 · 1.2 MB' })
  })

  it('still reads a tree an older server rooted at cloud:/', () => {
    const view = treeView('cloud_tree', {}, tree.replace('space:/', 'cloud:/'), done)
    expect(view.entries.map((entry) => entry.name)).toEqual([
      'docs',
      'drafts',
      'v1.md',
      'plan.md',
      'photo.png',
    ])
  })

  it('keeps file names that contain spaces and parentheses', () => {
    const view = treeView(
      'cloud_tree',
      {},
      'space:/\n└── report (final).pdf  (10 B)\n\n1 files, 10 B total',
      done
    )
    expect(view.entries[0]).toMatchObject({ name: 'report (final).pdf', size: '10 B' })
  })

  it('counts lines cut by the line cap as hidden entries', () => {
    const capped = [
      'space:/',
      '├── a.txt  (1 B)',
      '... 2400 more lines (narrow with path or depth)',
      '',
      '2401 files, 2.3 KB total',
    ].join('\n')
    const view = treeView('cloud_tree', {}, capped, done)
    expect(view.entries).toHaveLength(1)
    expect(view.entryCount).toBe(2401)
    expect(view.summary).toBe('2401 个文件 · 2.3 KB')
  })

  it('reports an empty space as having no entries', () => {
    const view = treeView('cloud_tree', {}, 'space:/\n\n0 files, 0 B total', done)
    expect(view).toMatchObject({ entries: [], noEntries: true, summary: '0 个文件 · 0 B' })
  })

  it('still lists the entries of a preview cut before the totals line', () => {
    const view = treeView('cloud_tree', {}, 'space:/\n├── a.txt  (1 B)\n├── b.t', done)
    expect(view.entries.map((entry) => entry.name)).toEqual(['a.txt'])
    expect(view).toMatchObject({ noEntries: false, summary: '' })
  })

  it('keeps the view of a failed listing, naming its path', () => {
    const view = treeView(
      'cloud_tree',
      { path: 'docs' },
      { error: 'list cloud files: access denied' },
      done
    )
    expect(view).toMatchObject({ path: '云端/docs', entries: [], noEntries: false })
  })

  it('falls back to the raw view for a result that is not a tree', () => {
    for (const result of ['no files', { tree: 'space:/' }]) {
      expect(buildFriendlyToolView('cloud_tree', {}, result, done)).toBeNull()
    }
  })
})
