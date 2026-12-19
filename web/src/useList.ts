// A list that the server filters, sorts and cuts into pages (prompt 9), and that follows
// its host through the event stream: its data and, where the page asks for the topic, its
// findings (the numbers of a host count them, D-122) and the results of the image checks
// (D-129).
import { onBeforeUnmount, onMounted, reactive, ref, watch, type Ref } from 'vue'
import { debounce } from './agents'
import { on } from './events'
import type { ListQuery, Page } from './hosts'

/** The size of a page in the UI. */
export const PAGE_SIZE = 50

export function useList<P extends Page<unknown>, F extends Record<string, string>>(
  fetch: (q: ListQuery) => Promise<P>,
  filters: F,
  host?: Ref<string>,
) {
  const form = reactive({ q: '', ...filters })
  const offset = ref(0)
  const page = ref<P | null>(null) as Ref<P | null>
  const error = ref<unknown>(null)
  let seq = 0

  async function load() {
    const n = ++seq
    try {
      const p = await fetch({ ...form, offset: offset.value, limit: PAGE_SIZE })
      if (n === seq) {
        page.value = p
        error.value = null
      }
    } catch (e) {
      if (n === seq) {
        error.value = e
      }
    }
  }
  const later = debounce(() => void load(), 300)

  function go(to: number) {
    offset.value = to
    void load()
  }

  watch(
    () => ({ ...form }),
    () => {
      offset.value = 0
      later()
    },
  )
  if (host) {
    watch(host, () => {
      offset.value = 0
      page.value = null
      void load()
    })
  }

  const offs: (() => void)[] = []
  onMounted(() => {
    void load()
    const changed = (d: unknown) => {
      const n = (d as { name?: string } | null)?.name
      if (!host || n === '' || n === host.value) {
        later()
      }
    }
    // The results of the image checks belong to no single host (D-129).
    offs.push(on('host', changed), on('findings', changed), on('updates', later))
  })
  onBeforeUnmount(() => offs.forEach((off) => off()))

  return { form, offset, page, error, load, go, limit: PAGE_SIZE }
}
