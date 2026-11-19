import { buildSessionToolView, type SessionToolView } from './sessionTools/sessionToolView'
import { formatValue, isPlainObject } from './toolCallFormat'
import type {
  AskUserQuestionSpec,
  BackgroundTaskStatus,
  SubagentMeta,
  ToolProgressMeta,
  WebFetchMeta,
} from '@/features/chat/types'
import { parseAskUserQuestions } from '@/features/chat/mappers/displayMetadata'

export type FriendlyTodoStatus = 'completed' | 'in_progress' | 'pending'

export interface FriendlyTodoItem {
  id: string
  content: string
  status: FriendlyTodoStatus
}

export interface FriendlyTodoWriteView {
  kind: 'todo-write'
  displayName: '更新计划'
  todos: FriendlyTodoItem[]
}

export interface FriendlyCommandView {
  kind: 'command'
  displayName: '运行命令'
  // The model's short label for the command, used as the card title when set.
  description: string
  command: string
  workdir: string
  // Lines the server put before the result header (auto-created environment, kill notice).
  notes: string[]
  exited: boolean
  exitCode: string
  output: string
  // Where the server saved the full output when it had to cut the middle.
  savedPath: string
}

export interface FriendlyReadLine {
  id: string
  lineNumber: string
  text: string
}

export interface FriendlyReadView {
  kind: 'read'
  displayName: '读取文件'
  filePath: string
  offset: string
  limit: string
  type: string
  startLine: number
  numLines: number
  totalLines: number
  content: string
  lines: FriendlyReadLine[]
  unchanged: boolean
}

export interface FriendlyWriteLine {
  id: string
  lineNumber: string
  text: string
}

export interface FriendlyWriteView {
  kind: 'write'
  displayName: '写入文件'
  filePath: string
  fileName: string
  content: string
  lineCount: number
  lines: FriendlyWriteLine[]
  hasContent: boolean
  resultSummary: string
}

export interface FriendlyEditItem {
  id: string
  index: number
  startLine: number
  oldString: string
  newString: string
  oldLines: FriendlyEditLine[]
  newLines: FriendlyEditLine[]
  oldPreview: string
  newPreview: string
  summary: string
  replaceAll: boolean
}

export interface FriendlyEditLine {
  id: string
  lineNumber: string
  text: string
}

export interface FriendlyEditView {
  kind: 'edit'
  displayName: '编辑文件'
  filePath: string
  fileName: string
  editCount: number
  edits: FriendlyEditItem[]
  resultSummary: string
}

export type FriendlyGrepMode = 'files_with_matches' | 'content' | 'count'

export interface FriendlyGrepPreviewLine {
  id: string
  lineNumber: string
  text: string
  isMatch: boolean
}

export interface FriendlyGrepContentMatch {
  id: string
  file: string
  lineNumber: string
  text: string
  previewLines: FriendlyGrepPreviewLine[]
}

export interface FriendlyGrepCount {
  id: string
  file: string
  count: number
}

export interface FriendlyGrepView {
  kind: 'grep'
  displayName: '搜索关键词'
  pattern: string
  path: string
  glob: string
  type: string
  mode: FriendlyGrepMode
  caseInsensitive: boolean
  multiline: boolean
  headLimit: string
  offset: string
  numFiles: number
  numLines: number
  numMatches: number
  filenames: string[]
  contentMatches: FriendlyGrepContentMatch[]
  countEntries: FriendlyGrepCount[]
  noMatches: boolean
}

export interface FriendlyGlobFile {
  id: string
  path: string
}

export interface FriendlyGlobView {
  kind: 'glob'
  displayName: '查找文件'
  pattern: string
  path: string
  files: FriendlyGlobFile[]
  fileCount: number
  noMatches: boolean
}

export interface FriendlyListEntry {
  id: string
  name: string
  path: string
  isDirectory: boolean
  depth: number
  size?: string
}

export interface FriendlyListView {
  kind: 'list'
  displayName: '列出目录' | '查看云端文件'
  path: string
  ignore: string[]
  entries: FriendlyListEntry[]
  entryCount: number
  noEntries: boolean
  // Replaces the entry count in the footer when the result states its own totals.
  summary: string
}

export interface FriendlyWebFetchView {
  kind: 'web-fetch'
  displayName: '访问网页'
  url: string
  host: string
  prompt: string
  title: string
  favicon: string
  content: string
  excerpt: string
  noContent: boolean
}

export interface FriendlyWebSearchResult {
  id: string
  title: string
  url: string
  host: string
  snippet: string
}

export interface FriendlyWebSearchView {
  kind: 'web-search'
  displayName: '搜索网页'
  query: string
  allowedDomains: string[]
  blockedDomains: string[]
  results: FriendlyWebSearchResult[]
  resultCount: number
  noResults: boolean
}

export interface FriendlyAskUserView {
  kind: 'ask-user'
  displayName: string
  questions: AskUserQuestionSpec[]
}

export type FriendlyCloudSyncDirection = 'pull' | 'push'

export interface FriendlyCloudSyncView {
  kind: 'cloud-sync'
  displayName: '拉取云端文件' | '推送到云端'
  direction: FriendlyCloudSyncDirection
  source: string
  target: string
  hasResult: boolean
  newCount: number
  updatedCount: number
  unchangedCount: number
  errorCount: number
  files: string[]
  createdEnvironment: boolean
  progress?: ToolProgressMeta
}

export type FriendlyStdinAction = 'write' | 'poll' | 'stop'

// '' when the backend states nothing (containers, or a machine seen through use_environment).
export type FriendlyEnvironmentState = 'offline' | 'mounted' | 'unmounted' | ''

export interface FriendlyEnvironmentInfo {
  id: string
  isMachine: boolean
  name: string
  // os/arch for a machine, image for a container.
  platform: string
  workDir: string
  state: FriendlyEnvironmentState
}

export interface FriendlyEnvironmentView {
  kind: 'environment'
  displayName: '切换环境'
  // A switch names its target; a create learns its id from the result.
  environmentId: string
  isMachine: boolean
  info: FriendlyEnvironmentInfo | null
}

export interface FriendlyEnvironmentListView {
  kind: 'environment-list'
  displayName: '查看环境'
  environmentId: string
  allSessions: boolean
  environments: FriendlyEnvironmentInfo[]
  hasResult: boolean
}

export interface FriendlySkillView {
  kind: 'skill'
  displayName: '启用技能'
  name: string
  directory: string
  resources: string[]
  hasResult: boolean
  // An instruction-only skill brings no directory or files along.
  hasBundle: boolean
}

export type FriendlyCloudObjectAction = 'link' | 'info' | 'delete'

export interface FriendlyCloudObjectView {
  kind: 'cloud-object'
  displayName: '生成下载链接' | '查看云端文件信息' | '删除云端文件'
  action: FriendlyCloudObjectAction
  path: string
  // Only http(s) links; anything else is not rendered as a link.
  url: string
  host: string
  expiresInSeconds: number
  size: number
  contentType: string
  modTime: string
  hasResult: boolean
}

export interface FriendlyTaskStopView {
  kind: 'task-stop'
  displayName: '停止后台任务'
  taskId: string
  shortId: string
  tool: string
  status: BackgroundTaskStatus | ''
  cancelRequested: boolean
}

export interface FriendlyStdinView {
  kind: 'stdin'
  action: FriendlyStdinAction
  displayName: '向后台命令输入' | '查看后台命令输出' | '停止后台命令'
  sessionId: string
  shortId: string
  // Input made visible: newline as ⏎, control bytes in caret notation.
  input: string
  hasInput: boolean
  exited: boolean
  exitCode: string
  output: string
  savedPath: string
}

export type FriendlyAgentStatus =
  | 'running'
  | 'completed'
  | 'max_iterations'
  | 'cancelled'
  | 'error'
  | 'unknown'

export interface FriendlyAgentView {
  kind: 'agent'
  displayName: '子 Agent' | '发消息'
  description: string
  prompt: string
  agentId: string
  // Continues the parent's conversation on a new branch.
  fork: boolean
  continuedSessionId: string
  backgroundWorkPending: boolean
  status: FriendlyAgentStatus
  round: number
  agentName: string
  result: string
  error: string
}

