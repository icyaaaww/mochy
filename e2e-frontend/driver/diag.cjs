// What a failed flow leaves next to driver.json: diag-<flow>.json (the
// failing step, the page's request timeline, each page's state, what the
// upstream was asked) and, per server-side log, the lines written while the
// flow ran (log-<flow>-<name>.log). The proxy's access log is the admission
// log: it shows whether, when and on which instance a POST /api/v1/chat
// arrived. E2E_LOGS is a JSON object {name: file} the launcher sets.
'use strict'

const fs = require('node:fs')

// markLogs notes where each log ends as the flow starts.
function markLogs() {
  const files = JSON.parse(process.env.E2E_LOGS || '{}')
  return Object.entries(files).map(([name, file]) => ({ name, file, from: fs.statSync(file).size }))
}

function readFrom(file, from) {
  const fd = fs.openSync(file, 'r')
  try {
    const buf = Buffer.alloc(fs.fstatSync(fd).size - from)
    fs.readSync(fd, buf, 0, buf.length, from)
    return buf.toString()
  } finally {
    fs.closeSync(fd)
  }
}

// writeDiag writes the diag file and the log slices into dir and returns
// the diag file's path.
function writeDiag(dir, flow, diag, marks) {
  diag.logs = marks.map((m) => {
    const name = `log-${flow}-${m.name}.log`
    const text = readFrom(m.file, m.from)
    fs.writeFileSync(`${dir}/${name}`, text)
    return { name: m.name, file: name, bytes: text.length }
  })
  const path = `${dir}/diag-${flow}.json`
  fs.writeFileSync(path, JSON.stringify(diag, null, 2))
  return path
}

module.exports = { markLogs, writeDiag }
