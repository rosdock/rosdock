// Time zones of the UI (prompt 8.1): stored and sent is UTC; shown is the zone of the browser,
// of the server, or of the host a time belongs to. The choice of this browser is kept in
// localStorage; the default for everyone comes from ROSDOCK_UI_DEFAULT_TIMEZONE_MODE.
import { computed, inject, provide, reactive, type ComputedRef, type InjectionKey } from 'vue'
import { session } from './session'

export type ZoneMode = 'browser' | 'server' | 'host'
export const zoneModes: readonly ZoneMode[] = ['browser', 'server', 'host']

const STORAGE_KEY = 'rosdock.timezone'

function isMode(v: unknown): v is ZoneMode {
  return typeof v === 'string' && (zoneModes as readonly string[]).includes(v)
}

function storedMode(): ZoneMode | null {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    return isMode(v) ? v : null
  } catch {
    return null
  }
}

const choice = reactive<{ mode: ZoneMode | null }>({ mode: storedMode() })

/** zoneMode is the mode in effect: the choice of this browser, else the server's default. */
export const zoneMode = computed<ZoneMode>(() => {
  const d = session.info?.timezone?.mode
  return choice.mode ?? (isMode(d) ? d : 'browser')
})

/** serverZone is the zone of the server, from its TZ; UTC without it. */
export const serverZone = computed(() => session.info?.timezone?.server || 'UTC')

export function setZoneMode(mode: ZoneMode): void {
  choice.mode = mode
  try {
    localStorage.setItem(STORAGE_KEY, mode)
  } catch {
    // storage blocked: the choice lasts until the page is closed
  }
}

/** The zone of a host: its IANA name from _rosdock.yml, else the UTC offset Docker reports. */
export interface HostZone {
  timezone?: string
  offset?: string
}

const hostZoneKey: InjectionKey<ComputedRef<HostZone | undefined>> = Symbol('hostZone')

/** provideHostZone makes the zone of a host the one of every time on the page below. */
export function provideHostZone(zone: ComputedRef<HostZone | undefined>): void {
  provide(hostZoneKey, zone)
}

export function injectHostZone(): ComputedRef<HostZone | undefined> | undefined {
  return inject(hostZoneKey, undefined)
}

export function browserZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}

export function validZone(zone: string): boolean {
  try {
    new Intl.DateTimeFormat('en', { timeZone: zone })
    return true
  } catch {
    return false
  }
}

/**
 * offsetZone turns an offset such as +01:00 into a zone Intl knows: the offset itself where
 * the browser takes it, else Etc/GMT-1 for whole hours (the sign of Etc/GMT is reversed).
 */
export function offsetZone(offset: string): string | undefined {
  const m = /^([+-])(\d{2}):(\d{2})$/.exec(offset)
  if (!m) {
    return undefined
  }
  if (Number(m[2]) === 0 && m[3] === '00') {
    return 'UTC'
  }
  if (validZone(offset)) {
    return offset
  }
  return m[3] === '00' ? `Etc/GMT${m[1] === '+' ? '-' : '+'}${Number(m[2])}` : undefined
}

const utcNames = new Set(['UTC', 'Etc/UTC', 'Etc/GMT', 'GMT', 'Etc/Universal', 'Zulu'])

function same(a: string, b: string): boolean {
  return a === b || (utcNames.has(a) && utcNames.has(b))
}

/** A zone to show a time in; label is empty when it is the browser's. */
export interface Zone {
  timeZone?: string
  label: string
}

/**
 * resolveZone says in which zone to show a time. In mode host a time without a host (the
 * audit log, for example) is shown in the zone of the server, whose host it is.
 */
export function resolveZone(mode: ZoneMode, server: string, host: HostZone | undefined, browser = browserZone()): Zone {
  let zone: string | undefined
  let label = ''
  if (mode === 'host' && host) {
    if (host.timezone && validZone(host.timezone)) {
      zone = label = host.timezone
    } else if (host.offset) {
      zone = offsetZone(host.offset)
      label = `UTC${host.offset}`
    }
  }
  if (zone === undefined && mode !== 'browser') {
    zone = label = validZone(server) ? server : 'UTC'
  }
  if (zone === undefined || same(zone, browser)) {
    return { timeZone: zone, label: '' }
  }
  return { timeZone: zone, label }
}