export type FriendlyToolView =
  | SessionToolView
  | FriendlyTodoWriteView
  | FriendlyStdinView
  | FriendlyCommandView
  | FriendlyReadView
  | FriendlyWriteView
  | FriendlyEditView
  | FriendlyGrepView
  | FriendlyGlobView
  | FriendlyListView
  | FriendlyWebFetchView
  | FriendlyWebSearchView
  | FriendlyCloudSyncView
  | FriendlyEnvironmentView
  | FriendlyEnvironmentListView
  | FriendlySkillView
  | FriendlyCloudObjectView
  | FriendlyTaskStopView
  | FriendlyAskUserView
  | FriendlyAgentView

export interface FriendlyToolBuildOptions {
  status?: 'running' | 'done' | 'error' | string
  resultAvailable?: boolean
  errorAvailable?: boolean
  // WebFetch 展示元数据(favicon/标题),由 tool call 透传;缺失时回退正文/host 解析
  webFetchMeta?: WebFetchMeta
  // cloud_pull / cloud_push 的实时传输进度（仅 live 通道）
  progress?: ToolProgressMeta
  // Agent 工具的子会话元数据（live 进度 + 持久化终态）
  subagentMeta?: SubagentMeta
}

const TODO_WRITE_TOOL_NAMES = new Set(['todowrite', 'todo_write', 'todo-write', 'todo.write'])
// Bash is the shell tool exec_command replaced; history still holds its calls.
const COMMAND_TOOL_NAMES = new Set(['exec_command', 'bash'])
const STDIN_TOOL_NAMES = new Set(['write_stdin', 'writestdin', 'write-stdin'])
const TASK_STOP_TOOL_NAME = 'taskstop'
const READ_TOOL_NAMES = new Set(['read', 'readfile', 'read_file', 'read-file'])
const WRITE_TOOL_NAMES = new Set(['write', 'writefile', 'write_file', 'write-file'])
const EDIT_TOOL_NAMES = new Set(['edit', 'multiedit', 'multi_edit', 'multi-edit'])
const GREP_TOOL_NAMES = new Set(['grep'])
const GLOB_TOOL_NAMES = new Set(['glob'])
const LIST_TOOL_NAMES = new Set([
  'ls',
  'list',
  'listdir',
  'list_dir',
  'list-dir',
  'listdirectory',
  'list_directory',
  'list-directory',
])
const WEB_FETCH_TOOL_NAMES = new Set([
  'webfetch',
  'web_fetch',
  'web-fetch',
  'fetchurl',
  'fetch_url',
  'fetch-url',
])
const WEB_SEARCH_TOOL_NAMES = new Set([
  'websearch',
  'web_search',
  'web-search',
  'searchweb',
  'search_web',
  'search-web',
])

const ASK_USER_TOOL_NAMES = new Set(['askuserquestion', 'ask_user_question'])
const CLOUD_PULL_TOOL_NAME = 'cloud_pull'
const CLOUD_PUSH_TOOL_NAME = 'cloud_push'
const CLOUD_DEFAULT_DIR = '/cloud'
const CLOUD_TREE_TOOL_NAME = 'cloud_tree'
const CLOUD_OBJECT_ACTIONS = new Map<string, FriendlyCloudObjectAction>([
  ['get_download_url', 'link'],
  ['get_object_info', 'info'],
  ['delete_object', 'delete'],
])
const CLOUD_OBJECT_DISPLAY_NAMES: Record<
  FriendlyCloudObjectAction,
  FriendlyCloudObjectView['displayName']
> = {
  link: '生成下载链接',
  info: '查看云端文件信息',
  delete: '删除云端文件',
}
const SKILL_TOOL_NAME = 'activate_skill'
const ENVIRONMENT_LIST_TOOL_NAME = 'query_environments'
const ENVIRONMENT_TOOL_NAME = 'use_environment'
// The backend's MachineIDPrefix: tells a machine from a container before the result.
const MACHINE_ID_PREFIX = 'm-'

function normalizeToolName(name: string): string {
  return name.trim().replace(/\s+/g, '').toLowerCase()
}

function isTodoWriteTool(name: string): boolean {
  return TODO_WRITE_TOOL_NAMES.has(normalizeToolName(name))
}

function isCommandTool(name: string): boolean {
  return COMMAND_TOOL_NAMES.has(normalizeToolName(name))
}

function isStdinTool(name: string): boolean {
  return STDIN_TOOL_NAMES.has(normalizeToolName(name))
}

function isReadTool(name: string): boolean {
  return READ_TOOL_NAMES.has(normalizeToolName(name))
}

export function isReadToolName(name: string): boolean {
  return isReadTool(name)
}

function isWriteTool(name: string): boolean {
  return WRITE_TOOL_NAMES.has(normalizeToolName(name))
}

export function isWriteToolName(name: string): boolean {
  return isWriteTool(name)
}

function isEditTool(name: string): boolean {
  return EDIT_TOOL_NAMES.has(normalizeToolName(name))
}

export function isEditToolName(name: string): boolean {
  return isEditTool(name)
}

function isGrepTool(name: string): boolean {
  return GREP_TOOL_NAMES.has(normalizeToolName(name))
}

function isGlobTool(name: string): boolean {
  return GLOB_TOOL_NAMES.has(normalizeToolName(name))
}

function isListTool(name: string): boolean {
  return LIST_TOOL_NAMES.has(normalizeToolName(name))
}

function isWebFetchTool(name: string): boolean {
  return WEB_FETCH_TOOL_NAMES.has(normalizeToolName(name))
}

function isWebSearchTool(name: string): boolean {
  return WEB_SEARCH_TOOL_NAMES.has(normalizeToolName(name))
}

function getStringField(data: Record<string, unknown>, keys: string[]): string {
  for (const key of keys) {
    const value = data[key]
    if (typeof value === 'string') return value
    if (typeof value === 'number') return String(value)
  }
  return ''
}

function getNumberField(data: Record<string, unknown>, keys: string[]): number {
  for (const key of keys) {
    const value = data[key]
    if (typeof value === 'number' && Number.isFinite(value)) return value
    if (typeof value === 'string') {
      const parsed = Number(value)
      if (Number.isFinite(parsed)) return parsed
    }
  }
  return 0
}

function getBooleanField(data: Record<string, unknown>, keys: string[]): boolean {
  for (const key of keys) {
    const value = data[key]
    if (typeof value === 'boolean') return value
    if (typeof value === 'string') return value.toLowerCase() === 'true'
  }
  return false
}

function getStringArrayField(data: Record<string, unknown>, keys: string[]): string[] {
  for (const key of keys) {
    const value = data[key]
    if (!Array.isArray(value)) continue
    return value
      .filter((item): item is string => typeof item === 'string')
      .map((item) => item.trim())
      .filter(Boolean)
  }
  return []
}

function getFlexibleStringArrayField(data: Record<string, unknown>, keys: string[]): string[] {
  for (const key of keys) {
    const value = data[key]
    if (Array.isArray(value)) {
      return value
        .filter((item): item is string => typeof item === 'string')
        .map((item) => item.trim())
        .filter(Boolean)
    }
    if (typeof value === 'string') {
      return value
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean)
    }
  }
  return []
}

function normalizeTodoStatus(value: unknown): FriendlyTodoStatus {
  if (value === 'completed' || value === 'done') return 'completed'
  if (value === 'in_progress' || value === 'active' || value === 'running') return 'in_progress'
  return 'pending'
}

function normalizeGrepMode(value: string): FriendlyGrepMode {
  if (value === 'content' || value === 'count') return value
  return 'files_with_matches'
}

interface ParsedGrepContentLine {
  id: string
  file: string
  lineNumber: string
  text: string
  isMatch: boolean
  hasLocation: boolean
  index: number
}

function getTodoWritePayload(parsedArgs: unknown): unknown[] | null {
  if (!isPlainObject(parsedArgs) || !Array.isArray(parsedArgs.todos)) return null
  return parsedArgs.todos
}

function buildTodoWriteView(parsedArgs: unknown): FriendlyTodoWriteView {
  const rawTodos = getTodoWritePayload(parsedArgs) ?? []
  const todos = rawTodos
    .filter(isPlainObject)
    .map((todo, index) => {
      const content = getStringField(todo, ['content', 'title', 'task', 'text']).trim()
      // The backend has no ids: the position is the item's identity. Its text grows
      // while the plan streams, so keying on it would remount the row every chunk.
      const id = getStringField(todo, ['id']).trim() || String(index)
      return {
        id,
        content,
        status: normalizeTodoStatus(todo.status),
      }
    })
    .filter((todo) => todo.content.length > 0)

  return {
    kind: 'todo-write',
    displayName: '更新计划',
    todos,
  }
}

