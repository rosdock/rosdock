import { describe, expect, it } from 'vitest'
import { makeFile, type ExportData, type ExportHost } from './exporting'
import { hostsCSV } from './hostscsv'

const t = (key: string) => key

function host(name: string, over: Partial<ExportHost> = {}): ExportHost {
  return {
    name,
    internet: { inbound: 'none', outbound: 'direct', inbound_set: false, cloud: false },
    networks: [],
    containers: [],
    volumes: [],
    images: [],
    proxies: [],
    routes: [],
    findings: [],
    ...over,
  }
}

const c = (name: string, state: string) => ({ name, image: 'alpine:3', state, networks: [], ports: [], outbound: { mode: 'none' }, reach: { exposure: 'none' }, labels: {}, mounts: [] })

function data(hosts: ExportHost[]): ExportData {
  return {
    format: 'rosdock-export/2',
    anonymized: false,
    stack_names: true,
    instance: 'srv',
    created: '2026-12-19T17:40:00Z',
    scope: 'all',
    graph: { collapse_networks_at: 10, lines_max_members: 0 },
    purposes: [],
    hosts,
  }
}

const own = host('nas.example.org', {
  site: 'keller',
  collected: '2026-12-19T17:39:59Z',
  reach: 'connected',
  own: true,
  machine: { name: 'pve', kind: 'lxc', vmid: 101 },
  updates: { update: 2, newer: 1 },
  containers: [c('web', 'running'), c('db', 'running'), c('old', 'exited')] as ExportHost['containers'],
  routes: [
    { proxy: 'traefik', hosts: ['a.example.org'], paths: [], state: 'open', exposure: 'internet' },
    { proxy: 'traefik', hosts: ['b.example.org'], paths: [], state: 'protected', exposure: 'internet' },
  ],
  findings: [
    { code: 'a', level: 'error', kind: 'container', object: 'web', params: {} },
    { code: 'b', level: 'warning', kind: 'container', object: 'db', params: {} },
    { code: 'c', level: 'warning', kind: 'container', object: 'db', params: {}, hidden: { by: 'label' } },
  ],
})

describe('the table of the hosts', () => {
  it('has a line per host with what the host list shows, the hidden findings left out', () => {
    const lines = hostsCSV(data([own, host('=pi.example.org', { reach: 'unreachable', muted: true })]), 'en', t).split('\r\n')
    expect(lines[0]).toBe(
      '\uFEFF' +
        ['host', 'state', 'kind', 'site', 'machine', 'how', 'vmid', 'running', 'containers', 'open', 'errors', 'warnings', 'updates', 'newer', 'collected']
          .map((k) => `"export.hosts.columns.${k}"`)
          .join(','),
    )
    expect(lines[1]).toBe(
      ['nas.example.org', 'agents.state.connected', 'host.own', 'keller', 'pve', 'machines.kind.lxc', '101', '2', '3', '1', '1', '1', '2', '1', '2026-12-19 17:39:59']
        .map((v) => `"${v}"`)
        .join(','),
    )
    // Without data no numbers, a muted host that cannot be reached shows as muted, and a name
    // that a spreadsheet would run as a formula gets an apostrophe.
    expect(lines[2]).toBe(["'=pi.example.org", 'agents.state.muted', 'export.hosts.agent', '', '', '', '', '', '', '', '', '', '', '', ''].map((v) => `"${v}"`).join(','))
    expect(lines[3]).toBe('')
  })

  it('takes a semicolon where the comma is the decimal sign', () => {
    expect(hostsCSV(data([own]), 'de', t).split('\r\n')[1]).toContain('";"')
  })

  it('is a file of its own in the export', async () => {
    const d = data([own])
    const f = await makeFile(d, { scope: 'all', hosts: [], format: 'hosts_csv', anonymized: false, stack_names: true }, {
      svg: () => ({ svg: '', width: 0, height: 0 }),
      png: () => Promise.resolve(new Uint8Array()),
      table: (x) => hostsCSV(x, 'en', t),
    })
    expect(f.name).toBe('srv-hosts-2026-12-19.csv')
    expect(f.blob.type).toBe('text/csv;charset=utf-8')
    expect(await f.blob.text()).toContain('nas.example.org')
  })
})
