<script setup lang="ts">
// Graph of one host (prompt 2.1, 9, D-79, D-101): containers as cards in their stacks, hub
// networks as boxes, borders or lines, drawn as SVG from the layout of graph.ts. Drag to move,
// wheel or two fingers to zoom. Below 640 px there is no room for it: a hint asks to turn the
// phone, a button opens it full screen (issue #60; the containers are in their own tab); the
// details there are a sheet below the graph (issue #66). The colour of a network is changed here (6.21, D-97). Toolbar, list and the
// details beside the graph are built from the components (D-106); the drawing keeps its own
// classes, with the colours of the design tokens.
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, useId, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import ColorPicker from '../components/ColorPicker.vue'
import GraphGlobe from '../components/GraphGlobe.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCheckGroup from '../components/ui/UiCheckGroup.vue'
import UiChip from '../components/ui/UiChip.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiLegend, { type LegendItem } from '../components/ui/UiLegend.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField from '../components/ui/UiSelectField.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { stateTone } from '../hosts'
import { useText } from '../i18n'
import {
  build,
  chipTop,
  CW,
  filterMatch,
  intoView,
  MAX_LINKS,
  matchesContainer,
  matchesNetwork,
  roundedPath,
  touches,
  trunc,
  type Box,
  type Card,
  type Chip,
  type Filter,
  type Layout,
  type Link,
} from '../graph'
import { stateLook } from '../routes'
import { getGraph, setNetworkColor, type GraphContainer, type GraphNetwork, type GraphPage } from '../view'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<GraphPage | null>(null)
const error = ref<unknown>(null)
const expanded = reactive(new Set<string>())

async function load() {
  try {
    page.value = await getGraph(host.value)
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load().then(focusFromQuery)
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  })
  narrow.value = window.matchMedia('(max-width: 639.98px)').matches
  mq = window.matchMedia('(max-width: 639.98px)')
  mq.addEventListener('change', onNarrow)
})
onBeforeUnmount(() => {
  off?.()
  mq?.removeEventListener('change', onNarrow)
})
watch(host, () => {
  page.value = null
  selected.value = null
  void load().then(() => fit())
})

const lay = computed<Layout | null>(() => (page.value ? build(page.value, { expanded }) : null))
const netByName = computed(() => new Map((page.value?.networks ?? []).map((n) => [n.name, n])))
const MARGIN = 40

// --- selection, search and filter ----------------------------------------------
type Selection = { type: 'card'; name: string } | { type: 'net'; name: string } | null
const selected = ref<Selection>(null)
const q = ref('')
const filter = ref<Filter>('all')
const filters: Filter[] = ['all', 'running', 'stopped', 'unhealthy', 'ports', 'hubs']
const filterOptions = computed(() => filters.map((f) => ({ value: f, label: t(`graph.filters.${f}`) })))
const filterValue = computed({
  get: () => filter.value,
  set: (v: string) => (filter.value = filters.find((f) => f === v) ?? 'all'),
})

const selCard = computed(() => (selected.value?.type === 'card' ? (lay.value?.cards.find((k) => k.c.name === selected.value?.name) ?? null) : null))
const selNet = computed(() => (selected.value?.type === 'net' ? (netByName.value.get(selected.value.name) ?? null) : null))

/** lit: the cards that stay bright; null when nothing is chosen. */
const lit = computed<Set<string> | null>(() => {
  const l = lay.value
  if (!l) {
    return null
  }
  if (selCard.value) {
    const out = new Set([selCard.value.c.name])
    for (const link of l.links.filter((x) => touches(x, selCard.value as Card))) {
      for (const e of [link.from, link.to]) {
        if (e.type === 'card') {
          out.add(e.c.name)
        }
      }
    }
    return out
  }
  if (selNet.value) {
    return new Set(selNet.value.members)
  }
  const text = q.value.trim()
  if (text || filter.value !== 'all') {
    return new Set(
      l.cards
        .filter(
          (k) =>
            filterMatch(k.c, filter.value) &&
            (!text || matchesContainer(k.c, text) || k.c.networks.some((e) => { const n = netByName.value.get(e.network); return !!n && matchesNetwork(n, text) })),
        )
        .map((k) => k.c.name),
    )
  }
  return null
})

function linkLit(l: Link): boolean {
  if (selCard.value) {
    return touches(l, selCard.value)
  }
  if (selNet.value) {
    return l.net?.name === selNet.value.name
  }
  const set = lit.value
  if (!set) {
    return true
  }
  const ends = [l.from, l.to].filter((e): e is Card => e.type === 'card')
  return ends.length > 0 && ends.every((e) => set.has(e.c.name))
}

function linkShown(l: Link): boolean {
  return !l.heavy || (!!selCard.value && touches(l, selCard.value)) || (!!selNet.value && l.net?.name === selNet.value.name)
}

function pickCard(k: Card) {
  if (moved) {
    return
  }
  selected.value = selected.value?.type === 'card' && selected.value.name === k.c.name ? null : { type: 'card', name: k.c.name }
}

function pickChip(k: Card, chip: Chip) {
  if (moved) {
    return
  }
  if (chip.toggle) {
    toggleChips(k)
    return
  }
  selected.value = { type: 'net', name: chip.net }
}

function pickNet(name: string) {
  if (!moved) {
    selected.value = { type: 'net', name }
  }
}

function onKey(e: KeyboardEvent, fn: () => void) {
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    fn()
  }
}

function toggleChips(k: Card) {
  const before = { x: k.x, y: k.y }
  if (expanded.has(k.c.name)) {
    expanded.delete(k.c.name)
  } else {
    expanded.add(k.c.name)
  }
  // The card stays where it was on the screen.
  void nextTick(() => {
    const now = lay.value?.cards.find((x) => x.c.name === k.c.name)
    if (now) {
      fitted = false
      view.x += (before.x - now.x) * view.k
      view.y += (before.y - now.y) * view.k
    }
  })
}

