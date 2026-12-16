import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export const EXPECTED_CASES = [
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'streams a reply end-to-end and persists history to server',
    prompts: ['Live smoke prompt alpha', 'Live image follow-up'],
  },
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'stops a live stream mid-flight and preserves terminal state across reload',
    prompts: ['Live stop prompt beta', 'Live stop prompt beta'],
  },
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'reconnects to an active stream after browser disconnect without duplicating messages',
    prompts: ['Live reconnect prompt gamma'],
  },
  {
    project: 'chromium',
    file: 'agent-overrides.live.ts',
    title:
      'heals poisoned preset cache, sends live updated persona hash, and rejects stale concurrent PATCH with 409',
    prompts: [
      'Live override regression prompt',
      'Live chat after switch',
      'Live plain chat prompt',
    ],
  },
]

function caseKey({ project, file, title }) {
  return JSON.stringify([project, file.replaceAll('\\', '/'), title])
}

function* executions(suites, inheritedFile) {
  for (const suite of suites) {
    const file = suite.file || inheritedFile
    for (const spec of suite.specs ?? []) {
      if (spec.ok !== true || !spec.tests?.length) {
        throw new Error(`Failed or empty spec: ${spec.title}`)
      }
      for (const test of spec.tests) {
        const key = caseKey({
          project: test.projectName,
          file: spec.file || file,
          title: spec.title,
        })
        const [attempt] = test.results
        if (
          test.status !== 'expected' ||
          test.expectedStatus !== 'passed' ||
          test.results.length !== 1 ||
          attempt.status !== 'passed' ||
          attempt.retry !== 0
        ) {
          throw new Error(`Expected exactly one passing attempt without retries: ${key}`)
        }
        yield key
      }
    }
    yield* executions(suite.suites ?? [], file)
  }
}

export function verifyLiveReport(report, summary) {
  const { expected, unexpected, skipped, flaky } = report.stats
  if (
    expected !== EXPECTED_CASES.length ||
    unexpected !== 0 ||
    skipped !== 0 ||
    flaky !== 0 ||
    report.errors.length !== 0
  ) {
    throw new Error(`Unexpected live suite results: ${JSON.stringify(report.stats)}`)
  }
  const projects = report.config.projects
  if (projects.length !== 1 || projects[0].name !== 'chromium' || projects[0].retries !== 0) {
    throw new Error('Expected only Chromium with zero retries')
  }

  const required = new Map(EXPECTED_CASES.map((entry) => [caseKey(entry), entry.prompts]))
  if (required.size !== EXPECTED_CASES.length) throw new Error('Duplicate required scenario')
  const missing = new Set(required.keys())
  for (const key of executions(report.suites)) {
    if (!missing.delete(key)) throw new Error(`Duplicate or unknown execution: ${key}`)
  }
  if (missing.size) throw new Error(`Missing execution: ${[...missing].join(', ')}`)

  for (const entry of summary.tests) {
    const key = caseKey(entry)
    const prompts = required.get(key)
    if (!prompts) throw new Error(`Duplicate or unknown traffic record: ${key}`)
    required.delete(key)
    if (
      entry.status !== 'passed' ||
      !Number.isSafeInteger(entry.realApiCount) ||
      entry.realApiCount <= 0
    ) {
      throw new Error(`Missing passing API traffic: ${key}`)
    }
    if (
      entry.upstreamRequestCount !== prompts.length ||
      !Array.isArray(entry.upstreamPrompts) ||
      entry.upstreamPrompts.length !== prompts.length ||
      prompts.some(
        (prompt, i) =>
          typeof entry.upstreamPrompts[i] !== 'string' || !entry.upstreamPrompts[i].includes(prompt)
      )
    ) {
      throw new Error(`Missing or unexpected upstream traffic: ${key}`)
    }
  }
  if (required.size) throw new Error(`Missing traffic record: ${[...required.keys()].join(', ')}`)
}

if (path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const report = JSON.parse(
    readFileSync(process.argv[2] ?? 'playwright-report/live/results.json', 'utf8')
  )
  const summary = JSON.parse(
    readFileSync(process.argv[3] ?? 'playwright-report/live/summary.json', 'utf8')
  )
  verifyLiveReport(report, summary)
  console.log(
    `Live fail-closed verification passed: ${EXPECTED_CASES.length} required scenarios verified with real /api/* and upstream traffic.`
  )
}
