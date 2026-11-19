import { describe, expect, it } from 'vitest'
import { itemsFromDataTransfer, itemsFromFileList } from './collectFiles'

const file = (name: string, rel = '') => {
  const f = new File([name], name)
  if (rel) Object.defineProperty(f, 'webkitRelativePath', { value: rel })
  return f
}

type Node = { name: string; children?: Node[] }

/** Minimal FileSystemEntry tree; readEntries returns children in pages of 2. */
const entry = (node: Node): FileSystemEntry => {
  if (!node.children) {
    return {
      name: node.name,
      isFile: true,
      isDirectory: false,
      file: (ok: (f: File) => void) => ok(file(node.name)),
    } as unknown as FileSystemEntry
  }
  const kids = node.children.map(entry)
  return {
    name: node.name,
    isFile: false,
    isDirectory: true,
    createReader: () => {
      let pos = 0
      return {
        readEntries: (ok: (e: FileSystemEntry[]) => void) => {
          ok(kids.slice(pos, pos + 2))
          pos += 2
        },
      }
    },
  } as unknown as FileSystemEntry
}

const dataTransfer = (entries: Array<FileSystemEntry | null>, files: File[] = []) =>
  ({
    items: entries.map((e) => ({ kind: 'file', webkitGetAsEntry: () => e })),
    files,
  }) as unknown as DataTransfer

describe('itemsFromFileList', () => {
  it('uses webkitRelativePath for folder picks and the name otherwise', () => {
    const items = itemsFromFileList([file('a.txt', 'proj/src/a.txt'), file('b.txt')])
    expect(items.map((i) => i.rel)).toEqual(['proj/src/a.txt', 'b.txt'])
  })
})

describe('itemsFromDataTransfer', () => {
  it('walks dropped folders recursively, past readEntries paging', async () => {
    const tree = entry({
      name: 'proj',
      children: [
        { name: 'a.txt' },
        { name: 'src', children: [{ name: 'x.ts' }, { name: 'y.ts' }, { name: 'z.ts' }] },
        { name: 'empty', children: [] },
        { name: 'README.md' },
      ],
    })
    const items = await itemsFromDataTransfer(dataTransfer([tree, entry({ name: 'loose.txt' })]))
    expect(items.map((i) => i.rel)).toEqual([
      'proj/a.txt',
      'proj/src/x.ts',
      'proj/src/y.ts',
      'proj/src/z.ts',
      'proj/README.md',
      'loose.txt',
    ])
  })

  it('falls back to the flat file list without entry support', async () => {
    const items = await itemsFromDataTransfer(dataTransfer([null], [file('f.txt')]))
    expect(items.map((i) => i.rel)).toEqual(['f.txt'])
  })
})