// --- pan and zoom --------------------------------------------------------------
const stage = ref<HTMLDivElement | null>(null)
const view = reactive({ x: 0, y: 0, k: 1 })
const pointers = new Map<number, { x: number; y: number }>()
let drag: { x: number; y: number; vx: number; vy: number } | null = null
let pinch: { d: number; k: number; mx: number; my: number; vx: number; vy: number } | null = null
let moved = false
// The view is the fitted one until it is moved or zoomed; a new size of the stage then fits
// again (issue #66).
let fitted = false

function local(e: PointerEvent | WheelEvent) {
  const r = stage.value?.getBoundingClientRect()
  return { x: e.clientX - (r?.left ?? 0), y: e.clientY - (r?.top ?? 0) }
}

function down(e: PointerEvent) {
  pointers.set(e.pointerId, local(e))
  moved = false
  if (pointers.size === 1) {
    const p = local(e)
    drag = { x: p.x, y: p.y, vx: view.x, vy: view.y }
  } else if (pointers.size === 2) {
    const [a, b] = [...pointers.values()] as [{ x: number; y: number }, { x: number; y: number }]
    pinch = { d: Math.hypot(a.x - b.x, a.y - b.y), k: view.k, mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2, vx: view.x, vy: view.y }
    drag = null
  }
}

function move(e: PointerEvent) {
  if (!pointers.has(e.pointerId)) {
    return
  }
  pointers.set(e.pointerId, local(e))
  if (pinch && pointers.size >= 2) {
    const [a, b] = [...pointers.values()] as [{ x: number; y: number }, { x: number; y: number }]
    const k = clampK((pinch.k * Math.hypot(a.x - b.x, a.y - b.y)) / Math.max(1, pinch.d))
    view.x = pinch.mx - ((pinch.mx - pinch.vx) * k) / pinch.k
    view.y = pinch.my - ((pinch.my - pinch.vy) * k) / pinch.k
    view.k = k
    moved = true
    fitted = false
  } else if (drag) {
    const p = local(e)
    if (!moved && Math.hypot(p.x - drag.x, p.y - drag.y) < 4) {
      return
    }
    if (!moved) {
      ;(e.currentTarget as Element).setPointerCapture?.(e.pointerId)
    }
    moved = true
    fitted = false
    view.x = drag.vx + p.x - drag.x
    view.y = drag.vy + p.y - drag.y
  }
}

function up(e: PointerEvent) {
  pointers.delete(e.pointerId)
  if (pointers.size < 2) {
    pinch = null
  }
  if (pointers.size === 0) {
    drag = null
    // A click after a drag is no selection.
    setTimeout(() => (moved = false), 0)
  }
}

const clampK = (k: number) => Math.min(3, Math.max(0.1, k))

function wheel(e: WheelEvent) {
  e.preventDefault()
  const p = local(e)
  zoomAt(p.x, p.y, Math.exp(-e.deltaY * 0.0015))
}

function zoomAt(px: number, py: number, f: number) {
  fitted = false
  const k = clampK(view.k * f)
  view.x = px - ((px - view.x) * k) / view.k
  view.y = py - ((py - view.y) * k) / view.k
  view.k = k
}

function zoomBy(f: number) {
  const r = stage.value?.getBoundingClientRect()
  zoomAt((r?.width ?? 0) / 2, (r?.height ?? 0) / 2, f)
}

function fit() {
  const l = lay.value
  const r = stage.value?.getBoundingClientRect()
  if (!l || !r || r.width === 0) {
    return
  }
  const w = l.width + 2 * MARGIN
  const h = l.height + 2 * MARGIN
  const k = clampK(Math.min(r.width / w, r.height / h, 1))
  view.k = k
  view.x = (r.width - w * k) / 2 + MARGIN * k
  view.y = Math.max(0, (r.height - h * k) / 2) + MARGIN * k
  fitted = true
}

function focusRect(x: number, y: number, w: number, h: number) {
  const r = stage.value?.getBoundingClientRect()
  if (!r) {
    return
  }
  fitted = false
  view.k = Math.max(view.k, 0.7)
  view.x = r.width / 2 - (x + w / 2) * view.k
  view.y = r.height / 2 - (y + h / 2) * view.k
}

async function focusFromQuery() {
  await nextTick()
  fit()
  const l = lay.value
  if (!l) {
    return
  }
  const net = typeof route.query.network === 'string' ? route.query.network : ''
  const stack = typeof route.query.stack === 'string' ? route.query.stack : ''
  if (net && netByName.value.has(net)) {
    selected.value = { type: 'net', name: net }
    const target = selectedRect()
    if (target) {
      focusRect(target.x, target.y, target.w, target.h)
    }
  } else if (stack) {
    const cl = l.clusters.find((c) => c.project === stack)
    if (cl) {
      focusRect(cl.x, cl.y, cl.w, cl.h)
    }
    q.value = stack
  }
}

/** selectedRect is where the selection lies in the layout: its card, or the box, border or
 *  first card of its network. */
function selectedRect(): { x: number; y: number; w: number; h: number } | null {
  const l = lay.value
  const sel = selected.value
  if (!l || !sel) {
    return null
  }
  if (sel.type === 'card') {
    const k = l.cards.find((c) => c.c.name === sel.name)
    return k ? { x: k.x, y: k.y, w: CW, h: k.h } : null
  }
  const t = l.boxes.find((b) => b.net?.name === sel.name) ?? l.borders.find((b) => b.net.name === sel.name)
  if (t) {
    return { x: t.x, y: t.y, w: t.w, h: t.h }
  }
  const k = l.cards.find((c) => c.c.networks.some((e) => e.network === sel.name))
  return k ? { x: k.x, y: k.y, w: CW, h: k.h } : null
}

