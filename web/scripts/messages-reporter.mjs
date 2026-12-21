// A vitest reporter that writes what the unit tests print to stderr (console.warn and
// console.error, also from Vue and its libraries) into <MESSAGES_DIR>/unit.jsonl, one JSON
// line each. scripts/messages-report.mjs puts it together with the messages of the
// end-to-end tests. Only with MESSAGES_DIR (vite.config.ts); the tests stay as they are.
import { appendFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'

export default class MessagesReporter {
  /** @param {import('vitest/node').Vitest} vitest */
  onInit(vitest) {
    this.vitest = vitest
    this.dir = process.env.MESSAGES_DIR
    if (this.dir) {
      mkdirSync(this.dir, { recursive: true })
    }
  }

  /** @param {import('vitest').UserConsoleLog} log */
  onUserConsoleLog(log) {
    if (!this.dir || log.type !== 'stderr') {
      return
    }
    const task = log.taskId ? this.vitest.state.idMap.get(log.taskId) : undefined
    const where = task?.file?.name ?? task?.name ?? 'unit tests'
    appendFileSync(join(this.dir, 'unit.jsonl'), JSON.stringify({ source: 'unit', where, text: log.content.trim() }) + '\n')
  }
}