function parseGrepContentLine(line: string, index: number): ParsedGrepContentLine | null {
  if (line.trim() === '--') return null

  const match = line.match(/^(.+?)([:-])(\d+)\2(.*)$/)
  if (!match) {
    return {
      id: `${index}-${line}`,
      file: '',
      lineNumber: '',
      text: line,
      isMatch: true,
      hasLocation: false,
      index,
    }
  }

  return {
    id: `${index}-${match[1]}-${match[3]}`,
    file: match[1] ?? '',
    lineNumber: match[3] ?? '',
    text: match[4] ?? '',
    isMatch: match[2] === ':',
    hasLocation: true,
    index,
  }
}

function getGrepContextRadius(args: Record<string, unknown>, entries: ParsedGrepContentLine[]) {
  const context = Math.max(
    getNumberField(args, ['context']),
    getNumberField(args, ['-C']),
    getNumberField(args, ['-B']),
    getNumberField(args, ['-A'])
  )
  if (context > 0) return context
  return entries.some((entry) => entry.hasLocation && !entry.isMatch) ? 2 : 0
}

function buildGrepContentMatches(
  lines: string[],
  args: Record<string, unknown>
): FriendlyGrepContentMatch[] {
  const entries = lines
    .map(parseGrepContentLine)
    .filter((entry): entry is ParsedGrepContentLine => entry !== null)
  const locationEntries = entries.filter((entry) => entry.hasLocation)
  const contextRadius = getGrepContextRadius(args, entries)

  return entries
    .filter((entry) => entry.isMatch)
    .map((match) => {
      const lineNumber = Number(match.lineNumber)
      const previewEntries =
        match.hasLocation && Number.isFinite(lineNumber)
          ? locationEntries.filter((entry) => {
              if (entry.file !== match.file) return false
              const entryLineNumber = Number(entry.lineNumber)
              return (
                Number.isFinite(entryLineNumber) &&
                Math.abs(entryLineNumber - lineNumber) <= contextRadius
              )
            })
          : [match]

      const previewLines = (previewEntries.length ? previewEntries : [match]).map((entry) => ({
        id: entry.id,
        lineNumber: entry.lineNumber,
        text: entry.text,
        isMatch: entry.id === match.id,
      }))

      return {
        id: match.id,
        file: match.file,
        lineNumber: match.lineNumber,
        text: match.text,
        previewLines,
      }
    })
}

function parseGrepCountLine(line: string, index: number): FriendlyGrepCount {
  const idx = line.lastIndexOf(':')
  if (idx < 0) return { id: `${index}-${line}`, file: line, count: 0 }
  const count = Number(line.slice(idx + 1).trim())
  return {
    id: `${index}-${line}`,
    file: line.slice(0, idx),
    count: Number.isFinite(count) ? count : 0,
  }
}

function buildGrepView(parsedArgs: unknown, parsedResult: unknown): FriendlyGrepView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const hasResult = isPlainObject(parsedResult)
  const result = hasResult ? parsedResult : {}
  const mode = normalizeGrepMode(
    getStringField(result, ['mode']) || getStringField(args, ['output_mode'])
  )
  const content = getStringField(result, ['content']).trimEnd()
  const contentLines = content ? content.split(/\r?\n/).filter(Boolean) : []
  const filenames = getStringArrayField(result, ['filenames'])
  const numFiles = getNumberField(result, ['numFiles'])

  return {
    kind: 'grep',
    displayName: '搜索关键词',
    pattern: getStringField(args, ['pattern']).trim(),
    path: getStringField(args, ['path']).trim(),
    glob: getStringField(args, ['glob']).trim(),
    type: getStringField(args, ['type']).trim(),
    mode,
    caseInsensitive: getBooleanField(args, ['-i']),
    multiline: getBooleanField(args, ['multiline']),
    headLimit: getStringField(args, ['head_limit']).trim(),
    offset: getStringField(args, ['offset']).trim(),
    numFiles,
    numLines: getNumberField(result, ['numLines']),
    numMatches: getNumberField(result, ['numMatches']),
    filenames: filenames.length ? filenames : mode === 'files_with_matches' ? contentLines : [],
    contentMatches: mode === 'content' ? buildGrepContentMatches(contentLines, args) : [],
    countEntries: mode === 'count' ? contentLines.map(parseGrepCountLine) : [],
    noMatches:
      hasResult && numFiles === 0 && (content === '' || /No (matches|files) found/i.test(content)),
  }
}

function normalizeGlobFilePath(value: string): string {
  return value
    .replace(/^\s*[-*]\s+/, '')
    .replace(/^\s*\d+[.)]\s+/, '')
    .trim()
}

function getGlobFilesFromResult(parsedResult: unknown): string[] {
  if (Array.isArray(parsedResult)) {
    return parsedResult
      .filter((item): item is string => typeof item === 'string')
      .map(normalizeGlobFilePath)
      .filter(Boolean)
  }

  if (isPlainObject(parsedResult)) {
    const arrayFiles = getStringArrayField(parsedResult, [
      'files',
      'filenames',
      'matches',
      'paths',
      'results',
    ])
    if (arrayFiles.length) return arrayFiles.map(normalizeGlobFilePath).filter(Boolean)

    const content = getStringField(parsedResult, ['content', 'output']).trim()
    if (content) return getGlobFilesFromResult(content)
  }

  if (typeof parsedResult === 'string') {
    return parsedResult
      .split(/\r?\n/)
      .map(normalizeGlobFilePath)
      .filter((line) => line.length > 0 && !/^No files found/i.test(line))
      .filter((line) => !/^Found \d+ files?$/i.test(line))
  }

  return []
}

function buildGlobView(parsedArgs: unknown, parsedResult: unknown): FriendlyGlobView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const files = getGlobFilesFromResult(parsedResult)
  const fileCountFromResult = isPlainObject(parsedResult)
    ? getNumberField(parsedResult, ['numFiles', 'fileCount', 'count', 'total'])
    : 0
  const noMatches =
    (isPlainObject(parsedResult) &&
      fileCountFromResult === 0 &&
      (getStringArrayField(parsedResult, ['files', 'filenames', 'matches', 'paths', 'results'])
        .length === 0 ||
        /No files found/i.test(getStringField(parsedResult, ['content', 'output'])))) ||
    (typeof parsedResult === 'string' && /No files found/i.test(parsedResult))

  return {
    kind: 'glob',
    displayName: '查找文件',
    pattern: getStringField(args, ['pattern', 'glob']).trim(),
    path: getStringField(args, ['path']).trim(),
    files: files.map((path, index) => ({
      id: `${index}-${path}`,
      path,
    })),
    fileCount: fileCountFromResult || files.length,
    noMatches,
  }
}

const LIST_RESULT_KEYS = ['entries', 'items', 'files', 'paths', 'children', 'results']
const LIST_COUNT_KEYS = ['numEntries', 'entryCount', 'numItems', 'itemCount', 'count', 'total']
const NO_LIST_ENTRIES_PATTERN =
  /No (files|entries|items|children|directory entries) found|directory is empty|empty directory|Found 0 (entries|items|files|directories)/i

function shouldSkipListLine(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed) return true
  if (/^total\s+\d+$/i.test(trimmed)) return true
  if (/^Found \d+ (entries|items|files|directories|paths)$/i.test(trimmed)) return true
  return NO_LIST_ENTRIES_PATTERN.test(trimmed)
}

function getListLineDepth(line: string): number {
  const markerIndex = line.search(/├──|└──|├─|└─|`--|\+--/)
  if (markerIndex >= 0) {
    const prefix = line.slice(0, markerIndex)
    return prefix.match(/[│|]\s{2,}|\s{4}/g)?.length ?? 0
  }

  const leadingSpaces = line.match(/^\s*/)?.[0].length ?? 0
  return Math.floor(leadingSpaces / 2)
}

function normalizeListEntryPath(line: string): string {
  return line
    .replace(/^\s*(?:[-*]\s+|\d+[.)]\s+)/, '')
    .replace(/^\s*(?:(?:[│|]\s{2,})|\s{2,})*(?:├──|└──|├─|└─|`--|\+--)\s*/, '')
    .replace(/^\s*(?:[│|]\s*)+/, '')
    .trim()
}

function buildListEntryFromString(line: string, index: number): FriendlyListEntry | null {
  if (shouldSkipListLine(line)) return null

  const path = normalizeListEntryPath(line)
  if (!path) return null

  return {
    id: `${index}-${path}`,
    name: getFileName(path.replace(/[\\/]+$/, '')) || path,
    path,
    isDirectory: /[\\/]$/.test(path),
    depth: getListLineDepth(line),
  }
}