/** keepInView moves the view as little as it can so that the rectangle of the layout is on the
 *  stage, its top left first when it is larger. The zoom stays. */
function keepInView(rect: { x: number; y: number; w: number; h: number } | null, width: number, height: number) {
  if (!rect) {
    return
  }
  const pad = 16
  view.x += intoView(view.x + rect.x * view.k, rect.w * view.k, width, pad)
  view.y += intoView(view.y + rect.y * view.k, rect.h * view.k, height, pad)
}

// A new size of the stage, when the details open or close beside or below it, or the window
// changes: a fitted view fits again; else its middle stays and the selection stays in view, so
// that nothing on the far side vanishes behind the edge (issue #66).
let stageSize = { w: 0, h: 0 }
let resizes: ResizeObserver | null = null
function resized() {
  const r = stage.value?.getBoundingClientRect()
  if (!r || r.width === 0 || r.height === 0) {
    return
  }
  const before = stageSize
  stageSize = { w: r.width, h: r.height }
  if (before.w === 0 || (before.w === r.width && before.h === r.height)) {
    return
  }
  if (fitted) {
    fit()
    return
  }
  view.x += (r.width - before.w) / 2
  view.y += (r.height - before.h) / 2
  keepInView(selectedRect(), r.width, r.height)
}
watch(
  stage,
  (el, old) => {
    if (typeof ResizeObserver === 'undefined') {
      return
    }
    resizes ??= new ResizeObserver(resized)
    if (old) {
      resizes.unobserve(old)
    }
    stageSize = { w: 0, h: 0 }
    if (el) {
      resizes.observe(el)
    }
  },
  { flush: 'post' },
)
onBeforeUnmount(() => resizes?.disconnect())

// --- full screen and narrow screens -----------------------------------------------
const narrow = ref(false)
const full = ref(false)
let mq: MediaQueryList | null = null
function onNarrow(e: MediaQueryListEvent) {
  narrow.value = e.matches
}
const showGraph = computed(() => !narrow.value || full.value)
watch(showGraph, (v) => {
  if (v) {
    void nextTick(fit)
  }
})
// Full screen: the page behind it does not scroll. Leaving the page lifts only the graph's
// own lock (KI review of PR #47).
watch(full, (v) => {
  document.body.style.overflow = v ? 'hidden' : ''
  void nextTick(fit)
})
onBeforeUnmount(() => {
  if (full.value) {
    document.body.style.overflow = ''
  }
})

// --- colour of a network (D-97) ---------------------------------------------------
interface ColorState {
  value: string
  scope: 'global' | 'host'
  busy: boolean
  error: unknown
  near: boolean
  saved: boolean
}
const color = reactive<ColorState>({ value: '', scope: 'global', busy: false, error: null, near: false, saved: false })
// The picker shows what the server has set for the network: its colour and scope, "" for automatic.
// Every load() gives the same network a new object, and a live event loads the page again right after
// a save. So the picker takes the server's values only when they changed (after a reset, or a change
// by someone else) and keeps an unsaved choice otherwise; the messages are cleared only when another
// network is chosen, so "saved" stays after both loads (CI of PR #19, KI review of PR #25).
const setValue = (n: GraphNetwork | null | undefined) => (n && (n.color_source === 'agent' || n.color_source === 'global') ? n.color : '')
const setScope = (n: GraphNetwork | null | undefined): ColorState['scope'] => (n?.color_source === 'agent' ? 'host' : 'global')
watch(
  [() => selNet.value?.name, () => setValue(selNet.value), () => setScope(selNet.value)],
  ([name, value, scope], [oldName]) => {
    Object.assign(color, { value, scope })
    if (name !== oldName) {
      Object.assign(color, { error: null, near: false, saved: false })
    }
  },
)

async function saveColor(value: string) {
  const n = selNet.value
  if (!n) {
    return
  }
  Object.assign(color, { busy: true, error: null, near: false, saved: false })
  try {
    const r = await setNetworkColor(n.name, value, color.scope === 'host' ? host.value : '')
    await load()
    color.near = r.near_protection
    color.saved = true
  } catch (e) {
    color.error = e
  } finally {
    color.busy = false
  }
}

// --- drawing helpers ----------------------------------------------------------------
const tint = (c: string) => `${c}1f`
function boxStroke(b: Box): string {
  return b.kind === 'hub' || b.kind === 'sub' || b.kind === 'node' ? (b.net?.color ?? '#8a8f98') : '#b8c4ce'
}
const tones: Record<ReturnType<typeof stateTone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
function stateText(k: Card): string {
  if (k.c.sleeping) {
    return t('routes.sleeping')
  }
  const key = `containers.states.${k.c.state}`
  return te(key) ? t(key) : k.c.state
}

