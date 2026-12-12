// After an update the server reports its new version on the event stream. The UI loads
// itself again at the next page change and says so (prompt 9). A page with unsaved changes
// holds the reload until it is left.
import { reactive } from 'vue'
import { live } from './events'

const FLAG = 'rosdock.updated'

export const update = reactive({
  /** The page was just loaded again after an update. */
  justUpdated: false,
})

try {
  if (sessionStorage.getItem(FLAG) === '1') {
    sessionStorage.removeItem(FLAG)
    update.justUpdated = true
  }
} catch {
  // storage blocked: no message, the update still works
}

/**
 * reloadFor loads the target page fresh if the server was updated. It returns true if the
 * navigation is taken over by the reload.
 */
export function reloadFor(path: string): boolean {
  if (!live.updated) {
    return false
  }
  try {
    sessionStorage.setItem(FLAG, '1')
  } catch {
    // see above
  }
  window.location.assign(path)
  return true
}