function buildListEntriesFromString(content: string): FriendlyListEntry[] {
  const entries: FriendlyListEntry[] = []
  for (const line of content.split(/\r?\n/)) {
    const entry = buildListEntryFromString(line, entries.length)
    if (entry) entries.push(entry)
  }
  return entries
}

function buildListEntryFromObject(
  item: Record<string, unknown>,
  index: number
): FriendlyListEntry | null {
  const path =
    getStringField(item, ['path', 'file_path', 'filePath', 'fullPath', 'name']).trim() ||
    getStringField(item, ['label']).trim()
  if (!path) return null

  const rawType = getStringField(item, ['type', 'kind']).trim().toLowerCase()
  const isDirectory =
    getBooleanField(item, ['isDirectory', 'is_directory', 'isDir', 'directory']) ||
    rawType === 'directory' ||
    rawType === 'dir' ||
    rawType === 'folder' ||
    /[\\/]$/.test(path)

  return {
    id: `${index}-${path}`,
    name:
      getStringField(item, ['name', 'label']).trim() || getFileName(path.replace(/[\\/]+$/, '')),
    path,
    isDirectory,
    depth: getNumberField(item, ['depth', 'level']),
  }
}

function buildListEntriesFromArray(items: unknown[]): FriendlyListEntry[] {
  const entries: FriendlyListEntry[] = []
  for (const item of items) {
    if (typeof item === 'string' || typeof item === 'number') {
      entries.push(...buildListEntriesFromString(String(item)))
      continue
    }

    if (!isPlainObject(item)) continue
    const entry = buildListEntryFromObject(item, entries.length)
    if (entry) entries.push(entry)
  }
  return entries.map((entry, index) => ({
    ...entry,
    id: `${index}-${entry.path}`,
  }))
}

function getListEntriesFromResult(parsedResult: unknown): FriendlyListEntry[] {
  if (Array.isArray(parsedResult)) return buildListEntriesFromArray(parsedResult)

  if (isPlainObject(parsedResult)) {
    for (const key of LIST_RESULT_KEYS) {
      const value = parsedResult[key]
      if (Array.isArray(value)) return buildListEntriesFromArray(value)
    }

    const content = getStringField(parsedResult, ['content', 'output']).trim()
    if (content) return buildListEntriesFromString(content)
  }

  if (typeof parsedResult === 'string') return buildListEntriesFromString(parsedResult)

  return []
}

function resultHasNoListEntries(parsedResult: unknown): boolean {
  if (Array.isArray(parsedResult)) return parsedResult.length === 0

  if (isPlainObject(parsedResult)) {
    for (const key of LIST_RESULT_KEYS) {
      const value = parsedResult[key]
      if (Array.isArray(value)) {
        return value.length === 0 && getNumberField(parsedResult, LIST_COUNT_KEYS) === 0
      }
    }

    const content = getStringField(parsedResult, ['content', 'output']).trim()
    if (content) return NO_LIST_ENTRIES_PATTERN.test(content) || /^total\s+0$/i.test(content)

    const hasCount = LIST_COUNT_KEYS.some((key) => key in parsedResult)
    return hasCount && getNumberField(parsedResult, LIST_COUNT_KEYS) === 0
  }

  if (typeof parsedResult === 'string') {
    const content = parsedResult.trim()
    return content === '' || NO_LIST_ENTRIES_PATTERN.test(content) || /^total\s+0$/i.test(content)
  }

  return false
}

function buildListView(parsedArgs: unknown, parsedResult: unknown): FriendlyListView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const entries = getListEntriesFromResult(parsedResult)
  const entryCountFromResult = isPlainObject(parsedResult)
    ? getNumberField(parsedResult, LIST_COUNT_KEYS)
    : 0

  return {
    kind: 'list',
    displayName: '列出目录',
    path: getStringField(args, ['path', 'dir', 'directory']).trim(),
    ignore: getFlexibleStringArrayField(args, ['ignore', 'ignores', 'exclude', 'excludes']),
    entries,
    entryCount: entryCountFromResult || entries.length,
    noEntries: resultHasNoListEntries(parsedResult),
    summary: '',
  }
}

// A failed tool reaches the model as {"error": msg} (the backend's toolErrorHandler),
// shown as text the way the raw result view shows it.
export function getToolResultError(parsedResult: unknown): string {
  return isPlainObject(parsedResult) && Object.keys(parsedResult).length === 1
    ? formatValue(getStringField(parsedResult, ['error']))
    : ''
}

/** A call's failure: its own error, else an {error} result (how the backend reports a tool error). */
export function getToolCallFailure(
  toolCall: { status: string; error?: string },
  parsedResult: unknown
): string {
  return (toolCall.status === 'error' && toolCall.error) || getToolResultError(parsedResult)
}

const CLOUD_TREE_ENTRY_PATTERN = /^((?:│ {3}| {4})*)[├└]── (.+)$/
const CLOUD_TREE_FILE_PATTERN = /^(.*\S) {2}\((.+)\)$/
const CLOUD_TREE_TOTAL_PATTERN = /^(\d+) files, (.+) total$/
const CLOUD_TREE_CAP_PATTERN = /^\.\.\. (\d+) more lines/

// The result is the text doCloudTree renders: a "cloud:/" root, one ├──/└── line per
// entry (files as "name  (size)", directories as "name/"), an optional
// "... N more lines" cap, then "N files, X total". Anything else yields no entries.
function buildCloudTreeView(parsedArgs: unknown, parsedResult: unknown): FriendlyListView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const view: FriendlyListView = {
    kind: 'list',
    displayName: '查看云端文件',
    path: cloudLabel(getStringField(args, ['path'])),
    ignore: [],
    entries: [],
    entryCount: 0,
    noEntries: false,
    summary: '',
  }
  const lines = typeof parsedResult === 'string' ? parsedResult.trimEnd().split('\n') : []
  if (lines[0] !== 'cloud:/') return view
  // An externalized result's preview may stop before the totals line, cutting its
  // last line short; that line is dropped rather than shown as a partial name.
  const total = lines.at(-1)?.match(CLOUD_TREE_TOTAL_PATTERN)

  let hiddenLines = 0
  for (const line of lines.slice(1, total ? undefined : -1)) {
    const cap = line.match(CLOUD_TREE_CAP_PATTERN)
    if (cap) {
      hiddenLines = Number(cap[1])
      continue
    }
    const entry = line.match(CLOUD_TREE_ENTRY_PATTERN)
    if (!entry) continue
    const label = entry[2] ?? ''
    const file = label.match(CLOUD_TREE_FILE_PATTERN)
    const path = file?.[1] ?? label
    view.entries.push({
      id: `${view.entries.length}-${path}`,
      name: path.replace(/\/$/, ''),
      path,
      isDirectory: !file,
      depth: (entry[1] ?? '').length / 4,
      ...(file ? { size: file[2] } : {}),
    })
  }

  view.entryCount = view.entries.length + hiddenLines
  view.noEntries = total?.[1] === '0'
  view.summary = total ? `${total[1]} 个文件 · ${total[2]}` : ''
  return view
}

function getUrlHost(url: string): string {
  if (!url) return ''
  try {
    return new URL(url).host
  } catch {
    return url.replace(/^https?:\/\//i, '').split(/[/?#]/)[0] ?? ''
  }
}

function compactWebContent(value: string): string {
  return value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .join('\n')
    .trim()
}

function getWebFetchContent(parsedResult: unknown): string {
  if (isPlainObject(parsedResult)) {
    return compactWebContent(
      getStringField(parsedResult, [
        'result',
        'content',
        'text',
        'markdown',
        'body',
        'summary',
        'output',
      ])
    )
  }

  if (typeof parsedResult === 'string' || typeof parsedResult === 'number') {
    return compactWebContent(String(parsedResult))
  }

  return ''
}

function getWebSearchQuery(parsedArgs: unknown, parsedResult: unknown): string {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const fromObject =
    getStringField(result, ['query']).trim() || getStringField(args, ['query']).trim()
  if (fromObject) return fromObject

  if (typeof parsedResult !== 'string') return ''
  const match = /^Web search results for query:\s*"([^"]+)"/im.exec(parsedResult)
  return match?.[1]?.trim() ?? ''
}

