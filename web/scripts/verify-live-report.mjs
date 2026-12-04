import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'

const EXPECTED_CASES = [
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'streams a reply end-to-end and persists history to server',
    prompt: 'Live smoke prompt alpha',
  },
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'stops a live stream mid-flight and preserves terminal state across reload',
    prompt: 'Live stop prompt beta',
  },
  {
    project: 'chromium',
    file: 'chat-smoke.live.ts',
    title: 'reconnects to an active stream after browser disconnect without duplicating messages',
    prompt: 'Live reconnect prompt gamma',
  },
  {
    project: 'chromium',
    file: 'agent-overrides.live.ts',
    title:
      'heals poisoned preset cache, sends live updated persona hash, and rejects stale concurrent PATCH with 409',
    prompt: 'Live override regression prompt',
  },
]

function normalizeFile(filePath) {
  return String(filePath ?? '').replaceAll('\\', '/')
}

function collectSpecs(suites, inheritedFile = '', out = []) {
  if (!Array.isArray(suites)) return out
  for (const suite of suites) {
    const suiteFile = normalizeFile(suite?.file || inheritedFile)
    if (Array.isArray(suite?.specs)) {
      for (const spec of suite.specs) {
        out.push({
          file: normalizeFile(spec?.file || suiteFile),
          title: String(spec?.title ?? ''),
          ok: Boolean(spec?.ok),
          tests: Array.isArray(spec?.tests) ? spec.tests : [],
        })
      }
    }
    collectSpecs(suite?.suites, suiteFile, out)
  }
  return out
}

function fail(message) {
  console.error(`Live fail-closed check failed: ${message}`)
  process.exit(1)
}

const reportPath = path.resolve(process.argv[2] ?? 'playwright-report/live/results.json')
const summaryPath = path.resolve(process.argv[3] ?? 'playwright-report/live/summary.json')

if (!existsSync(reportPath)) {
  fail(`missing Playwright JSON report at ${reportPath}`)
}
if (!existsSync(summaryPath)) {
  fail(`missing live summary report at ${summaryPath}`)
}

const report = JSON.parse(readFileSync(reportPath, 'utf8'))
const summary = JSON.parse(readFileSync(summaryPath, 'utf8'))

const stats = report.stats ?? {}
const expected = Number(stats.expected ?? 0)
const unexpected = Number(stats.unexpected ?? 0)
const skipped = Number(stats.skipped ?? 0)
const flaky = Number(stats.flaky ?? 0)

console.log('Live suite stats:', { expected, unexpected, skipped, flaky })

if (expected < EXPECTED_CASES.length || unexpected > 0 || skipped > 0 || flaky > 0) {
  fail(
    `expected >= ${EXPECTED_CASES.length} passing tests with 0 skipped/unexpected/flaky (got ${JSON.stringify(
      {
        expected,
        unexpected,
        skipped,
        flaky,
      }
    )})`
  )
}

const projects = Array.isArray(report.config?.projects) ? report.config.projects : []
for (const proj of projects) {
  if (Number(proj?.retries ?? 0) !== 0) {
    fail(
      `project ${String(proj?.name ?? '')} configured non-zero retries (${String(proj.retries)})`
    )
  }
}

const allSpecs = collectSpecs(report.suites)
if (allSpecs.length === 0) {
  fail('Playwright JSON report contains no specs in report.suites')
}

// Verify every executed test across all specs ran with 0 retries and passed.
const executedByKey = new Map()
for (const spec of allSpecs) {
  if (!spec.ok) {
    fail(`spec "${spec.title}" (${spec.file}) reported ok=false`)
  }
  for (const testEntry of spec.tests) {
    const projectName = String(testEntry?.projectName ?? '')
    const results = Array.isArray(testEntry?.results) ? testEntry.results : []
    if (testEntry?.status !== 'expected') {
      fail(
        `test "${spec.title}" [${projectName}] status=${String(testEntry?.status)} (expected "expected")`
      )
    }
    if (results.length !== 1) {
      fail(
        `test "${spec.title}" [${projectName}] executed ${results.length} times (expected exactly 1 attempt with 0 retries)`
      )
    }
    const attempt = results[0]
    if (attempt?.status !== 'passed' || Number(attempt?.retry ?? -1) !== 0) {
      fail(
        `test "${spec.title}" [${projectName}] attempt status=${String(attempt?.status)} retry=${String(attempt?.retry)}`
      )
    }
    const key = `${projectName}::${spec.file}::${spec.title}`
    executedByKey.set(key, (executedByKey.get(key) ?? 0) + 1)
  }
}

const summaryEntries = Array.isArray(summary?.tests) ? summary.tests : []
if (summaryEntries.length === 0) {
  fail('summary.json contains no passed test records')
}

for (const req of EXPECTED_CASES) {
  const key = `${req.project}::${req.file}::${req.title}`
  const reportRuns = executedByKey.get(key) ?? 0
  if (reportRuns < 1) {
    fail(`required live test did not execute in results.json: ${key}`)
  }

  const matchingSummaries = summaryEntries.filter(
    (entry) =>
      entry &&
      entry.project === req.project &&
      normalizeFile(entry.file) === req.file &&
      entry.title === req.title
  )
  if (matchingSummaries.length !== reportRuns) {
    fail(
      `summary.json has ${matchingSummaries.length} record(s) for ${key}, expected ${reportRuns}`
    )
  }

  for (const entry of matchingSummaries) {
    if (entry.status !== 'passed') {
      fail(`summary.json entry for ${key} has status=${String(entry.status)}`)
    }
    if (!(Number(entry.realApiCount) > 0)) {
      fail(`summary.json entry for ${key} recorded realApiCount=${String(entry.realApiCount)}`)
    }
    if (!(Number(entry.upstreamRequestCount) > 0)) {
      fail(
        `summary.json entry for ${key} recorded upstreamRequestCount=${String(entry.upstreamRequestCount)}`
      )
    }
    const prompts = Array.isArray(entry.upstreamPrompts) ? entry.upstreamPrompts : []
    if (!prompts.some((text) => typeof text === 'string' && text.includes(req.prompt))) {
      fail(
        `summary.json entry for ${key} did not record expected prompt "${req.prompt}" in upstreamPrompts=${JSON.stringify(prompts)}`
      )
    }
  }
}

console.log(
  `Live fail-closed verification passed: ${EXPECTED_CASES.length} required scenarios verified with real /api/* and upstream traffic.`
)