// --- internet: the globe, the reach and the cloud (D-66, D-74, 6.15) ---------------
/** outboundText says how a container reaches the internet, in plain words. */
function outboundText(c: GraphContainer): string {
  const o = c.outbound
  const list = (online: boolean) => [...new Set((o.via ?? []).filter((v) => v.online === online).map((v) => v.proxy))].join(', ')
  let text: string
  if (o.mode === 'direct') {
    text = o.bypass ? t('graph.out.bypass', { proxies: list(true) || list(false) }) : t('graph.out.direct')
  } else if (o.mode === 'proxy') {
    text = o.via?.some((v) => v.online) ? t('graph.out.egress', { proxies: list(true) }) : t('graph.out.hostProxy')
  } else if (c.network_mode === 'none') {
    text = t('graph.out.noNetwork')
  } else if (page.value?.internet.outbound === 'none') {
    text = t('graph.out.hostNone')
  } else if (o.via?.length) {
    text = t('graph.out.egressOffline', { proxies: list(false) })
  } else {
    text = t('graph.out.none')
  }
  return o.proxy_vars?.length ? `${text} ${t('graph.out.vars', { names: o.proxy_vars.join(', ') })}` : text
}
/** reachText says from where a container is reached and how it is protected. */
function reachText(c: GraphContainer): string {
  const r = c.reach
  if (!r) {
    return t('graph.reach.none')
  }
  const from = t(`routes.exp.${r.exposure}`)
  if (r.proxy) {
    return t('graph.reach.proxy', { from })
  }
  const state = r.state ? t(`routes.state.${r.state}`) : ''
  if (r.direct && r.state === 'open') {
    return t('graph.reach.direct', { from })
  }
  return t('graph.reach.routes', { from, state, count: r.routes ?? 0 })
}
/** The mark of a card's reach: none for a proxy, which is the way in itself. */
const reachMark = (c: GraphContainer) => (c.reach?.state ? stateLook[c.reach.state] : null)
/** Open routes and ports get a hatch: red from the internet, amber from nearer. */
function hatch(c: GraphContainer): '' | 'far' | 'near' {
  if (c.reach?.state !== 'open') {
    return ''
  }
  return c.reach.exposure === 'internet' ? 'far' : 'near'
}
/** nameChars: the name gets less room when the card shows marks at its top right. */
const nameChars = (c: GraphContainer) => (reachMark(c) ? 22 : 25)
const cloudText = computed(() => {
  const p = page.value
  const cl = lay.value?.cloud
  if (!p || !cl) {
    return ''
  }
  const head = t(`graph.cloud.${p.internet.inbound === 'forwarded' ? 'forwarded' : 'public'}`)
  return cl.others ? `${head} ${t('graph.cloud.others', { count: cl.others })}` : head
})
/** The hatch patterns need ids of their own on the page. */
const hid = `g${id.replace(/[^a-zA-Z0-9_-]/g, '')}`
const legend = computed<LegendItem[]>(() => {
  const cards = lay.value?.cards ?? []
  const items: LegendItem[] = [
    { key: 'globe-direct', label: t('graph.legend.direct') },
    { key: 'globe-proxy', label: t('graph.legend.proxy') },
    { key: 'globe-none', label: t('graph.legend.none') },
  ]
  if (cards.some((k) => hatch(k.c) === 'far')) {
    items.push({ key: 'hatch-far', label: t('graph.legend.openFar') })
  }
  if (cards.some((k) => hatch(k.c) === 'near')) {
    items.push({ key: 'hatch-near', label: t('graph.legend.openNear') })
  }
  return items
})
const globeOf = (key: string) => (key === 'globe-proxy' ? 'proxy' : key === 'globe-none' ? 'none' : 'direct')
/** cloudPath draws the cloud into its box. */
function cloudPath(c: { x: number; y: number; w: number; h: number }): string {
  const { w, h } = c
  return (
    `M${c.x + w * 0.22},${c.y + h} H${c.x + w * 0.8} a${h * 0.42},${h * 0.42} 0 0 0 ${h * 0.1},${-h * 0.8}` +
    ` a${h * 0.5},${h * 0.5} 0 0 0 ${-w * 0.2},${-h * 0.12} a${h * 0.55},${h * 0.55} 0 0 0 ${-w * 0.34},${h * 0.06}` +
    ` a${h * 0.45},${h * 0.45} 0 0 0 ${-w * 0.22},${h * 0.4} a${h * 0.4},${h * 0.4} 0 0 0 ${w * 0.04},${h * 0.46} Z`
  )
}

function cardLabel(k: Card): string {
  return t('graph.cardLabel', { name: k.c.name, state: stateText(k), networks: k.c.networks.map((e) => e.network).join(', ') || '–' }) +
    ` ${t('graph.cardInternet', { out: outboundText(k.c), reach: reachText(k.c) })}`
}
const sourceText = (n: GraphNetwork) => t(`graph.source.${n.color_source}`)
function purposeName(n: GraphNetwork): string {
  const p = page.value?.purposes.find((x) => x.name === n.purpose)
  if (p) {
    return p.label || p.name
  }
  return te(`graph.kinds.${n.purpose}`) ? t(`graph.kinds.${n.purpose}`) : n.purpose
}

// The details of the chosen container or network.
const cardFacts = computed<Fact[]>(() => {
  const k = selCard.value
  if (!k) {
    return []
  }
  const stack = k.c.project ? [k.c.project, k.c.service].filter(Boolean).join(' · ') : null
  return [
    { key: 'state', label: t('graph.state') },
    { key: 'image', label: t('graph.image'), value: k.c.image, mono: true },
    { key: 'stack', label: t('graph.stack'), value: stack },
    { key: 'role', label: t('graph.role'), value: k.c.role ? t(`graph.roles.${k.c.role}`) : null },
    { key: 'ports', label: t('graph.ports'), value: k.ports || null },
    { key: 'shares', label: t('graph.shares'), value: k.c.shares || null },
    { key: 'reach', label: t('graph.reachLabel') },
    { key: 'outbound', label: t('graph.outLabel'), value: outboundText(k.c) },
  ]
})
const netFacts = computed<Fact[]>(() => {
  const n = selNet.value
  if (!n) {
    return []
  }
  return [
    { key: 'purpose', label: t('graph.purpose'), value: purposeName(n) },
    { key: 'subnets', label: t('graph.subnets'), value: n.subnets.join(' · ') || null, mono: true },
    { key: 'hub', label: t('graph.hub'), value: n.hub || null },
    { key: 'members', label: t('graph.members'), value: n.members.join(', ') || '–' },
    { key: 'source', label: t('graph.colorSource'), value: sourceText(n) },
  ]
})
</script>