function getWebSearchHitFromObject(
  item: Record<string, unknown>,
  index: number
): FriendlyWebSearchResult | null {
  const url = getStringField(item, ['url', 'href', 'link']).trim()
  if (!url) return null

  const title =
    getStringField(item, ['title', 'name']).trim() || getUrlHost(url) || `搜索结果 ${index + 1}`
  const snippet = getStringField(item, [
    'snippet',
    'description',
    'summary',
    'content',
    'text',
    'body',
  ]).trim()

  return {
    id: `${index}-${url}`,
    title,
    url,
    host: getUrlHost(url),
    snippet,
  }
}

function appendWebSearchHitsFromArray(items: unknown[], results: FriendlyWebSearchResult[]): void {
  for (const item of items) {
    if (typeof item === 'string') {
      const url = item.trim()
      if (!url) continue
      results.push({
        id: `${results.length}-${url}`,
        title: getUrlHost(url) || url,
        url,
        host: getUrlHost(url),
        snippet: '',
      })
      continue
    }

    if (!isPlainObject(item)) continue
    const hit = getWebSearchHitFromObject(item, results.length)
    if (hit) results.push(hit)
  }
}

function appendWebSearchHitsFromBlocks(
  blocks: unknown[],
  results: FriendlyWebSearchResult[]
): void {
  for (const block of blocks) {
    if (Array.isArray(block)) {
      appendWebSearchHitsFromArray(block, results)
      continue
    }

    if (!isPlainObject(block)) continue
    for (const key of ['content', 'hits', 'results', 'items', 'links']) {
      const value = block[key]
      if (Array.isArray(value)) appendWebSearchHitsFromArray(value, results)
    }
  }
}

function getWebSearchResultsFromObject(
  parsedResult: Record<string, unknown>
): FriendlyWebSearchResult[] {
  const results: FriendlyWebSearchResult[] = []

  for (const key of ['results', 'hits', 'items', 'links', 'web']) {
    const value = parsedResult[key]
    if (!Array.isArray(value)) continue

    if (value.some((item) => isPlainObject(item) && Array.isArray(item.content))) {
      appendWebSearchHitsFromBlocks(value, results)
    } else {
      appendWebSearchHitsFromArray(value, results)
    }
  }

  return dedupeWebSearchResults(results)
}

function getWebSearchResultsFromString(parsedResult: string): FriendlyWebSearchResult[] {
  const results: FriendlyWebSearchResult[] = []
  const linkPattern = /^Links:\s*(\[[^\n]+\])\s*$/gim
  let match: RegExpExecArray | null

  while ((match = linkPattern.exec(parsedResult))) {
    const links = match[1]
    if (!links) continue
    try {
      const parsedLinks = JSON.parse(links) as unknown
      if (Array.isArray(parsedLinks)) appendWebSearchHitsFromArray(parsedLinks, results)
    } catch {
      // Ignore malformed link blocks and let the caller fall back to raw details.
    }
  }

  return dedupeWebSearchResults(results)
}

function dedupeWebSearchResults(results: FriendlyWebSearchResult[]): FriendlyWebSearchResult[] {
  const seen = new Set<string>()
  const deduped: FriendlyWebSearchResult[] = []

  for (const result of results) {
    if (seen.has(result.url)) continue
    seen.add(result.url)
    deduped.push({
      ...result,
      id: `${deduped.length}-${result.url}`,
    })
  }

  return deduped
}

function resultHasNoWebSearchResults(parsedResult: unknown): boolean {
  if (isPlainObject(parsedResult)) {
    const count = getNumberField(parsedResult, ['count', 'total', 'resultCount', 'numResults'])
    const hasCount = ['count', 'total', 'resultCount', 'numResults'].some(
      (key) => key in parsedResult
    )
    if (hasCount && count === 0) return true
    return getWebSearchResultsFromObject(parsedResult).length === 0 && hasCount
  }

  if (typeof parsedResult === 'string') {
    return /No links found|No results found|Found 0 results/i.test(parsedResult)
  }

  return false
}

function buildWebSearchView(parsedArgs: unknown, parsedResult: unknown): FriendlyWebSearchView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const results = isPlainObject(parsedResult)
    ? getWebSearchResultsFromObject(parsedResult)
    : typeof parsedResult === 'string'
      ? getWebSearchResultsFromString(parsedResult)
      : []

  const resultCountFromObject = isPlainObject(parsedResult)
    ? getNumberField(parsedResult, ['count', 'total', 'resultCount', 'numResults'])
    : 0

  return {
    kind: 'web-search',
    displayName: '搜索网页',
    query: getWebSearchQuery(parsedArgs, parsedResult),
    allowedDomains: getFlexibleStringArrayField(args, ['allowed_domains', 'allowedDomains']),
    blockedDomains: getFlexibleStringArrayField(args, ['blocked_domains', 'blockedDomains']),
    results,
    resultCount: resultCountFromObject || results.length,
    noResults: resultHasNoWebSearchResults(parsedResult),
  }
}

function buildWebExcerpt(content: string): string {
  if (content.length <= 360) return content
  return `${content.slice(0, 357).trimEnd()}...`
}

// 标题保底：从正文 markdown 提取首个 H1（# 标题 或 setext === 下划线）。
// 零网络、对所有 fetch backend 通用 —— 后端没给 title 时用它,再不行才回退 host。
function extractTitleFromContent(content: string): string {
  for (const raw of content.split('\n')) {
    const line = raw.trim()
    const atx = /^#\s+(.+?)\s*#*$/.exec(line)
    if (atx?.[1]) return atx[1].trim()
  }
  return ''
}

function resultHasNoWebContent(parsedResult: unknown): boolean {
  if (isPlainObject(parsedResult)) {
    const hasContentKey = [
      'result',
      'content',
      'text',
      'markdown',
      'body',
      'summary',
      'output',
    ].some((key) => key in parsedResult)
    return hasContentKey && getWebFetchContent(parsedResult) === ''
  }

  return typeof parsedResult === 'string' && parsedResult.trim() === ''
}

function buildWebFetchView(
  parsedArgs: unknown,
  parsedResult: unknown,
  meta?: WebFetchMeta
): FriendlyWebFetchView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const argUrl = getStringField(args, ['url', 'uri', 'href']).trim()
  const resultUrl = getStringField(result, ['url']).trim()
  // 优先级:后端元数据 → 结果 JSON → 入参
  const url = meta?.url?.trim() || resultUrl || argUrl
  const content = getWebFetchContent(parsedResult)

  // 标题优先级:后端 title → 结果 JSON title → 正文首个 H1 → ''(组件再回退 host)
  const title =
    meta?.title?.trim() ||
    getStringField(result, ['title']).trim() ||
    extractTitleFromContent(content)

  return {
    kind: 'web-fetch',
    displayName: '访问网页',
    url,
    host: meta?.host?.trim() || getUrlHost(url),
    prompt: getStringField(args, ['prompt', 'query', 'instruction', 'instructions']).trim(),
    title,
    favicon: meta?.favicon?.trim() || '',
    content,
    excerpt: buildWebExcerpt(content),
    noContent: resultHasNoWebContent(parsedResult),
  }
}

// The server answers exec_command, write_stdin and a session's TaskStop in one
// layout: optional note lines, then "Wall time", the exit or session line, an
// optional "Original token count" with the full output's saved path (or why it
// could not be saved), and "Output:" followed by the output.
const EXEC_RESULT_HEADER =
  /^Wall time: [\d.]+ seconds\n(?:Process exited with code (-?\d+)|Process running with session ID \S+)\n(?:Original token count: \d+\n)?(?:Full output saved to (.+); Read or Grep it for the omitted part\.\n|Full output could not be saved: .*\n)?Output:\n/m

interface ExecResult {
  notes: string[]
  exited: boolean
  exitCode: string
  output: string
  savedPath: string
}

function parseExecResult(result: string): ExecResult | null {
  const header = EXEC_RESULT_HEADER.exec(result)
  if (!header) return null
  return {
    notes: result
      .slice(0, header.index)
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean),
    exited: header[1] !== undefined,
    exitCode: header[1] ?? '',
    output: result.slice(header.index + header[0].length).trimEnd(),
    savedPath: header[2] ?? '',
  }
}

// A result outside the layout (an error text) is shown as plain output.
function resultAsExec(parsedResult: unknown): ExecResult {
  const text = typeof parsedResult === 'string' ? parsedResult : ''
  return (
    parseExecResult(text) ?? {
      notes: [],
      exited: false,
      exitCode: '',
      output: text.trimEnd(),
      savedPath: '',
    }
  )
}

