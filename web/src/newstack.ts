// A new stack and a stack restored from the archive (B2.4, D-189): the rules for its name and for
// the values of its .env, as the server checks them, so that the page can say what is wrong
// before it sends.
import type { SaveResult } from './editor'

/** What creating or restoring a stack answers: as saving, and the names of the variables that
 *  its Compose files read without a default and that no value sets yet. Nothing was saved then. */
export interface CreateResult extends SaveResult {
  missing: string[]
}

/** The most values one request may carry, as the server allows. */
export const MAX_VALUES = 100
/** The longest value the .env takes. */
export const MAX_VALUE = 4096

/** stackNameWhy says why a name cannot be one of a stack, '' if it can: the rules of a Compose
 *  project, as the server checks them (a-z, 0-9, `_` and `-`, starting with a-z or 0-9, at most
 *  63 characters, not `rosdock`). */
export function stackNameWhy(name: string): '' | 'empty' | 'long' | 'start' | 'chars' | 'reserved' {
  if (name === '') {
    return 'empty'
  }
  if (name.length > 63) {
    return 'long'
  }
  if (!/^[a-z0-9]/.test(name)) {
    return 'start'
  }
  if (!/^[a-z0-9_-]+$/.test(name)) {
    return 'chars'
  }
  return name === 'rosdock' ? 'reserved' : ''
}

/** restoreName is the name offered for an entry of the archive: without the date that removing
 *  appended when the archive had the name already (`shop-2026-12-25`, `shop-2026-12-25-2`). */
export function restoreName(entry: string): string {
  const m = /^(.+?)-\d{4}-\d{2}-\d{2}(-\d+)?$/.exec(entry)
  return m && stackNameWhy(m[1]!) === '' ? m[1]! : entry
}

/** valueWhy says why a value cannot go into the .env as it is, '' if it can (D-163): printable
 *  ASCII without spaces, quotes, `` ` ``, `$`, `\` and `#`, not empty, at most 4096 bytes. */
export function valueWhy(v: string): '' | 'empty' | 'long' | 'chars' {
  if (v === '') {
    return 'empty'
  }
  if (v.length > MAX_VALUE) {
    return 'long'
  }
  return /^[\x21-\x7e]+$/.test(v) && !/[$"'`\\#]/.test(v) ? '' : 'chars'
}
