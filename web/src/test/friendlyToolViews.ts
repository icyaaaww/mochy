// Friendly tool views for tests: the shapes toolCallFriendly builds from a call, filled
// with a given number of lines, files or results.
import type {
  FriendlyEditView,
  FriendlyGlobView,
  FriendlyListView,
  FriendlyWebSearchView,
} from '@/components/chat/toolCall/toolCallFriendly'
import type { FriendlyGrepView } from '@/components/chat/toolCall/grepTool/grepToolView'

export function makeEditView(newLineCount: number, oldLineCount: number): FriendlyEditView {
  return {
    kind: 'edit',
    displayName: '编辑文件',
    filePath: '/workspace/src/edit.ts',
    fileName: 'edit.ts',
    editCount: 1,
    edits: [
      {
        id: 'e1',
        index: 1,
        startLine: 1,
        oldString: '',
        newString: '',
        oldLines: Array.from({ length: oldLineCount }, (_, index) => ({
          id: `e1-old-${index}`,
          lineNumber: String(index + 1),
          text: `old line ${index + 1}`,
        })),
        newLines: Array.from({ length: newLineCount }, (_, index) => ({
          id: `e1-new-${index}`,
          lineNumber: String(index + 1),
          text: `new line ${index + 1}`,
        })),
        oldPreview: '',
        newPreview: '',
        summary: '',
        replaceAll: false,
      },
    ],
    resultSummary: '',
  }
}

export function makeEmptyEditView(): FriendlyEditView {
  return {
    kind: 'edit',
    displayName: '编辑文件',
    filePath: '',
    fileName: '',
    editCount: 0,
    edits: [],
    resultSummary: '',
  }
}

export function makeGlobView(files: string[]): FriendlyGlobView {
  return {
    kind: 'glob',
    displayName: '查找文件',
    pattern: 'src/**/*.ts',
    path: '/workspace',
    files: files.map((path, index) => ({ id: `${index}:${path}`, path })),
    fileCount: files.length,
    noMatches: false,
  }
}

export function makeListView(entries: string[]): FriendlyListView {
  return {
    kind: 'list',
    displayName: '列出目录',
    path: '/workspace/src/components/chat',
    ignore: [],
    entries: entries.map((path, index) => ({
      id: `${index}:${path}`,
      name:
        path
          .replace(/[\\/]+$/, '')
          .split(/[\\/]/)
          .pop() || path,
      path,
      isDirectory: /[\\/]$/.test(path),
      depth: 0,
    })),
    entryCount: entries.length,
    noEntries: false,
    summary: '',
  }
}

export function makeGrepFilesView(files: string[]): FriendlyGrepView {
  return {
    kind: 'grep',
    displayName: '搜索关键词',
    pattern: 'friendlyView',
    path: 'src/components/chat',
    glob: '*.{ts,vue}',
    type: '',
    mode: 'files_with_matches',
    caseInsensitive: false,
    multiline: false,
    headLimit: '',
    offset: '',
    numFiles: files.length,
    numMatches: files.length,
    filenames: files,
    contentMatches: [],
    countEntries: [],
    noMatches: false,
  }
}

export function makeWebSearchView(results: string[]): FriendlyWebSearchView {
  return {
    kind: 'web-search',
    displayName: '搜索网页',
    query: 'Eino framework docs',
    allowedDomains: ['cloudwego.io'],
    blockedDomains: [],
    results: results.map((url, index) => ({
      id: `${index}:${url}`,
      title: index === 0 ? 'Eino overview' : 'Eino quick start',
      url,
      host: new URL(url).hostname,
      snippet:
        index === 0
          ? 'Eino is a Go framework for LLM applications.'
          : 'Build your first Eino graph and run it locally.',
    })),
    resultCount: results.length,
    noResults: false,
  }
}