function buildCommandView(parsedArgs: unknown, parsedResult: unknown): FriendlyCommandView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  return {
    kind: 'command',
    displayName: '运行命令',
    description: getStringField(args, ['description']).trim(),
    command: getStringField(args, ['cmd', 'command']).trim(),
    workdir: getStringField(args, ['workdir']).trim(),
    ...resultAsExec(parsedResult),
  }
}

// escapeStdin renders what was typed: ⏎ for Enter (\r, \n or \r\n), ^C-style
// for other control bytes, so a bare interrupt is still visible.
export function escapeStdin(chars: string): string {
  let out = ''
  for (const ch of chars.replace(/\r\n/g, '\n')) {
    const code = ch.charCodeAt(0)
    if (ch === '\n' || ch === '\r') out += '⏎'
    else if (ch === '\t') out += '⇥'
    else if (code < 0x20) out += `^${String.fromCharCode(code + 0x40)}`
    else if (code === 0x7f) out += '^?'
    else out += ch
  }
  return out
}

const STDIN_DISPLAY_NAMES: Record<FriendlyStdinAction, FriendlyStdinView['displayName']> = {
  write: '向后台命令输入',
  poll: '查看后台命令输出',
  stop: '停止后台命令',
}

function buildSessionView(
  action: FriendlyStdinAction,
  sessionId: string,
  chars: string,
  result: ExecResult
): FriendlyStdinView {
  return {
    kind: 'stdin',
    action,
    displayName: STDIN_DISPLAY_NAMES[action],
    sessionId,
    shortId: sessionId.slice(0, 8),
    input: escapeStdin(chars),
    hasInput: chars !== '',
    exited: result.exited,
    exitCode: result.exitCode,
    output: result.output,
    savedPath: result.savedPath,
  }
}

function buildStdinView(parsedArgs: unknown, parsedResult: unknown): FriendlyStdinView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const chars = typeof args.chars === 'string' ? args.chars : ''
  return buildSessionView(
    chars ? 'write' : 'poll',
    getStringField(args, ['session_id']).trim(),
    chars,
    resultAsExec(parsedResult)
  )
}

// Only a stopped exec_command session answers in the exec layout; any other
// task's TaskStop result is a task record (buildTaskStopView).
function buildSessionStopView(
  parsedArgs: unknown,
  parsedResult: unknown
): FriendlyStdinView | null {
  const result = typeof parsedResult === 'string' ? parseExecResult(parsedResult) : null
  if (!result) return null
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  return buildSessionView('stop', getStringField(args, ['task_id']).trim(), '', result)
}

function parseReadLines(content: string, startLine: number): FriendlyReadLine[] {
  return content
    .split(/\r?\n/)
    .filter((line) => line.length > 0)
    .map((line, index) => {
      const match = line.match(/^(\d+)\t(.*)$/)
      const fallbackLineNumber = startLine > 0 ? String(startLine + index) : ''
      const lineNumber = match?.[1] ?? fallbackLineNumber
      const text = match?.[2] ?? line
      return {
        id: `${index}-${lineNumber}-${text}`,
        lineNumber,
        text,
      }
    })
}

function buildReadView(parsedArgs: unknown, parsedResult: unknown): FriendlyReadView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : null

  const resultContent = result ? getStringField(result, ['content']).trimEnd() : ''
  const stringContent = typeof parsedResult === 'string' ? parsedResult.trimEnd() : ''
  const content = resultContent || stringContent
  const startLine =
    (result ? getNumberField(result, ['start_line', 'startLine']) : 0) ||
    getNumberField(args, ['offset'])
  const lines = content ? parseReadLines(content, startLine) : []
  const type = result ? getStringField(result, ['type']).trim() : ''

  return {
    kind: 'read',
    displayName: '读取文件',
    filePath:
      (result ? getStringField(result, ['file_path', 'filePath']).trim() : '') ||
      getStringField(args, ['file_path', 'filePath', 'path']).trim(),
    offset: getStringField(args, ['offset']).trim(),
    limit: getStringField(args, ['limit']).trim(),
    type,
    startLine,
    numLines: (result ? getNumberField(result, ['num_lines', 'numLines']) : 0) || lines.length,
    totalLines: result ? getNumberField(result, ['total_lines', 'totalLines']) : 0,
    content,
    lines,
    unchanged: type === 'file_unchanged' || /^File unchanged/i.test(content),
  }
}

function getWriteContent(args: Record<string, unknown>): { content: string; hasContent: boolean } {
  for (const key of ['content', 'body', 'text', 'data']) {
    if (!(key in args)) continue
    const value = args[key]
    if (typeof value === 'string') return { content: value, hasContent: true }
    if (typeof value === 'number') return { content: String(value), hasContent: true }
  }
  return { content: '', hasContent: false }
}

function buildWriteLines(content: string): FriendlyWriteLine[] {
  if (!content) return []
  const normalizedContent = content.replace(/\r\n/g, '\n').replace(/\n$/, '')
  if (!normalizedContent) return []
  return normalizedContent.split('\n').map((text, index) => ({
    id: `${index + 1}-${text}`,
    lineNumber: String(index + 1),
    text,
  }))
}

function buildWriteView(parsedArgs: unknown, parsedResult: unknown): FriendlyWriteView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const filePath = getStringField(args, ['file_path', 'filePath', 'path']).trim()
  const { content, hasContent } = getWriteContent(args)
  const lines = buildWriteLines(content)
  const resultSummary = isPlainObject(parsedResult)
    ? getStringField(parsedResult, ['message', 'summary', 'content']).trim()
    : typeof parsedResult === 'string'
      ? parsedResult.trim()
      : ''

  return {
    kind: 'write',
    displayName: '写入文件',
    filePath,
    fileName: getFileName(filePath),
    content,
    lineCount: lines.length,
    lines,
    hasContent,
    resultSummary,
  }
}

function getFileName(path: string): string {
  const parts = path.split(/[\\/]+/).filter(Boolean)
  return parts.at(-1) || path
}

function compactEditSnippet(value: string): string {
  const text = value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim()

  if (!text) return ''
  return text.length > 48 ? `${text.slice(0, 45)}...` : text
}

function countEditLines(value: string): number {
  if (!value) return 0
  return Math.max(1, value.split(/\r?\n/).length)
}

function buildEditSummary(oldString: string, newString: string): string {
  const oldLines = countEditLines(oldString)
  const newLines = countEditLines(newString)

  if (oldLines > 0 && newLines > 0) {
    return oldLines === newLines ? `${oldLines} 行替换` : `${oldLines} 行改为 ${newLines} 行`
  }
  if (newLines > 0) return `插入 ${newLines} 行`
  if (oldLines > 0) return `删除 ${oldLines} 行`
  return '修改内容'
}

function buildEditLines(value: string, startLine: number, prefix: string): FriendlyEditLine[] {
  if (!value) return []
  return value.split(/\r?\n/).map((text, index) => ({
    id: `${prefix}-${index}-${text}`,
    lineNumber: startLine > 0 ? String(startLine + index) : '',
    text,
  }))
}

function normalizeEditItem(rawEdit: Record<string, unknown>, index: number): FriendlyEditItem {
  const oldString = getStringField(rawEdit, ['old_string', 'oldString', 'old']).trimEnd()
  const newString = getStringField(rawEdit, ['new_string', 'newString', 'new']).trimEnd()
  const oldPreview = compactEditSnippet(oldString)
  const newPreview = compactEditSnippet(newString)
  const startLine = getNumberField(rawEdit, [
    'line_number',
    'lineNumber',
    'start_line',
    'startLine',
    'line',
  ])

  return {
    id: `${index}-${oldPreview}-${newPreview}`,
    index: index + 1,
    startLine,
    oldString,
    newString,
    oldLines: buildEditLines(oldString || '', startLine, `${index}-old`),
    newLines: buildEditLines(newString || '', startLine, `${index}-new`),
    oldPreview,
    newPreview,
    summary: buildEditSummary(oldString, newString),
    replaceAll: getBooleanField(rawEdit, ['replace_all', 'replaceAll']),
  }
}

function buildEditView(parsedArgs: unknown, parsedResult: unknown): FriendlyEditView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const rawEdits = Array.isArray(args.edits) ? args.edits.filter(isPlainObject) : [args]
  const edits = rawEdits
    .map(normalizeEditItem)
    .filter((edit) => edit.oldString.length > 0 || edit.newString.length > 0)
  const filePath = getStringField(args, ['file_path', 'filePath', 'path']).trim()
  const resultSummary = isPlainObject(parsedResult)
    ? getStringField(parsedResult, ['message', 'summary', 'content']).trim()
    : typeof parsedResult === 'string'
      ? parsedResult.trim()
      : ''

  return {
    kind: 'edit',
    displayName: '编辑文件',
    filePath,
    fileName: getFileName(filePath),
    editCount: edits.length,
    edits,
    resultSummary,
  }
}

