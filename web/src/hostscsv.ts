// The table of the hosts: one line per host with what the host list shows, made here from
// the data set of the export (exporting.ts), so that anonymising, the audit entry and the limits
// are those of the other exports (D-140). The cells are quoted as in the table of the findings
// (D-146): no cell can start a formula, and the separator follows the language.
import type { ExportData, ExportHost } from './exporting'
import { csvCell, csvSeparator } from './findingsreport'

type T = (key: string, values?: Record<string, unknown>) => string

/** The time of the data in UTC, such as 2026-12-19 17:40:00: a spreadsheet reads it as a time. */
const utc = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 19)}`

function state(h: ExportHost, t: T): string {
  if (!h.reach) {
    return ''
  }
  return h.muted && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
}

function row(h: ExportHost, t: T): string[] {
  const m = h.machine
  const data = Boolean(h.collected)
  const count = (n: number) => (data ? String(n) : '')
  const findings = h.findings.filter((f) => !f.hidden)
  return [
    h.name,
    state(h, t),
    h.own ? t('host.own') : t('export.hosts.agent'),
    h.site ?? '',
    m?.name ?? '',
    m?.kind ? t(`machines.kind.${m.kind}`) : '',
    m?.vmid ? String(m.vmid) : '',
    count(h.containers.filter((c) => c.state === 'running').length),
    count(h.containers.length),
    count(h.routes.filter((r) => r.state === 'open').length),
    count(findings.filter((f) => f.level === 'error').length),
    count(findings.filter((f) => f.level === 'warning').length),
    h.updates ? String(h.updates.update) : '',
    h.updates ? String(h.updates.newer) : '',
    h.collected ? utc(h.collected) : '',
  ]
}

/** hostsCSV is the table, with a byte order mark so that Excel reads the umlauts. */
export function hostsCSV(data: ExportData, locale: string, t: T): string {
  const head = ['host', 'state', 'kind', 'site', 'machine', 'how', 'vmid', 'running', 'containers', 'open', 'errors', 'warnings', 'updates', 'newer', 'collected'].map(
    (k) => t(`export.hosts.columns.${k}`),
  )
  const sep = csvSeparator(locale)
  const rows = [head, ...data.hosts.map((h) => row(h, t))]
  return `\uFEFF${rows.map((r) => r.map(csvCell).join(sep)).join('\r\n')}\r\n`
}
