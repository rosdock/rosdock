import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { ExportData, ExportFinding, ExportHost } from './exporting'
import { csv, csvCell, csvSeparator, markdown, mdText, reportFindings } from './findingsreport'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'

// D-146: the findings as a report and as a table, with the real texts of both languages.

const i18n = (locale: 'de' | 'en') => {
  const g = createI18n({ legacy: false, locale, messages: { de, en }, messageCompiler, missingWarn: false, fallbackWarn: false } as never).global as unknown as {
    t: (k: string, v?: Record<string, unknown>) => string
    te: (k: string) => boolean
  }
  return { t: (k: string, v?: Record<string, unknown>) => g.t(k, v ?? {}), te: (k: string) => g.te(k) }
}

const f = (x: Partial<ExportFinding>): ExportFinding => ({
  code: 'container.privileged', level: 'warning', kind: 'container', object: 'web-1', params: {}, first_seen: '2026-12-15T10:00:00Z', ...x,
})
const host = (name: string, findings: ExportFinding[], site?: string) => ({ name, site, findings }) as unknown as ExportHost
const data = (hosts: ExportHost[], settings?: ExportFinding[]) => ({ anonymized: false, hosts, findings: settings }) as unknown as ExportData

const sample = data(
  [
    host('nas', [
      f({ object: 'web-1' }),
      f({ object: 'old-1', hidden: { by: 'label', reason: 'needs it' } }),
      f({ object: 'web-2' }),
      f({ code: 'network.forbidden', level: 'error', kind: 'network', object: 'shop_web', params: { subnet: '10.0.0.0/24', forbidden: '10.0.0.0/8', suggest: '172.30.4.0/24' } }),
    ], 'office'),
    host('empty', []),
  ],
  [f({ code: 'machine.duplicate', level: 'error', kind: 'machine', object: 'pve1', params: { machine: 'pve1', first: 'machines', second: 'sites.office.machines' } })],
)

describe('the findings of the report', () => {
  it('sorts errors first, the settings last, and leaves hidden ones out unless asked', () => {
    expect(reportFindings(sample, { hidden: false }).map((x) => `${x.agent}/${x.object}`)).toEqual(['nas/shop_web', 'nas/web-1', 'nas/web-2', '/pve1'])
    expect(reportFindings(sample, { hidden: true }).map((x) => x.object)).toEqual(['shop_web', 'web-1', 'web-2', 'old-1', 'pve1'])
  })

  it('keeps to the filters of the page', () => {
    expect(reportFindings(sample, { hidden: true, level: 'error' }).map((x) => x.object)).toEqual(['shop_web', 'pve1'])
    expect(reportFindings(sample, { hidden: false, code: 'container.privileged' }).map((x) => x.object)).toEqual(['web-1', 'web-2'])
  })
})

describe('markdown', () => {
  it.each(['de', 'en'] as const)('says per finding what it means and what to do (%s)', (l) => {
    const x = i18n(l)
    const s = markdown(sample, { hidden: true }, ['Made by rosdock'], x)
    expect(s.startsWith(`# ${x.t('findings.title')}\n\nMade by rosdock\n\n${x.t('findings.count.errors', { count: 2 })}`)).toBe(true)
    expect(s).toContain(`## nas (${x.t('findings.site')} office)`)
    expect(s).not.toContain('## empty')
    expect(s).toContain(`## ${x.t('findings.settings')}`)
    expect(s).toContain(`### ${x.t('findings.levels.error')}: ${x.t('findings.codes.network.forbidden.title')}\n\n\`network.forbidden\``)
    expect(s).toContain(x.t('findings.suggest', { suggest: '172.30.4.0/24' }))
    expect(s).toContain('needs it')
    expect(s).not.toMatch(/findings\.|\{\w+\}|undefined/)
  })

  it('names one kind once, with its objects and one advice', () => {
    const x = i18n('en')
    const s = markdown(sample, { hidden: false }, [], x)
    const title = x.t('findings.codes.container.privileged.title')
    expect(s.split(title)).toHaveLength(2)
    expect(s.split(mdText(x.t('findings.codes.container.privileged.fix')))).toHaveLength(2)
    expect(s).toContain('- **Container web-1** (since 2026-12-15): ')
    expect(s).toContain('- **Container web-2** (since 2026-12-15): ')
  })

  it('says so when there is nothing', () => {
    const x = i18n('en')
    expect(markdown(data([host('nas', [])]), { hidden: false }, [], x)).toBe('# Findings\n\nNo findings\n')
  })

  it('has no gaps when the free texts are missing', () => {
    const x = i18n('en')
    const s = markdown(data([host('host-1', [f({ code: 'hub.pattern', kind: 'network', object: 'network-1', params: { purpose: 'web' }, first_seen: undefined })])]), { hidden: false }, [], x)
    expect(s).toContain('…')
    expect(s).not.toContain('since')
  })

  it('lets nothing of a name act as Markdown', () => {
    expect(mdText('[x](http://evil) ![i](y) <img src=x> `c` **b** a|b')).toBe('\\[x\\](http\\://evil) !\\[i\\](y) \\<img src=x\\> \\`c\\` \\*\\*b\\*\\* a\\|b')
    expect(mdText('https://a.example www.b.example me@c.example app.example.org:80')).toBe('https\\://a.example www\\.b.example me\\@c.example app.example.org:80')
    expect(mdText('shop_web _em_ a\n# b &lt;')).toBe('shop_web \\_em\\_ a # b &amp;lt;')
    const s = markdown(data([host('nas', [f({ object: 'x\n\n# big <script>' })])]), { hidden: false }, [], i18n('en'))
    expect(s).not.toMatch(/^# big/m)
    expect(s).not.toContain('<script>')
  })
})

describe('csv', () => {
  it('has a line per finding with text and advice', () => {
    const x = i18n('de')
    const s = csv(sample, { hidden: true }, 'de', x)
    expect(s.startsWith('\uFEFF"Stufe";"Host";"Standort";')).toBe(true)
    const lines = s.trimEnd().split('\r\n')
    expect(lines).toHaveLength(6)
    expect(lines[1]).toContain('"network.forbidden";"2026-12-15"')
    expect(lines[4]).toContain('needs it')
    expect(lines[5]).toContain(`"${x.t('findings.settings')}"`)
  })

  it('separates as the spreadsheet of the language expects', () => {
    expect(csvSeparator('de')).toBe(';')
    expect(csvSeparator('en')).toBe(',')
  })

  it('never starts a formula and quotes quotes', () => {
    expect(csvCell('=HYPERLINK("http://evil")')).toBe('"\'=HYPERLINK(""http://evil"")"')
    for (const s of ['+1', '-1', '@x', '\tx']) {
      expect(csvCell(s)).toBe(`"'${s}"`)
    }
    expect(csvCell('web-1')).toBe('"web-1"')
  })
})
