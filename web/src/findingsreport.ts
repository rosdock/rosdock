// The export of the findings (D-146): a report in Markdown to read and to pass on, and a table
// in CSV for a spreadsheet. Both are made here from the data set of the export (exporting.ts),
// which the server anonymises when asked, and hold for every finding what it means and what to
// do, as on the page. Names come from containers and labels, so nothing of them may act as
// Markdown or as a formula.
import type { ExportData, ExportFinding } from './exporting'
import { findingText, rank, type Finding } from './findings'

export interface ReportFilter {
  level?: string
  code?: string
  /** Also the findings hidden on purpose. */
  hidden: boolean
}

interface Texts {
  t: (key: string, values?: Record<string, unknown>) => string
  te: (key: string) => boolean
}

/** Parameters that are free texts and missing when anonymised; the texts still name them. */
const dropped = { pattern: '…', reason: '', ignore_reason_missing: '' }

/** reportFindings are the findings of the report by host, errors first, the hidden ones last,
 *  those of the settings of all hosts at the end. */
export function reportFindings(data: ExportData, f: ReportFilter): Finding[] {
  const of = (list: ExportFinding[], agent: string, site?: string): Finding[] =>
    list
      .filter((x) => (!f.level || x.level === f.level) && (!f.code || x.code === f.code) && (f.hidden || !x.hidden))
      .map((x) => ({
        ...x,
        agent,
        site,
        params: { ...dropped, ...x.params },
        first_seen: x.first_seen ?? '',
        last_seen: x.last_seen ?? '',
        hidden: x.hidden && { by: x.hidden.by, reason: x.hidden.reason ?? '' },
      }))
      .sort((a, b) => Number(Boolean(a.hidden)) - Number(Boolean(b.hidden)) || rank(a.level) - rank(b.level) || (a.code < b.code ? -1 : a.code > b.code ? 1 : 0))
  return [...data.hosts.flatMap((h) => of(h.findings, h.name, h.site)), ...of(data.findings ?? [], '')]
}

const day = (iso: string) => iso.slice(0, 10)

/** The text of a finding with the notes the page shows below it. */
function describe(f: Finding, { t, te }: Texts): string {
  return [
    findingText(f, 'text', t, te),
    ...(f.params.suggest ? [t('findings.suggest', { suggest: f.params.suggest })] : []),
    ...(f.params.ignore_reason_missing === 'true' ? [t('findings.labelWithoutReason')] : []),
  ].filter(Boolean).join(' ')
}

const hiddenText = (f: Finding, t: Texts['t']) => (f.hidden ? `${t(`findings.hiddenBy.${f.hidden.by}`)} ${f.hidden.reason || '–'}` : '')

/**
 * mdText makes a text safe inside Markdown: no link, picture, HTML, code or emphasis, one line. An
 * underscore between letters is no emphasis and stays readable. Many programs also make links of
 * plain addresses (http://…, www.…, name@host) and notify an @name: the backslash stops most of
 * them. Where it does not, the link still shows the address it leads to.
 */
export function mdText(s: string): string {
  return s
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/&/g, '&amp;')
    .replace(/[\\`*[\]<>|~@]/g, '\\$&')
    .replace(/:\/\//g, '\\://')
    .replace(/\bwww\./gi, (w) => `${w.slice(0, 3)}\\.`)
    .replace(/(?<![\p{L}\p{N}])_|_(?![\p{L}\p{N}])/gu, '\\_')
}

/** markdown is the report: by host, then by kind of finding, each with its objects and what to do. */
export function markdown(data: ExportData, filter: ReportFilter, head: string[], texts: Texts): string {
  const { t, te } = texts
  const list = reportFindings(data, filter)
  const count = (level: string) => list.filter((f) => f.level === level && !f.hidden).length
  const hidden = list.filter((f) => f.hidden).length
  const out = [
    `# ${t('findings.title')}`,
    ...head.map(mdText),
    list.length
      ? [
          t('findings.count.errors', { count: count('error') }),
          t('findings.count.warnings', { count: count('warning') }),
          t('findings.count.infos', { count: count('info') }),
          ...(hidden ? [t('findings.count.hidden', { count: hidden })] : []),
        ].join(' · ')
      : t('findings.none'),
  ]
  for (const agent of new Set(list.map((f) => f.agent))) {
    const mine = list.filter((f) => f.agent === agent)
    const site = mine[0]?.site
    out.push(`## ${mdText(agent || t('findings.settings'))}${site ? ` (${t('findings.site')} ${mdText(site)})` : ''}`)
    const kind = (f: Finding) => `${f.hidden ? 1 : 0}/${f.level}/${f.code}`
    for (const k of new Set(mine.map(kind))) {
      const same = mine.filter((f) => kind(f) === k)
      const first = same[0] as Finding
      const name = `${t(`findings.levels.${first.level}`)}: ${findingText(first, 'title', t, te)}`
      out.push(`### ${mdText(first.hidden ? t('findings.export.hiddenHead', { title: name }) : name)}`, `\`${first.code}\``)
      const fixes = new Set(same.map((f) => findingText(f, 'fix', t, te)))
      const fixOf = (f: Finding) => {
        const fix = findingText(f, 'fix', t, te)
        return fix ? `**${t('findings.fix')}** ${mdText(fix)}` : ''
      }
      out.push(
        same
          .map((f) => {
            const lines = [
              `- **${mdText(t(`findings.kinds.${f.kind}`, { name: f.object }))}**${f.first_seen ? ` (${t('findings.since')} ${day(f.first_seen)})` : ''}: ${mdText(describe(f, texts))}`,
              ...(fixes.size > 1 ? [fixOf(f)] : []),
              mdText(hiddenText(f, t)),
            ]
            return lines.filter(Boolean).join('\n\n  ')
          })
          .join('\n'),
      )
      if (fixes.size === 1 && fixOf(first)) {
        out.push(fixOf(first))
      }
    }
  }
  return `${out.join('\n\n')}\n`
}

/**
 * csvCell quotes a cell. A text that a spreadsheet would run as a formula gets an apostrophe in
 * front, as the names come from others.
 */
export function csvCell(s: string): string {
  const safe = /^[=+\-@\t\r\n]/.test(s) ? `'${s}` : s
  return `"${safe.replace(/"/g, '""')}"`
}

/** csvSeparator: where the comma is the decimal sign, a spreadsheet expects a semicolon. */
export const csvSeparator = (locale: string) => (new Intl.NumberFormat(locale).format(1.5).includes(',') ? ';' : ',')

/** csv is the table, one finding per line, with a byte order mark so that Excel reads the umlauts. */
export function csv(data: ExportData, filter: ReportFilter, locale: string, texts: Texts): string {
  const { t, te } = texts
  const rows = [
    ['findings.level', 'findings.host', 'findings.site', 'findings.export.object', 'findings.export.finding', 'findings.export.meaning',
      'findings.export.fix', 'findings.code', 'findings.export.since', 'findings.export.hidden'].map((k) => t(k)),
    ...reportFindings(data, filter).map((f) => [
      t(`findings.levels.${f.level}`),
      f.agent || t('findings.settings'),
      f.site ?? '',
      t(`findings.kinds.${f.kind}`, { name: f.object }),
      findingText(f, 'title', t, te),
      describe(f, texts),
      findingText(f, 'fix', t, te),
      f.code,
      f.first_seen ? day(f.first_seen) : '',
      hiddenText(f, t),
    ]),
  ]
  const sep = csvSeparator(locale)
  return `\uFEFF${rows.map((r) => r.map(csvCell).join(sep)).join('\r\n')}\r\n`
}