export function isAskUserTool(name: string): boolean {
  return ASK_USER_TOOL_NAMES.has(normalizeToolName(name))
}

function buildAskUserView(parsedArgs: unknown): FriendlyAskUserView {
  return { kind: 'ask-user', displayName: '提问', questions: parseAskUserQuestions(parsedArgs) }
}

// Bytes track real transfer time better than file counts (one large file vs many small ones).
export function cloudSyncPercent(progress: ToolProgressMeta | undefined): number | null {
  if (!progress) return null
  const ratio =
    progress.total_bytes > 0
      ? progress.bytes / progress.total_bytes
      : progress.total > 0
        ? progress.done / progress.total
        : null
  return ratio === null ? null : Math.min(100, Math.max(0, Math.round(ratio * 100)))
}

function getCloudSyncDirection(name: string): FriendlyCloudSyncDirection | null {
  const normalized = normalizeToolName(name)
  if (normalized === CLOUD_PULL_TOOL_NAME) return 'pull'
  if (normalized === CLOUD_PUSH_TOOL_NAME) return 'push'
  return null
}

function cloudLabel(path: string): string {
  const trimmed = path.trim().replace(/^\/+/, '')
  return trimmed ? `云端/${trimmed}` : '云端'
}

// Mirrors doCloudPush: paths under /cloud/ map to the same cloud path, others to their base name.
function inferCloudPushDest(path: string): string {
  const prefix = `${CLOUD_DEFAULT_DIR}/`
  if (path.startsWith(prefix)) return path.slice(prefix.length)
  return path.split('/').filter(Boolean).at(-1) ?? ''
}

function buildCloudSyncView(
  direction: FriendlyCloudSyncDirection,
  parsedArgs: unknown,
  parsedResult: unknown,
  progress: ToolProgressMeta | undefined
): FriendlyCloudSyncView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : null
  const path = getStringField(args, ['path']).trim()
  const dest = getStringField(args, ['dest']).trim()

  let source: string
  let target: string
  if (direction === 'pull') {
    source = cloudLabel(path)
    target = (result && getStringField(result, ['dest']).trim()) || dest || CLOUD_DEFAULT_DIR
  } else {
    source = path
    const cloudPath =
      (result && getStringField(result, ['cloud_path']).trim()) ||
      dest ||
      (path ? inferCloudPushDest(path) : '')
    target = cloudLabel(cloudPath)
  }

  const files = result
    ? getStringField(result, ['details'])
        .split('\n')
        .map((line) => line.trim())
        .filter((line) => line && !line.startsWith('... and '))
    : []

  return {
    kind: 'cloud-sync',
    displayName: direction === 'pull' ? '拉取云端文件' : '推送到云端',
    direction,
    source,
    target,
    hasResult: result !== null,
    newCount: result ? getNumberField(result, ['new']) : 0,
    updatedCount: result ? getNumberField(result, ['updated']) : 0,
    unchangedCount: result ? getNumberField(result, ['unchanged']) : 0,
    errorCount: result ? getNumberField(result, ['errors']) : 0,
    files,
    createdEnvironment: !!result && !!getStringField(result, ['created_env_id']),
    ...(progress ? { progress } : {}),
  }
}

// One EnvironmentInfo {ID, Kind, WorkDir, Meta} (Go field names). A machine's Meta
// carries status ("online"/"offline") and mounted ("true"/"false") when listed.
function buildEnvironmentInfo(info: Record<string, unknown>): FriendlyEnvironmentInfo {
  const meta = isPlainObject(info.Meta) ? info.Meta : {}
  const isMachine = getStringField(info, ['Kind']) === 'user_machine'
  const mounted = getStringField(meta, ['mounted'])
  let state: FriendlyEnvironmentState = ''
  if (isMachine && getStringField(meta, ['status']) === 'offline') state = 'offline'
  else if (isMachine && mounted) state = mounted === 'true' ? 'mounted' : 'unmounted'
  return {
    id: getStringField(info, ['ID']),
    isMachine,
    name: getStringField(meta, ['name']),
    platform: isMachine
      ? [getStringField(meta, ['os']), getStringField(meta, ['arch'])].filter(Boolean).join('/')
      : getStringField(meta, ['image']),
    workDir: getStringField(info, ['WorkDir']),
    state,
  }
}

// Result is {environment_id, info: EnvironmentInfo}, or {error}.
function buildEnvironmentView(parsedArgs: unknown, parsedResult: unknown): FriendlyEnvironmentView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const info = isPlainObject(result.info) ? buildEnvironmentInfo(result.info) : null
  const environmentId =
    getStringField(result, ['environment_id']) || getStringField(args, ['environment_id'])
  return {
    kind: 'environment',
    displayName: '切换环境',
    environmentId,
    isMachine: info ? info.isMachine : environmentId.startsWith(MACHINE_ID_PREFIX),
    info,
  }
}

// Result is {environments: EnvironmentInfo[], count}, or {error}.
function buildEnvironmentListView(
  parsedArgs: unknown,
  parsedResult: unknown
): FriendlyEnvironmentListView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const list =
    isPlainObject(parsedResult) && Array.isArray(parsedResult.environments)
      ? parsedResult.environments
      : null
  return {
    kind: 'environment-list',
    displayName: '查看环境',
    environmentId: getStringField(args, ['environment_id']),
    allSessions: getStringField(args, ['scope']) === 'all',
    environments: (list ?? []).filter(isPlainObject).map(buildEnvironmentInfo),
    hasResult: list !== null,
  }
}

const SKILL_PATTERN = /^<skill_content name="([^"]*)">/
const SKILL_DIRECTORY_PATTERN = /\n\nSkill directory: (.+)/
const SKILL_RESOURCE_PATTERN = /<file>(.*?)<\/file>/g

// The backend's xmlEscape covers &, < and >.
function unescapeXml(value: string): string {
  return value.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&')
}

// Result is the <skill_content> document formatSkillContent writes, or {error}.
// The instruction body is for the model; the view shows what the skill brings along.
function buildSkillView(parsedArgs: unknown, parsedResult: unknown): FriendlySkillView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const view: FriendlySkillView = {
    kind: 'skill',
    displayName: '启用技能',
    name: getStringField(args, ['name']),
    directory: '',
    resources: [],
    hasResult: false,
    hasBundle: false,
  }
  if (typeof parsedResult !== 'string') return view
  const content = parsedResult.match(SKILL_PATTERN)
  if (!content) return view
  // The resource block follows the body, so only its tail is parsed.
  const resourceStart = parsedResult.lastIndexOf('<skill_resources>')
  view.hasResult = true
  view.name = content[1] || view.name
  view.directory = parsedResult.match(SKILL_DIRECTORY_PATTERN)?.[1]?.trim() ?? ''
  view.resources =
    resourceStart < 0
      ? []
      : [...parsedResult.slice(resourceStart).matchAll(SKILL_RESOURCE_PATTERN)].map((match) =>
          unescapeXml(match[1] ?? '')
        )
  view.hasBundle = !!view.directory || view.resources.length > 0
  return view
}

// The model may pass the full key; the user's "u/<id>/" prefix is not theirs to see.
function stripUserS3Prefix(key: string): string {
  return key.trim().replace(/^u\/[^/]+\//, '')
}

function getSafeHttpUrl(value: string): string {
  try {
    const url = new URL(value)
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : ''
  } catch {
    return ''
  }
}

// Results: link {url, expires_in}, info {key, size, content_type, mod_time},
// delete {success}; any of them may be {error}.
function buildCloudObjectView(
  action: FriendlyCloudObjectAction,
  parsedArgs: unknown,
  parsedResult: unknown
): FriendlyCloudObjectView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const url = getSafeHttpUrl(getStringField(result, ['url']))
  const key = getStringField(result, ['key']) || getStringField(args, ['s3_key'])
  const hasResult =
    action === 'link'
      ? !!url
      : action === 'info'
        ? 'size' in result && 'key' in result
        : result.success === true
  return {
    kind: 'cloud-object',
    displayName: CLOUD_OBJECT_DISPLAY_NAMES[action],
    action,
    path: key ? cloudLabel(stripUserS3Prefix(key)) : '',
    url,
    host: getUrlHost(url),
    expiresInSeconds: getNumberField(result, ['expires_in']),
    size: getNumberField(result, ['size']),
    contentType: getStringField(result, ['content_type']),
    modTime: getStringField(result, ['mod_time']),
    hasResult,
  }
}