<template>
  <section
    class="graph-page"
    :class="{ 'graph-full': full }"
  >
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page && lay">
      <UiEmpty
        v-if="lay.cards.length === 0"
        icon="graph"
        :title="t('graph.empty')"
      />
      <!-- Narrow screens: the plan only full screen; turned sideways the phone is wide enough. -->
      <UiEmpty
        v-else-if="!showGraph"
        icon="graph"
        :title="t('graph.narrowTitle')"
      >
        {{ t('graph.narrowText') }}
        <template #action>
          <UiButton
            icon="expand"
            @click="full = true"
          >
            {{ t('graph.openFull') }}
          </UiButton>
        </template>
      </UiEmpty>
      <div
        v-else
        class="graph-toolbar"
        role="toolbar"
        :aria-label="t('graph.toolbar')"
      >
        <UiTextField
          v-model="q"
          type="search"
          :label="t('graph.search')"
          :placeholder="t('graph.search')"
          hide-label
          autocomplete="off"
          width="14rem"
        />
        <UiSelectField
          v-model="filterValue"
          :label="t('graph.filter')"
          :options="filterOptions"
          hide-label
        />
        <UiButton
          variant="quiet"
          icon="plus"
          :label="t('graph.zoomIn')"
          @click="zoomBy(1.25)"
        />
        <UiButton
          variant="quiet"
          icon="minus"
          :label="t('graph.zoomOut')"
          @click="zoomBy(0.8)"
        />
        <UiButton @click="fit">
          {{ t('graph.fit') }}
        </UiButton>
        <UiButton
          :icon="full ? 'close' : 'expand'"
          :aria-pressed="full"
          @click="full = !full"
        >
          {{ full ? t('graph.closeFull') : t('graph.openFull') }}
        </UiButton>
      </div>

      <UiLegend
        v-if="lay.cards.length && showGraph"
        :items="legend"
      >
        <template #swatch="{ item }">
          <svg
            width="16"
            height="16"
            viewBox="0 0 16 16"
          >
            <GraphGlobe
              v-if="item.key.startsWith('globe-')"
              :mode="globeOf(item.key)"
            />
            <rect
              v-else
              x="0.5"
              y="0.5"
              width="15"
              height="15"
              rx="3"
              :fill="`url(#${hid}-${item.key})`"
              :class="`g-swatch-${item.key}`"
            />
          </svg>
        </template>
      </UiLegend>
      <UiNotice
        v-if="lay.dropped && showGraph"
        tone="warn"
        role="status"
      >
        {{ t('graph.tooManyLines', { count: formatNumber(lay.dropped, locale), max: formatNumber(MAX_LINKS, locale) }) }}
      </UiNotice>
      <div
        v-if="lay.cards.length && showGraph"
        class="graph-body"
      >
        <div
          ref="stage"
          class="graph-stage"
          @pointerdown="down"
          @pointermove="move"
          @pointerup="up"
          @pointercancel="up"
          @wheel="wheel"
        >
          <svg
            class="graph-svg"
            role="img"
            :aria-label="t('graph.label', { host })"
          >
            <defs>
              <pattern
                :id="`${hid}-hatch-far`"
                width="8"
                height="8"
                patternUnits="userSpaceOnUse"
                patternTransform="rotate(45)"
              >
                <rect
                  width="3"
                  height="8"
                  class="g-hatch-far"
                />
              </pattern>
              <pattern
                :id="`${hid}-hatch-near`"
                width="8"
                height="8"
                patternUnits="userSpaceOnUse"
                patternTransform="rotate(45)"
              >
                <rect
                  width="2"
                  height="8"
                  class="g-hatch-near"
                />
              </pattern>
            </defs>
            <g :transform="`translate(${view.x} ${view.y}) scale(${view.k})`">
              <!-- the internet (D-66) -->
              <g
                v-if="lay.cloud"
                class="g-cloud"
                role="img"
                :aria-label="cloudText"
              >
                <title>{{ cloudText }}</title>
                <path
                  :d="cloudPath(lay.cloud)"
                  class="g-cloud-shape"
                  :class="{ forwarded: lay.cloud.forwarded }"
                />
                <AppIcon
                  name="globe"
                  :x="lay.cloud.x + lay.cloud.w / 2 - 38"
                  :y="lay.cloud.y + lay.cloud.h * 0.42"
                  width="16"
                  height="16"
                  class="g-cloud-icon"
                />
                <text
                  :x="lay.cloud.x + lay.cloud.w / 2 + 8"
                  :y="lay.cloud.y + lay.cloud.h * 0.42 + 12"
                  text-anchor="middle"
                  class="g-cloud-text"
                >{{ t('graph.cloud.name') }}</text>
              </g>
              <!-- stacks -->
              <g
                v-for="cl in lay.clusters.filter((c) => c.framed)"
                :key="`cl:${cl.main.key}`"
              >
                <rect
                  :x="cl.x"
                  :y="cl.y"
                  :width="cl.w"
                  :height="cl.h"
                  rx="14"
                  class="g-frame"
                />
                <text
                  :x="cl.x + 12"
                  :y="cl.y + 20"
                  class="g-frame-title"
                >{{ trunc(cl.project, 48) }}</text>
              </g>
              <!-- boxes -->
              <g
                v-for="b in lay.boxes"
                :key="`b:${b.key}`"
              >
                <template v-if="b.kind === 'node'">
                  <g
                    role="button"
                    tabindex="0"
                    :aria-label="t('graph.nodeNetwork', { network: b.title })"
                    class="g-node"
                    @click="pickNet(b.title)"
                    @keydown="onKey($event, () => pickNet(b.title))"
                  >
                    <rect
                      :x="b.x"
                      :y="b.y"
                      :width="b.w"
                      :height="b.h"
                      :rx="b.h / 2"
                      :fill="b.net?.color"
                    />
                    <text
                      :x="b.x + b.w / 2"
                      :y="b.y + b.h / 2 + 4"
                      text-anchor="middle"
                      :fill="b.net?.text_color"
                      class="g-node-text"
                    >{{ trunc(b.title, 40) }}</text>
                  </g>
                </template>
                <template v-else>
                  <rect
                    :x="b.x"
                    :y="b.y"
                    :width="b.w"
                    :height="b.h"
                    rx="10"
                    class="g-box"
                    :class="`g-box-${b.kind}`"
                    :fill="b.kind === 'hub' || b.kind === 'sub' ? tint(b.net?.color ?? '#8a8f98') : undefined"
                    :stroke="boxStroke(b)"
                  />
                  <g
                    v-if="b.title"
                    role="button"
                    tabindex="0"
                    class="g-box-title"
                    :aria-label="t('graph.networkLabel', { network: b.title })"
                    @click="b.net && pickNet(b.net.name)"
                    @keydown="onKey($event, () => b.net && pickNet(b.net.name))"
                  >
                    <circle
                      :cx="b.x + 16"
                      :cy="b.y + 17"
                      r="5"
                      :fill="b.net?.color"
                    />
                    <text
                      :x="b.x + 27"
                      :y="b.y + 21"
                      class="g-box-text"
                    >{{ trunc(b.kind === 'sub' ? `${b.title} · ${b.project}` : b.title, Math.max(12, Math.floor(b.w / 7.5))) }}</text>
                  </g>
                  <text
                    v-if="b.net && b.net.subnets.length && b.kind !== 'gate'"
                    :x="b.x + 12"
                    :y="b.y + b.h - 6"
                    class="g-subnet"
                  >{{ b.net.subnets.join(' · ') }}</text>
                </template>
              </g>
              <!-- tight borders of empty hub networks -->
              <g
                v-for="r in lay.borders"
                :key="`r:${r.net.name}`"
                role="button"
                tabindex="0"
                :aria-label="t('graph.networkLabel', { network: r.net.name })"
                class="g-border"
                @click="pickNet(r.net.name)"
                @keydown="onKey($event, () => pickNet(r.net.name))"
              >
                <rect
                  :x="r.x"
                  :y="r.y"
                  :width="r.w"
                  :height="r.h"
                  rx="12"
                  fill="none"
                  :stroke="r.net.color"
                />
                <text
                  :x="r.x + r.w / 2"
                  :y="r.y + r.h + 11"
                  text-anchor="middle"
                  class="g-border-text"
                  :fill="r.net.color"
                >{{ trunc(r.net.name, 34) }}</text>
              </g>
              <!-- lines -->
              <g class="g-links">
                <template
                  v-for="l in lay.links"
                  :key="`l:${l.id}`"
                >
                  <path
                    v-if="linkShown(l) && l.pts.length > 1"
                    :d="roundedPath(l.pts)"
                    class="g-link"
                    :class="[`g-link-${l.kind}`, { dim: !linkLit(l) }]"
                    :stroke="l.net?.color ?? '#595e64'"
                  />
                </template>
                <path
                  v-for="l in lay.cloud?.links ?? []"
                  :key="`i:${l.to.c.name}`"
                  :d="roundedPath(l.pts)"
                  class="g-link g-link-internet"
                  :class="{ forwarded: lay.cloud?.forwarded, dim: !!lit && !lit.has(l.to.c.name) }"
                />
              </g>
              <!-- cards -->
              <g
                v-for="k in lay.cards"
                :key="`c:${k.c.name}`"
                class="g-card"
                :class="{ dim: lit && !lit.has(k.c.name), selected: selCard === k }"
              >
                <g
                  role="button"
                  tabindex="0"
                  :aria-label="cardLabel(k)"
                  :aria-pressed="selCard === k"
                  @click="pickCard(k)"
                  @keydown="onKey($event, () => pickCard(k))"
                >
                  <rect
                    :x="k.x"
                    :y="k.y"
                    :width="CW"
                    :height="k.h"
                    rx="8"
                    class="g-card-rect"
                  />
                  <rect
                    v-if="hatch(k.c)"
                    :x="k.x"
                    :y="k.y"
                    :width="CW"
                    :height="k.h"
                    rx="8"
                    :fill="`url(#${hid}-hatch-${hatch(k.c)})`"
                    class="g-card-hatch"
                  />
                  <text
                    :x="k.x + 10"
                    :y="k.y + 19"
                    class="g-card-name"
                  >{{ trunc(k.c.name, nameChars(k.c)) }}</text>
                  <g
                    v-if="reachMark(k.c)"
                    :class="`g-mark g-mark-${reachMark(k.c)?.tone}`"
                  >
                    <title>{{ reachText(k.c) }}</title>
                    <AppIcon
                      :name="reachMark(k.c)?.icon ?? 'help'"
                      :x="k.x + CW - 46"
                      :y="k.y + 6"
                      width="16"
                      height="16"
                    />
                  </g>
                  <g :transform="`translate(${k.x + CW - 24} ${k.y + 6})`">
                    <title>{{ outboundText(k.c) }}</title>
                    <GraphGlobe :mode="k.c.outbound.mode" />
                  </g>
                  <circle
                    :cx="k.x + 14"
                    :cy="k.y + 33"
                    r="4"
                    :class="`g-state-${stateTone(k.c.state, k.c.health)}`"
                  />
                  <text
                    :x="k.x + 24"
                    :y="k.y + 37"
                    class="g-card-meta"
                  >{{ trunc(`${stateText(k)} · ${k.c.image}`, 36) }}</text>
                  <text
                    v-if="k.ports"
                    :x="k.x + 10"
                    :y="k.y + 56"
                    class="g-card-meta"
                  >{{ `⇄ ${trunc(k.ports, 34)}` }}</text>
                </g>
                <g
                  v-for="(chip, i) in k.chips"
                  :key="`${chip.net}:${i}`"
                  role="button"
                  tabindex="0"
                  class="g-chip"
                  :aria-label="chip.toggle === 'more' ? t('graph.moreChips') : chip.toggle === 'less' ? t('graph.lessChips') : t('graph.networkLabel', { network: chip.net })"
                  @click.stop="pickChip(k, chip)"
                  @keydown="onKey($event, () => pickChip(k, chip))"
                >
                  <rect
                    :x="k.x + chip.x"
                    :y="k.y + chipTop(k) + chip.line * 19"
                    :width="chip.w"
                    height="16"
                    rx="8"
                    :fill="chip.color"
                    :fill-opacity="chip.home ? 0.6 : 1"
                  />
                  <text
                    :x="k.x + chip.x + chip.w / 2"
                    :y="k.y + chipTop(k) + chip.line * 19 + 12"
                    text-anchor="middle"
                    :fill="chip.home ? '#1b1f27' : chip.text"
                    class="g-chip-text"
                  >{{ chip.label }}</text>
                </g>
              </g>
              <!-- labels of lit lines -->
              <g class="g-labels">
                <template
                  v-for="l in lay.links"
                  :key="`t:${l.id}`"
                >
                  <text
                    v-if="l.label && l.net && (selCard || selNet) && linkLit(l) && linkShown(l)"
                    :x="l.label.x"
                    :y="l.label.y"
                    :text-anchor="l.label.anchor"
                    class="g-link-label"
                    :fill="l.net.color"
                  >{{ trunc(l.net.name, 30) }}</text>
                </template>
              </g>
            </g>
          </svg>
        </div>

        <aside
          v-if="selCard || selNet"
          class="graph-panel"
          :aria-label="t('graph.details')"
        >
          <UiBox :level="3">
            <template #title>
              <RouterLink
                v-if="selCard"
                :to="`/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(selCard.c.name)}`"
              >
                {{ selCard.c.name }}
              </RouterLink>
              <UiChip
                v-else-if="selNet"
                :label="selNet.name"
                :color="selNet.color"
                :text-color="selNet.text_color"
              />
            </template>
            <template #actions>
              <UiButton
                variant="quiet"
                size="sm"
                icon="close"
                :label="t('common.close')"
                @click="selected = null"
              />
            </template>
            <template v-if="selCard">
              <UiFacts :facts="cardFacts">
                <template #reach>
                  <UiBadge
                    v-if="selCard.c.reach?.state"
                    :tone="stateLook[selCard.c.reach.state].tone"
                    :icon="stateLook[selCard.c.reach.state].icon"
                    variant="plain"
                    :label="reachText(selCard.c)"
                  />
                  <template v-else>
                    {{ reachText(selCard.c) }}
                  </template>
                </template>
                <template #state>
                  <UiBadge
                    :tone="tones[stateTone(selCard.c.state, selCard.c.health)]"
                    variant="plain"
                    :label="stateText(selCard)"
                  />
                </template>
              </UiFacts>
              <h4 class="graph-panel-subtitle">
                {{ t('graph.networks') }}
              </h4>
              <ul class="graph-panel-nets">
                <li
                  v-for="e in selCard.c.networks"
                  :key="e.network"
                >
                  <UiChip
                    button
                    :label="e.network"
                    :color="netByName.get(e.network)?.color"
                    :text-color="netByName.get(e.network)?.text_color"
                    @click="selected = { type: 'net', name: e.network }"
                  />
                  <code
                    v-if="e.ipv4 || e.ipv6"
                    class="quiet"
                  >{{ [e.ipv4, e.ipv6].filter(Boolean).join(' ') }}</code>
                </li>
              </ul>
            </template>
            <template v-else-if="selNet">
              <UiFacts :facts="netFacts" />
              <template v-if="selNet.names?.length">
                <h4 class="graph-panel-subtitle">
                  {{ t('graph.names') }}
                </h4>
                <ul class="graph-panel-nets">
                  <li
                    v-for="(nm, i) in selNet.names"
                    :key="i"
                  >
                    <code>{{ nm.name }}</code>
                    <span class="quiet">{{ t('graph.nameTo', { target: nm.container || nm.address || '–' }) }}</span>
                    <span class="quiet">· {{ nm.source === 'alias' ? t('graph.nameAlias') : t('graph.nameExtraHost', { from: nm.from ?? '' }) }}</span>
                    <span
                      v-if="nm.fixed"
                      class="quiet"
                    >· {{ t('container.fixed') }}</span>
                    <UiBadge
                      v-if="nm.protection"
                      :tone="stateLook[nm.protection].tone"
                      :icon="stateLook[nm.protection].icon"
                      variant="plain"
                      :label="t(`routes.state.${nm.protection}`)"
                    />
                  </li>
                </ul>
              </template>
              <form
                class="graph-color"
                @submit.prevent="saveColor(color.value)"
              >
                <ColorPicker
                  v-model="color.value"
                  :palette="page.palette"
                  :label="t('graph.color')"
                  :auto-label="t('graph.colorAuto')"
                />
                <UiCheckGroup :label="t('graph.scope')">
                  <UiCheck
                    v-model="color.scope"
                    type="radio"
                    :name="`${id}-scope`"
                    value="global"
                    :label="t('graph.scopeGlobal')"
                  />
                  <UiCheck
                    v-model="color.scope"
                    type="radio"
                    :name="`${id}-scope`"
                    value="host"
                    :label="t('graph.scopeHost', { host })"
                  />
                </UiCheckGroup>
                <UiNotice
                  v-if="color.error"
                  tone="error"
                  role="alert"
                >
                  {{ errorText(color.error, t, te, locale) }}
                </UiNotice>
                <UiNotice
                  v-if="color.near"
                  tone="warn"
                  role="status"
                >
                  {{ t('colors.nearProtection') }}
                </UiNotice>
                <UiNotice
                  v-else-if="color.saved"
                  tone="ok"
                  role="status"
                >
                  {{ t('graph.colorSaved') }}
                </UiNotice>
                <div class="graph-color-actions">
                  <UiButton
                    type="submit"
                    variant="primary"
                    :disabled="color.busy || !color.value"
                  >
                    {{ t('graph.saveColor') }}
                  </UiButton>
                  <UiButton
                    :disabled="color.busy"
                    @click="saveColor('')"
                  >
                    {{ t('graph.resetColor') }}
                  </UiButton>
                </div>
              </form>
            </template>
          </UiBox>
        </aside>
      </div>
    </template>
  </section>
