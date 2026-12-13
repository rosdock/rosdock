// The planner of the IP plan (prompt 2.1, D-95): for a service the networks of several
// purposes under one number, the service's number if it has one, otherwise the next free one;
// networks that exist already are left out.
import type { IPPlanPage, PurposeInfo } from './view'

/** A planned network; exists marks one the host already has, subnet "" a range too small for the number. */
export interface Planned {
  purpose: string
  name: string
  subnet: string
  exists: boolean
}

/** The rule of service names in network names. */
export const SERVICE = /^[a-z0-9][a-z0-9_.-]{0,62}$/

function ip4(s: string): number {
  const parts = s.split('.').map(Number)
  if (parts.length !== 4 || parts.some((p) => !Number.isInteger(p) || p < 0 || p > 255)) {
    throw new Error(`not an IPv4 address: ${s}`)
  }
  return (((parts[0] ?? 0) << 24) | ((parts[1] ?? 0) << 16) | ((parts[2] ?? 0) << 8) | (parts[3] ?? 0)) >>> 0
}

function fmt4(n: number): string {
  return [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join('.')
}

/** subnetOf is the /24 with the given number in a purpose range: number × 256 from its start. */
export function subnetOf(cidr: string, number: number): string {
  const [addr = '', bits = '32'] = cidr.split('/')
  const size = 2 ** (32 - Number(bits))
  const off = number * 256
  if (number < 1 || off + 256 > size) {
    throw new Error(`number ${number} is outside ${cidr}`)
  }
  return `${fmt4(ip4(addr) + off)}/24`
}

/** numberFor is the number of a service: the lowest it has, otherwise the next free one (0: none left). */
export function numberFor(page: Pick<IPPlanPage, 'service_numbers' | 'next_number'>, service: string): number {
  return page.service_numbers[service]?.[0] ?? page.next_number
}

/** plan lists the networks of a service for the chosen purposes, in the order of the purposes. */
export function plan(page: Pick<IPPlanPage, 'purposes' | 'service_numbers' | 'next_number' | 'networks'>, service: string, chosen: string[]): Planned[] {
  const nr = numberFor(page, service)
  if (!SERVICE.test(service) || nr < 1) {
    return []
  }
  const have = new Set(page.networks)
  return page.purposes
    .filter((p: PurposeInfo) => chosen.includes(p.name))
    .map((p) => {
      const name = p.pattern.replace('{service}', service)
      let subnet = ''
      try {
        subnet = subnetOf(p.cidr, nr)
      } catch {
        // the range of this purpose is smaller than the number
      }
      return { purpose: p.name, name, subnet, exists: have.has(name) }
    })
}

/** composeSnippet writes the new networks as the networks part of a Compose file. */
export function composeSnippet(list: Planned[]): string {
  const lines = ['networks:']
  for (const n of list.filter((x) => !x.exists && x.subnet)) {
    lines.push(`  ${n.name}:`, `    name: ${n.name}`, '    ipam:', '      config:', `        - subnet: ${n.subnet}`)
  }
  return lines.length > 1 ? `${lines.join('\n')}\n` : ''
}