// Result is the BackgroundTask {id, tool, status, cancel_requested_at?, ...}, or {error}.
function buildTaskStopView(parsedArgs: unknown, parsedResult: unknown): FriendlyTaskStopView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const result = isPlainObject(parsedResult) ? parsedResult : {}
  const taskId = getStringField(result, ['id']) || getStringField(args, ['task_id'])
  return {
    kind: 'task-stop',
    displayName: '停止后台任务',
    taskId,
    shortId: taskId.slice(0, 8),
    tool: getStringField(result, ['tool']),
    status: getStringField(result, ['status']) as BackgroundTaskStatus | '',
    cancelRequested: !!getStringField(result, ['cancel_requested_at']),
  }
}

const AGENT_TOOL_NAME = 'agent'
const AGENT_STATUSES = new Set<FriendlyAgentStatus>([
  'completed',
  'max_iterations',
  'cancelled',
  'error',
])

function toAgentStatus(value: string | undefined): FriendlyAgentStatus | null {
  return value && AGENT_STATUSES.has(value as FriendlyAgentStatus)
    ? (value as FriendlyAgentStatus)
    : null
}

// The Agent tool result is written for the model; the card shows only its final
// message (<result>) and error line. Status and links come from the metadata.
export function parseAgentResult(text: string): { result: string; error: string } {
  const result = /<result>\n?([\s\S]*?)\n?<\/result>/.exec(text)?.[1] ?? ''
  const error = /^error: (.*)$/m.exec(text.split('\n\n')[0] ?? '')?.[1] ?? ''
  return { result: result.trim(), error: error.trim() }
}

function buildAgentView(
  parsedArgs: unknown,
  parsedResult: unknown,
  options: FriendlyToolBuildOptions
): FriendlyAgentView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const meta = options.subagentMeta
  const parsed =
    typeof parsedResult === 'string' ? parseAgentResult(parsedResult) : { result: '', error: '' }
  let status: FriendlyAgentStatus
  if (options.status === 'running') status = 'running'
  else if (options.status === 'error') status = 'error'
  else status = toAgentStatus(meta?.status) ?? 'unknown'
  const session = getStringField(args, ['session_id']).trim()
  return {
    kind: 'agent',
    displayName: session ? '发消息' : '子 Agent',
    description: getStringField(args, ['description']).trim(),
    prompt: getStringField(args, ['prompt']).trim(),
    agentId: getStringField(args, ['agent_id']).trim(),
    fork: args.fork === true,
    continuedSessionId: session,
    backgroundWorkPending: meta?.background_work_pending === true,
    status,
    round: options.progress?.round ?? 0,
    agentName: meta?.agent_name ?? '',
    result: parsed.result,
    error: parsed.error,
  }
}

export function buildFriendlyToolView(
  toolName: string,
  parsedArgs: unknown,
  parsedResult?: unknown,
  options: FriendlyToolBuildOptions = {}
): FriendlyToolView | null {
  const requireComplete =
    (options.status === 'error' && options.errorAvailable === true) ||
    (options.status === 'done' && options.resultAvailable === true)

  if (isTodoWriteTool(toolName)) {
    const view = buildTodoWriteView(parsedArgs)
    return requireComplete && getTodoWritePayload(parsedArgs) === null ? null : view
  }

  if (isCommandTool(toolName)) {
    const view = buildCommandView(parsedArgs, parsedResult)
    return requireComplete && !view.command ? null : view
  }

  if (isStdinTool(toolName)) {
    const view = buildStdinView(parsedArgs, parsedResult)
    return requireComplete && !view.sessionId ? null : view
  }

  if (isReadTool(toolName)) {
    const view = buildReadView(parsedArgs, parsedResult)
    if (requireComplete && !view.filePath) return null
    // A failed read has no content but is complete: it shows as the file plus its error.
    const settled = view.content || view.unchanged || getToolResultError(parsedResult)
    if (requireComplete && options.status === 'done' && !settled) return null
    return view
  }

  if (isWriteTool(toolName)) {
    const view = buildWriteView(parsedArgs, parsedResult)
    if (requireComplete && (!view.filePath || !view.hasContent)) return null
    return view
  }

  if (isEditTool(toolName)) {
    const view = buildEditView(parsedArgs, parsedResult)
    if (requireComplete && (!view.filePath || view.editCount === 0)) return null
    return view
  }

  if (isGrepTool(toolName)) {
    const view = buildGrepView(parsedArgs, parsedResult)
    if (requireComplete && !view.pattern) return null
    if (requireComplete && options.status === 'done' && !isPlainObject(parsedResult)) return null
    return view
  }

  if (isGlobTool(toolName)) {
    const view = buildGlobView(parsedArgs, parsedResult)
    if (requireComplete && !view.pattern) return null
    if (
      requireComplete &&
      options.status === 'done' &&
      view.files.length === 0 &&
      !view.noMatches
    ) {
      return null
    }
    return view
  }

  if (isListTool(toolName)) {
    const view = buildListView(parsedArgs, parsedResult)
    if (requireComplete && !view.path) return null
    if (
      requireComplete &&
      options.status === 'done' &&
      view.entries.length === 0 &&
      !view.noEntries
    ) {
      return null
    }
    return view
  }

  if (isWebFetchTool(toolName)) {
    const view = buildWebFetchView(parsedArgs, parsedResult, options.webFetchMeta)
    if (requireComplete && !view.url) return null
    if (requireComplete && options.status === 'done' && !view.content && !view.noContent) {
      return null
    }
    return view
  }

  if (isAskUserTool(toolName)) {
    const view = buildAskUserView(parsedArgs)
    return requireComplete && view.questions.length === 0 ? null : view
  }

  const cloudDirection = getCloudSyncDirection(toolName)
  if (cloudDirection) {
    const view = buildCloudSyncView(cloudDirection, parsedArgs, parsedResult, options.progress)
    if (requireComplete && cloudDirection === 'push' && !view.source) return null
    if (requireComplete && options.status === 'done' && !view.hasResult) return null
    return view
  }

  const normalizedName = normalizeToolName(toolName)
  // A done call whose result is neither its contract nor {error} falls back to raw.
  const settled = requireComplete && options.status === 'done' && !getToolResultError(parsedResult)

  if (normalizedName === ENVIRONMENT_TOOL_NAME) {
    const view = buildEnvironmentView(parsedArgs, parsedResult)
    return settled && !view.info ? null : view
  }

  if (normalizedName === ENVIRONMENT_LIST_TOOL_NAME) {
    const view = buildEnvironmentListView(parsedArgs, parsedResult)
    return settled && !view.hasResult ? null : view
  }

  if (normalizedName === CLOUD_TREE_TOOL_NAME) {
    const view = buildCloudTreeView(parsedArgs, parsedResult)
    return settled && view.entries.length === 0 && !view.noEntries ? null : view
  }

  const cloudObjectAction = CLOUD_OBJECT_ACTIONS.get(normalizedName)
  if (cloudObjectAction) {
    const view = buildCloudObjectView(cloudObjectAction, parsedArgs, parsedResult)
    return settled && !view.hasResult ? null : view
  }

  if (normalizedName === SKILL_TOOL_NAME) {
    const view = buildSkillView(parsedArgs, parsedResult)
    return settled && !view.hasResult ? null : view
  }

  if (normalizedName === TASK_STOP_TOOL_NAME) {
    const session = buildSessionStopView(parsedArgs, parsedResult)
    if (session) return session
    const view = buildTaskStopView(parsedArgs, parsedResult)
    return settled && !view.status ? null : view
  }

  if (normalizeToolName(toolName) === AGENT_TOOL_NAME) {
    const view = buildAgentView(parsedArgs, parsedResult, options)
    if (requireComplete && !view.prompt) return null
    return view
  }

  if (isWebSearchTool(toolName)) {
    const view = buildWebSearchView(parsedArgs, parsedResult)
    if (requireComplete && !view.query) return null
    if (
      requireComplete &&
      options.status === 'done' &&
      view.results.length === 0 &&
      !view.noResults
    ) {
      return null
    }
    return view
  }

  return buildSessionToolView(toolName, parsedArgs, parsedResult)
}