</template>

<style scoped>
.graph-page {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.graph-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.graph-body {
  display: grid;
  grid-template-columns: 1fr;
  gap: var(--space-4);
}

@media (min-width: 1024px) {
  .graph-body:has(.graph-panel) {
    grid-template-columns: minmax(0, 1fr) 22rem;
  }
}

.graph-stage {
  position: relative;
  height: max(26rem, calc(100vh - 22rem));
  overflow: hidden;
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
  cursor: grab;
  touch-action: none;
  user-select: none;
}

.graph-svg {
  display: block;
  width: 100%;
  height: 100%;
}

/* Full screen: the graph over the whole window, the details beside it or floating over it. */
.graph-full {
  position: fixed;
  inset: 0;
  z-index: 40;
  padding: var(--space-3);
  background: var(--color-page);
}

.graph-full .graph-body {
  flex: 1;
  min-height: 0;
}

.graph-full .graph-stage {
  height: 100%;
}

.graph-panel {
  position: relative;
  max-height: calc(100vh - 12rem);
  overflow: auto;
}

.graph-full .graph-panel {
  max-height: 100%;
}

/* Narrow full screen: the details are a sheet below the graph, which keeps the larger part
   (issue #66: floating over it, they hid the whole graph on a phone). */
@media (max-width: 1023.98px) {
  .graph-full .graph-body {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }

  .graph-full .graph-stage {
    flex: 1 1 0;
    height: auto;
    min-height: 12rem;
  }

  .graph-full .graph-panel {
    flex: none;
    max-height: 45%;
  }
}

.graph-panel-subtitle {
  margin: var(--space-2) 0 0;
  font-size: var(--text-md);
}

.graph-panel-nets {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.graph-panel-nets li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-2);
}

