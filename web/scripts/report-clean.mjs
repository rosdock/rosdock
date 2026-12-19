// Fails when a report of html-validate or stylelint (their JSON formats) holds a finding: the
// last step of the CI job web (prompt 10), after every check wrote into the reports. A missing
// report fails too.
import { existsSync, readFileSync } from 'node:fs'

const files = process.argv.slice(2)
if (!files.length) {
  console.error('report-clean: name the reports to check')
  process.exit(2)
}
let found = 0
for (const file of files) {
  if (!existsSync(file)) {
    console.error(`report-clean: ${file} is missing`)
    found++
    continue
  }
  for (const r of JSON.parse(readFileSync(file, 'utf8'))) {
    // stylelint keeps broken CSS and wrong options of a rule apart from its warnings.
    for (const m of [...(r.messages ?? []), ...(r.warnings ?? []), ...(r.parseErrors ?? []), ...(r.invalidOptionWarnings ?? [])]) {
      console.error(`report-clean: ${r.filePath ?? r.source}: ${m.ruleId ?? m.rule ?? 'error'}: ${m.message ?? m.text}${m.selector ? ` · ${m.selector}` : ''}`)
      found++
    }
  }
}
if (found) {
  console.error(`report-clean: ${found} finding(s); they are also in the comment "CI-Befunde" of the pull request`)
  process.exit(1)
}
console.log('report-clean: no findings')
