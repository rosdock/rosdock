// Starts the rosdock-server of E2E_SERVER_BIN for playwright.config.ts and passes its output
// on. With MESSAGES_DIR it also writes each warning and error of its log into
// <MESSAGES_DIR>/server.jsonl, one JSON line each, for scripts/messages-report.mjs: a test
// can pass while the server logs an error, and nobody reads the log of a green run.
import { spawn } from 'node:child_process'
import { appendFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { createInterface } from 'node:readline'

const dir = process.env.MESSAGES_DIR
if (dir) {
  mkdirSync(dir, { recursive: true })
}
const where = `server on port ${process.env.ROSDOCK_HTTP_PORT}`
const child = spawn(process.env.E2E_SERVER_BIN, [], { stdio: ['ignore', 'pipe', 'pipe'] })

for (const [from, to] of [
  [child.stdout, process.stdout],
  [child.stderr, process.stderr],
]) {
  createInterface({ input: from }).on('line', (line) => {
    to.write(`${line}\n`)
    if (!dir) {
      return
    }
    let entry
    try {
      entry = JSON.parse(line) // ROSDOCK_LOG_FORMAT=json (playwright.config.ts)
    } catch {
      entry = undefined
    }
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) {
      entry = { level: 'error', msg: line } // not from the log: a crash, for example
    }
    const level = String(entry.level).toLowerCase()
    if (level === 'warn' || level === 'error') {
      const { msg, ...rest } = entry
      const extra = Object.entries(rest)
        .filter(([k]) => k !== 'time' && k !== 'level')
        .map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`)
      appendFileSync(join(dir, 'server.jsonl'), JSON.stringify({ source: 'server', where, msg: String(msg), text: [msg, ...extra].join(' '), level }) + '\n')
    }
  })
}

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(signal))
}
child.on('error', (err) => {
  console.error(`server-log: cannot start ${process.env.E2E_SERVER_BIN}: ${err.message}`)
  process.exit(1)
})
// 'close' comes after the last line of the output, also of a crash.
child.on('close', (code, signal) => process.exit(code ?? (signal ? 1 : 0)))