.graph-color {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin-top: var(--space-2);
}

.graph-color-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

/* The drawing. Lines, borders and dots have 3:1 against the page (WCAG 1.4.11). */
.g-frame {
  fill: var(--color-surface-sunken);
  stroke: var(--color-line-control);
  stroke-width: 1.5;
}

.g-frame-title {
  fill: var(--color-text);
  font-size: 13px;
  font-weight: 700;
}

.g-box {
  fill: var(--color-surface);
  stroke-width: 1.5;
}

.g-box-gate {
  fill: var(--color-blue-tint);
  stroke-dasharray: 2 4;
}

.g-box-sub {
  stroke-dasharray: 6 4;
}

.g-box-text,
.g-border-text,
.g-node-text {
  font-size: 12px;
  font-weight: 600;
}

.g-box-text {
  fill: var(--color-text);
}

.g-subnet {
  fill: var(--color-text-muted);
  font-size: 10px;
}

.g-border rect {
  stroke-width: 2;
  stroke-dasharray: 6 4;
}

.g-link {
  fill: none;
  stroke-width: 2;
}

.g-link-secondary {
  stroke-dasharray: 7 4;
}

.g-link-node {
  stroke-dasharray: 2 3;
}

.g-link-shares {
  stroke-dasharray: 1 3;
  stroke-linecap: round;
}

