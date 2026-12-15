// The planner of the IP plan (prompt 2.1, D-95): for a service the networks of several
// purposes under one number, the service's number if it has one, otherwise the next free one;
// a stack network with the next free /24 of the stack range and a random IPv6 ULA /64; the
// Compose blocks to copy and the commands that connect the hubs to the new networks.
import type { IPPlanPage, PurposeInfo } from './view'

/** A planned network; exists marks one the host already has, subnet "" a range too small for the number. */
export interface Planned {
  purpose: string
  name: string
  subnet: string
  exists: boolean
  /** The container of the hub, "" if the purpose names none. */
  hub: string
}

/** The stack network of a new service: the next free /24 of the stack range and an IPv6 ULA /64. */
export interface StackPlan {
  subnet: string
  ula: string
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
      return { purpose: p.name, name, subnet, exists: have.has(name), hub: (p.hub ?? '').replaceAll('{service}', service) }
    })
}

/**
 * randomULA returns a unique local IPv6 /64 (RFC 4193): fd, a random global ID of 40 bits and a
 * random subnet ID of 16 bits.
 */
export function randomULA(b: Uint8Array = crypto.getRandomValues(new Uint8Array(7))): string {
  const hex = (i: number) => (b[i] ?? 0).toString(16).padStart(2, '0')
  return `fd${hex(0)}:${hex(1)}${hex(2)}:${hex(3)}${hex(4)}:${hex(5)}${hex(6)}::/64`
}

/**
 * stackPlan is the stack network of a new service: none when the host has the stack network
 * already or no stack range is set (D-95).
 */
export function stackPlan(page: Pick<IPPlanPage, 'networks' | 'stack'>, service: string, ula: string): StackPlan | null {
  const free = page.stack?.next_free
  if (!free || !SERVICE.test(service) || page.networks.includes(`${service}_default`)) {
    return null
  }
  return { subnet: free, ula }
}

/**
 * traefikNetwork is the network through which Traefik reaches the service: the first planned
 * one whose hub is a Traefik proxy of the host (D-95). Without the label Traefik takes any
 * network the two share.
 */
export function traefikNetwork(list: Planned[], traefik: string[]): Planned | null {
  return list.find((n) => !!n.hub && traefik.includes(n.hub) && (n.exists || !!n.subnet)) ?? null
}

/**
 * composeSnippet writes the Compose blocks for a service: its networks, with the label
 * traefik.docker.network when Traefik is a hub, then the networks part. New hub networks are
 * internal; ones the host has already are external.
 */
export function composeSnippet(service: string, list: Planned[], stack: StackPlan | null, traefikNet = ''): string {
  const nets = list.filter((n) => n.exists || n.subnet)
  if (!SERVICE.test(service) || (nets.length === 0 && !stack)) {
    return ''
  }
  const labels = traefikNet ? ['    labels:', `      traefik.docker.network: ${traefikNet}`] : []
  const lines = ['services:', `  ${service}:`, '    networks:', '      - default', ...nets.map((n) => `      - ${n.name}`), ...labels, '', 'networks:']
  if (stack) {
    lines.push('  default:', '    enable_ipv6: true', '    ipam:', '      config:', `        - subnet: ${stack.subnet}`, `        - subnet: ${stack.ula}`)
  }
  for (const n of nets) {
    if (n.exists) {
      lines.push(`  ${n.name}:`, `    name: ${n.name}`, '    external: true')
    } else {
      lines.push(`  ${n.name}:`, `    name: ${n.name}`, '    internal: true', '    ipam:', '      config:', `        - subnet: ${n.subnet}`)
    }
  }
  return `${lines.join('\n')}\n`
}

/**
 * connectCommands connects the hub of each purpose to its new network, after the stack started.
 * alias names the reverse proxy in the network alias.network (D-124).
 */
export function connectCommands(list: Planned[], alias?: { network: string; name: string }): string {
  return list
    .filter((n) => !n.exists && n.subnet && n.hub)
    .map((n) => `docker network connect ${alias?.network === n.name ? `--alias ${alias.name} ` : ''}${n.name} ${n.hub}\n`)
    .join('')
}

/** The rule of a host name as an alias: letters, digits and hyphens, parts separated by dots. */
export const ALIAS = /^(?=.{1,253}$)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/

/**
 * proxyNetwork is the network through which a reverse proxy reaches the service: the first
 * planned one whose hub is a proxy of the host (D-124).
 */
export function proxyNetwork(list: Planned[], proxies: string[]): Planned | null {
  return list.find((n) => !!n.hub && proxies.includes(n.hub) && (n.exists || !!n.subnet)) ?? null
}

/**
 * aliasSnippet writes the Compose block for the stack of the reverse proxy: the network of the
 * service with an alias, so that a container in an internal network reaches the proxy by this
 * name (D-124). The proxy keeps the alias when it is created anew, unlike extra_hosts.
 */
export function aliasSnippet(net: Planned, name: string): string {
  if (!net.hub || !ALIAS.test(name)) {
    return ''
  }
  return [
    'services:',
    `  ${net.hub}:`,
    '    networks:',
    `      ${net.name}:`,
    '        aliases:',
    `          - ${name}`,
    '',
    'networks:',
    `  ${net.name}:`,
    `    name: ${net.name}`,
    '    external: true',
    '',
  ].join('\n')
}
