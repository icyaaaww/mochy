// Browser driver: runs every flow in headless Chromium against E2E_BASE,
// each in a fresh context so no service worker or storage carries over,
// and writes the per-flow result to E2E_OUT (report.Run in report/).
'use strict'

const fs = require('node:fs')
const { chromium } = require('@playwright/test')
const { CAPTURE, BASE, Recorder, BASELINE_ERRORS, control, lanes } = require('./harness.cjs')
const { markLogs, writeDiag } = require('./diag.cjs')
const ui = require('./ui.cjs')

const FLOWS = require('./flows.cjs')

const FLOW_TIMEOUT = 90000

async function runFlow(browser, flow) {
  const rec = new Recorder([...BASELINE_ERRORS, ...(flow.expectedErrors || [])])
  const marks = markLogs()
  lanes.length = 0
  const result = { name: flow.name, passed: false, steps: [] }
  const context = await browser.newContext({ baseURL: BASE, viewport: { width: 1400, height: 900 }, serviceWorkers: 'block' })
  context.setDefaultTimeout(15000)
  // Work between steps (opening pages, sending a scripted prompt) is
  // reported under the step before it, or "setup" before the first.
  let current = 'setup'
  let route = ''
  let softFail = null // the first failed check: {step, route, error}
  const t = {
    rec,
    context,
    async page() {
      const p = await context.newPage()
      await rec.attach(p)
      return p
    },
    // step runs one named step; route names the "METHOD /path" it exercises
    // so a failure with no failed request still has an owner.
    async step(name, fn, stepRoute = '') {
      current = name
      route = stepRoute
      if (CAPTURE) rec.frames.push({ ms: Date.now() - rec.t0, kind: 'step', url: name, body: '' })
      const started = Date.now()
      const s = { name, ok: false, ms: 0 }
      result.steps.push(s)
      await fn()
      s.ok = true
      s.ms = Date.now() - started
    },
    // check is a step whose failure is recorded and fails the flow at the
    // end, while the flow's later steps still run.
    async check(name, fn, stepRoute = '') {
      try {
        await t.step(name, fn, stepRoute)
      } catch (e) {
        if (!softFail) softFail = { step: name, route: stepRoute, error: String(e && e.message ? e.message : e) }
      }
    },
  }
  let timer
  try {
    await Promise.race([
      flow.run(t),
      new Promise((_, rej) => {
        const limit = flow.timeoutMs || FLOW_TIMEOUT
        timer = setTimeout(() => rej(new Error(`flow timed out after ${limit}ms`)), limit)
      }),
    ])
    if (softFail) {
      result.failed_step = softFail.step
      result.route = softFail.route
      result.error = softFail.error.slice(0, 2000)
    } else {
      result.passed = true
    }
  } catch (e) {
    result.failed_step = current
    result.route = route
    result.error = String(e && e.message ? e.message : e).slice(0, 2000)
  } finally {
    clearTimeout(timer)
  }
  await rec.settle()
  // A flow passes only if everything it saw go wrong was declared.
  const undeclared = rec.undeclared()
  if (result.passed && undeclared.length > 0) {
    result.passed = false
    result.failed_step = 'no undeclared errors'
    result.error = undeclared.slice(0, 10).join('\n')
  }
  if (!result.passed) result.diag = await exportDiag(flow, result, rec, context, marks)
  await context.close().catch(() => {})
  if (rec.frames.length) {
    const lines = rec.frames.sort((a, b) => a.ms - b.ms).map((f) => JSON.stringify(f))
    fs.writeFileSync(`${process.env.E2E_ARTIFACTS}/capture-${flow.name}.jsonl`, lines.join('\n') + '\n')
  }
  return Object.assign(result, {
    requests: rec.requests,
    console: rec.console,
    page_errors: rec.pageErrors,
    rejected_events: rec.rejected,
  })
}

// exportDiag leaves the evidence of a failed flow in the artifacts directory
// (diag.cjs) and returns the diag file's path. Frames are in
// capture-<flow>.jsonl when the run set E2E_CAPTURE=1.
async function exportDiag(flow, result, rec, context, marks) {
  const upstream = []
  for (const lane of lanes) {
    const got = await control.requests(lane)
    upstream.push({ lane, calls: got.length, statuses: got.map((q) => q.status) })
  }
  const pages = []
  for (const p of context.pages()) pages.push(await ui.snapshot(p))
  const diag = {
    flow: flow.name,
    failed_step: result.failed_step,
    error: result.error,
    capture: CAPTURE,
    timeline: rec.timeline,
    pages,
    upstream,
  }
  return writeDiag(process.env.E2E_ARTIFACTS, flow.name, diag, marks)
}

function abort(e) {
  console.error(e)
  process.exit(2)
}

process.on('unhandledRejection', abort)
process.on('uncaughtException', abort)

async function main() {
  const only = (process.env.E2E_ONLY || '').split(',').filter(Boolean)
  const all = FLOWS.forMode(process.env.E2E_MODE)
  const flows = only.length ? all.filter((f) => only.includes(f.name)) : all
  const browser = await chromium.launch({ headless: true })
  const out = { flows: [] }
  try {
    for (const flow of flows) {
      const r = await runFlow(browser, flow)
      out.flows.push(r)
      const why = r.passed ? '' : ` at "${r.failed_step}": ${r.error.split('\n')[0]} (diag ${r.diag})`
      console.log(`  ${r.passed ? 'ok  ' : 'FAIL'} ${flow.name}${why}`)
    }
  } finally {
    await browser.close()
  }
  fs.writeFileSync(process.env.E2E_OUT, JSON.stringify(out, null, 2))
  process.exitCode = out.flows.every((f) => f.passed) ? 0 : 1
}

main().catch(abort)