.g-link-internet {
  stroke: var(--color-blue);
}

.g-link-internet.forwarded,
.g-cloud-shape.forwarded {
  stroke-dasharray: 6 4;
}

.g-cloud-shape {
  fill: var(--color-blue-tint);
  stroke: var(--color-blue);
  stroke-width: 1.8;
}

.g-cloud-icon {
  color: var(--color-blue-text);
}

.g-cloud-text {
  fill: var(--color-blue-text);
  font-size: 14px;
  font-weight: 700;
}

.g-card-hatch {
  pointer-events: none;
}

.g-hatch-far {
  fill: var(--color-red);
  fill-opacity: 0.28;
}

.g-hatch-near {
  fill: var(--color-amber);
  fill-opacity: 0.35;
}

.g-swatch-hatch-far,
.g-swatch-hatch-near {
  stroke: var(--color-line-control);
}

.g-mark-ok {
  color: var(--color-green-text);
}

.g-mark-warn {
  color: var(--color-amber-text);
}

.g-mark-error {
  color: var(--color-red-text);
}

.g-mark-quiet,
.g-mark-info {
  color: var(--color-grey-text);
}

.g-link.dim,
.g-card.dim {
  opacity: 0.18;
}

.g-card-rect {
  fill: var(--color-surface);
  stroke: var(--color-line-control);
  stroke-width: 1.5;
}

.g-card.selected .g-card-rect {
  stroke: var(--color-navy);
  stroke-width: 3;
}

.g-card-name {
  fill: var(--color-text);
  font-size: 13px;
  font-weight: 700;
}

.g-card-meta {
  fill: var(--color-text-muted);
  font-size: 11px;
}

.g-state-ok {
  fill: var(--color-green-text);
}

.g-state-warn {
  fill: var(--color-amber-text);
}

.g-state-error {
  fill: var(--color-red-text);
}

.g-state-muted {
  fill: var(--color-grey-text);
}

.g-chip-text {
  font-size: 11px;
  font-weight: 600;
}

.g-link-label {
  font-size: 10px;
  font-weight: 700;
  paint-order: stroke;
  stroke: var(--color-surface);
  stroke-width: 3px;
}

.graph-svg [role='button'] {
  cursor: pointer;
}

.graph-svg [role='button']:focus-visible {
  outline: 3px solid var(--color-focus);
}
</style>
