// One clock for every relative time on the page ("3 minutes ago"): it ticks every 30 seconds
// while at least one time uses it, so a page with a hundred times has one timer, not a hundred.
import { onBeforeUnmount, onMounted, readonly, ref, type Ref } from 'vue'

const now = ref(Date.now())
let users = 0
let timer: ReturnType<typeof setInterval> | undefined

/** useNow gives the time of the shared clock; call it in setup. */
export function useNow(): Readonly<Ref<number>> {
  onMounted(() => {
    if (users++ === 0) {
      now.value = Date.now()
      timer = setInterval(() => (now.value = Date.now()), 30_000)
    }
  })
  onBeforeUnmount(() => {
    if (--users === 0) {
      clearInterval(timer)
      timer = undefined
    }
  })
  return readonly(now)
}
