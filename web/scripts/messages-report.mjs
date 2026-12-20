// Puts the warnings and errors that the tests printed into one report, for the section
// "Meldungen in den Tests" of the comment "CI-Befunde":
//   node scripts/messages-report.mjs <MESSAGES_DIR> <report.json>
// The folder holds unit.jsonl (scripts/messages-reporter.mjs), server.jsonl
// (e2e/server-log.mjs) and browser.jsonl (e2e/helpers.ts). What scripts/expected-messages.json
// expects, with its reason, is counted but not listed: a message of the source (and of the place
// where, if given) that contains the text of contains. The report is a hint and never fails
// the run: exit 1 only when it cannot be written.
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const MAX = 200 // messages in the report; the rest is counted
const MAX_TEXT = 2000 // characters of one message

const [dir, out] = process.argv.slice(2)
if (!dir || !out) {
  console.error('usage: messages-report.mjs <MESSAGES_DIR> <report.json>')
  process.exit(1)
}
const expected = JSON.parse(readFileSync(new URL('expected-messages.json', import.meta.url), 'utf8'))

const sources = ['unit', 'server', 'browser'].filter((s) => existsSync(join(dir, `${s}.jsonl`)))
const seen = new Map()
const counted = expected.map((e) => ({ ...e, count: 0 }))
let lines = 0
for (const source of sources) {
  for (const line of readFileSync(join(dir, `${source}.jsonl`), 'utf8').split('\n')) {
    if (!line.trim()) {
      continue
    }
    let m
    try {
      m = JSON.parse(line)
    } catch {
      continue
    }
    if (!m || typeof m !== 'object' || Array.isArray(m)) {
      continue
    }
    lines++
    const text = String(m.text ?? '').slice(0, MAX_TEXT)
    // The message itself, without its values (msg of the server log): an error whose value
    // quotes an expected text stays a message of its own.
    const said = String(m.msg ?? text)
    const known = counted.find((e) => e.source === source && (!e.where || e.where === m.where) && said.includes(e.contains))
    if (known) {
      known.count++
      continue
    }
    const key = JSON.stringify([source, m.where, text])
    const had = seen.get(key)
    if (had) {
      had.count++
    } else {
      seen.set(key, { source, where: String(m.where ?? ''), level: String(m.level ?? 'warn'), text, count: 1 })
    }
  }
}
const messages = [...seen.values()]
writeFileSync(
  out,
  JSON.stringify(
    {
      sources,
      lines,
      messages: messages.slice(0, MAX),
      more: Math.max(0, messages.length - MAX),
      expected: counted.filter((e) => e.count > 0).map(({ source, reason, count }) => ({ source, reason, count })),
    },
    null,
    1,
  ),
)
console.log(`${messages.length} message(s) to read, ${lines} line(s) from ${sources.join(', ') || 'no test'}`)
for (const m of messages.slice(0, 50)) {
  console.log(`${m.source} · ${m.where} · ${m.level}${m.count > 1 ? ` · ${m.count}×` : ''}: ${m.text.slice(0, 300)}`)
}
