<script setup lang="ts">
// Graph of one host (prompt 2.1, 9, D-79, D-101): containers as cards in their stacks, hub
// networks as boxes, borders or lines, drawn as SVG from the layout of graph.ts. Drag to move,
// wheel or two fingers to zoom. Below 640 px the graph is a list; a button opens the graph
// full screen. The colour of a network is changed here (6.21, D-97).
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, useId, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import ColorPicker from '../components/ColorPicker.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { stateTone } from '../hosts'
import { useText } from '../i18n'
import {
  build,
  chipTop,
  CW,
  filterMatch,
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
import { getGraph, setNetworkColor, type GraphNetwork, type GraphPage } from '../view'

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
  } else if (drag) {
    const p = local(e)
    if (!moved && Math.hypot(p.x - drag.x, p.y - drag.y) < 4) {
      return
    }
    if (!moved) {
      ;(e.currentTarget as Element).setPointerCapture?.(e.pointerId)
    }
    moved = true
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
}

function focusRect(x: number, y: number, w: number, h: number) {
  const r = stage.value?.getBoundingClientRect()
  if (!r) {
    return
  }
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
    const target = l.boxes.find((b) => b.net?.name === net) ?? l.borders.find((b) => b.net.name === net) ?? l.cards.find((k) => k.c.networks.some((e) => e.network === net))
    if (target) {
      focusRect(target.x, target.y, 'w' in target ? target.w : CW, target.h)
    }
  } else if (stack) {
    const cl = l.clusters.find((c) => c.project === stack)
    if (cl) {
      focusRect(cl.x, cl.y, cl.w, cl.h)
    }
    q.value = stack
  }
}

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
watch(full, (v) => {
  document.body.classList.toggle('graph-open', v)
  void nextTick(fit)
})
onBeforeUnmount(() => document.body.classList.remove('graph-open'))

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
const stateFill: Record<string, string> = { ok: '#1d5e2c', warn: '#6b4100', error: '#8c2a12', muted: '#4a6072' }
function stateText(k: Card): string {
  const key = `containers.states.${k.c.state}`
  return te(key) ? t(key) : k.c.state
}
function cardLabel(k: Card): string {
  return t('graph.cardLabel', { name: k.c.name, state: stateText(k), networks: k.c.networks.map((e) => e.network).join(', ') || '–' })
}
const sourceText = (n: GraphNetwork) => t(`graph.source.${n.color_source}`)
function purposeName(n: GraphNetwork): string {
  const p = page.value?.purposes.find((x) => x.name === n.purpose)
  if (p) {
    return p.label || p.name
  }
  return te(`graph.kinds.${n.purpose}`) ? t(`graph.kinds.${n.purpose}`) : n.purpose
}

// The list for narrow screens: stacks with their containers.
const listGroups = computed(() =>
  (lay.value?.clusters ?? [])
    .map((cl) => ({
      key: cl.main.key,
      title: cl.project || cl.main.title || t('graph.withoutStack'),
      cards: [cl.main, ...cl.side].flatMap((b) => b.members),
      nets: [cl.main, ...cl.side].filter((b) => b.kind === 'node').map((b) => b.title),
    }))
    .filter((g) => g.cards.length || g.nets.length),
)
</script>

<template>
  <section
    class="graph-page"
    :class="{ 'graph-full': full }"
  >
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <template v-if="page && lay">
      <p
        v-if="lay.cards.length === 0"
        class="hint"
      >
        {{ t('graph.empty') }}
      </p>
      <div
        v-else
        class="graph-toolbar"
        role="toolbar"
        :aria-label="t('graph.toolbar')"
      >
        <label :for="`${id}-q`"><span class="visually-hidden">{{ t('graph.search') }}</span>
          <input
            :id="`${id}-q`"
            v-model="q"
            type="search"
            autocomplete="off"
            :placeholder="t('graph.search')"
          ></label>
        <label :for="`${id}-filter`"><span class="visually-hidden">{{ t('graph.filter') }}</span>
          <select
            :id="`${id}-filter`"
            v-model="filter"
          >
            <option
              v-for="f in ['all', 'running', 'stopped', 'unhealthy', 'ports', 'hubs']"
              :key="f"
              :value="f"
            >{{ t(`graph.filters.${f}`) }}</option>
          </select></label>
        <template v-if="showGraph">
          <button
            type="button"
            class="icon-button"
            :aria-label="t('graph.zoomIn')"
            :title="t('graph.zoomIn')"
            @click="zoomBy(1.25)"
          >
            <AppIcon name="plus" />
          </button>
          <button
            type="button"
            class="icon-button"
            :aria-label="t('graph.zoomOut')"
            :title="t('graph.zoomOut')"
            @click="zoomBy(0.8)"
          >
            <AppIcon name="minus" />
          </button>
          <button
            type="button"
            class="secondary"
            @click="fit"
          >
            {{ t('graph.fit') }}
          </button>
        </template>
        <button
          type="button"
          class="secondary"
          :aria-pressed="full"
          @click="full = !full"
        >
          <AppIcon :name="full ? 'close' : 'expand'" /> {{ full ? t('graph.closeFull') : t('graph.openFull') }}
        </button>
      </div>

      <p
        v-if="lay.dropped"
        class="banner warn"
        role="status"
      >
        <AppIcon name="warn" /> {{ t('graph.tooManyLines', { count: formatNumber(lay.dropped, locale), max: formatNumber(MAX_LINKS, locale) }) }}
      </p>
      <div
        v-if="lay.cards.length"
        class="graph-body"
      >
        <!-- Narrow screens: a list of the stacks; the graph opens full screen. -->
        <div
          v-if="!showGraph"
          class="graph-list"
        >
          <section
            v-for="g in listGroups"
            :key="g.key"
            class="card"
          >
            <h3>{{ g.title }}</h3>
            <ul>
              <li
                v-for="k in g.cards"
                :key="k.c.name"
                :class="{ dim: lit && !lit.has(k.c.name) }"
              >
                <RouterLink :to="`/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(k.c.name)}`">
                  {{ k.c.name }}
                </RouterLink>
                <span :class="`tag tag-${stateTone(k.c.state, k.c.health)}`"> {{ stateText(k) }}</span>
                <span
                  v-if="k.ports"
                  class="muted"
                > · {{ k.ports }}</span>
                <span class="chips">
                  <button
                    v-for="e in k.c.networks"
                    :key="e.network"
                    type="button"
                    class="chip"
                    :style="{ background: netByName.get(e.network)?.color, color: netByName.get(e.network)?.text_color }"
                    @click="selected = { type: 'net', name: e.network }"
                  >{{ e.network }}</button>
                </span>
              </li>
            </ul>
            <p
              v-for="n in g.nets"
              :key="n"
              class="muted"
            >
              {{ t('graph.nodeNetwork', { network: n }) }}
            </p>
          </section>
        </div>

        <div
          v-else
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
            <g :transform="`translate(${view.x} ${view.y}) scale(${view.k})`">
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
                  <text
                    :x="k.x + 10"
                    :y="k.y + 19"
                    class="g-card-name"
                  >{{ trunc(k.c.name, 30) }}</text>
                  <circle
                    :cx="k.x + 14"
                    :cy="k.y + 33"
                    r="4"
                    :fill="stateFill[stateTone(k.c.state, k.c.health)]"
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
          class="graph-panel card"
          :aria-label="t('graph.details')"
        >
          <button
            type="button"
            class="icon-button panel-close"
            :aria-label="t('common.close')"
            @click="selected = null"
          >
            <AppIcon name="close" />
          </button>
          <template v-if="selCard">
            <h3>
              <RouterLink :to="`/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(selCard.c.name)}`">
                {{ selCard.c.name }}
              </RouterLink>
            </h3>
            <dl class="facts">
              <dt>{{ t('graph.state') }}</dt>
              <dd><span :class="`tag tag-${stateTone(selCard.c.state, selCard.c.health)}`">{{ stateText(selCard) }}</span></dd>
              <dt>{{ t('graph.image') }}</dt>
              <dd><code>{{ selCard.c.image }}</code></dd>
              <template v-if="selCard.c.project">
                <dt>{{ t('graph.stack') }}</dt>
                <dd>{{ selCard.c.project }}<span v-if="selCard.c.service"> · {{ selCard.c.service }}</span></dd>
              </template>
              <template v-if="selCard.c.role">
                <dt>{{ t('graph.role') }}</dt>
                <dd>{{ t(`graph.roles.${selCard.c.role}`) }}</dd>
              </template>
              <template v-if="selCard.ports">
                <dt>{{ t('graph.ports') }}</dt>
                <dd>{{ selCard.ports }}</dd>
              </template>
              <template v-if="selCard.c.shares">
                <dt>{{ t('graph.shares') }}</dt>
                <dd>{{ selCard.c.shares }}</dd>
              </template>
            </dl>
            <h4>{{ t('graph.networks') }}</h4>
            <ul class="panel-nets">
              <li
                v-for="e in selCard.c.networks"
                :key="e.network"
              >
                <button
                  type="button"
                  class="chip"
                  :style="{ background: netByName.get(e.network)?.color, color: netByName.get(e.network)?.text_color }"
                  @click="selected = { type: 'net', name: e.network }"
                >
                  {{ e.network }}
                </button>
                <code
                  v-if="e.ipv4 || e.ipv6"
                  class="muted"
                > {{ [e.ipv4, e.ipv6].filter(Boolean).join(' ') }}</code>
              </li>
            </ul>
          </template>
          <template v-else-if="selNet">
            <h3>
              <span
                class="chip"
                :style="{ background: selNet.color, color: selNet.text_color }"
              >{{ selNet.name }}</span>
            </h3>
            <dl class="facts">
              <dt>{{ t('graph.purpose') }}</dt>
              <dd>{{ purposeName(selNet) }}</dd>
              <template v-if="selNet.subnets.length">
                <dt>{{ t('graph.subnets') }}</dt>
                <dd><code>{{ selNet.subnets.join(' · ') }}</code></dd>
              </template>
              <template v-if="selNet.hub">
                <dt>{{ t('graph.hub') }}</dt>
                <dd>{{ selNet.hub }}</dd>
              </template>
              <dt>{{ t('graph.members') }}</dt>
              <dd>{{ selNet.members.join(', ') || '–' }}</dd>
              <dt>{{ t('graph.colorSource') }}</dt>
              <dd>{{ sourceText(selNet) }}</dd>
            </dl>
            <form @submit.prevent="saveColor(color.value)">
              <ColorPicker
                v-model="color.value"
                :palette="page.palette"
                :label="t('graph.color')"
                :auto-label="t('graph.colorAuto')"
              />
              <fieldset class="scope">
                <legend>{{ t('graph.scope') }}</legend>
                <label class="check"><input
                  v-model="color.scope"
                  type="radio"
                  value="global"
                > {{ t('graph.scopeGlobal') }}</label>
                <label class="check"><input
                  v-model="color.scope"
                  type="radio"
                  value="host"
                > {{ t('graph.scopeHost', { host }) }}</label>
              </fieldset>
              <p
                v-if="color.error"
                class="error"
                role="alert"
              >
                {{ errorText(color.error, t, te, locale) }}
              </p>
              <p
                v-if="color.near"
                class="banner warn"
                role="status"
              >
                <AppIcon name="warn" /> {{ t('colors.nearProtection') }}
              </p>
              <p
                v-else-if="color.saved"
                class="tag-ok"
                role="status"
              >
                {{ t('graph.colorSaved') }}
              </p>
              <div class="actions start">
                <button
                  type="submit"
                  :disabled="color.busy || !color.value"
                >
                  {{ t('graph.saveColor') }}
                </button>
                <button
                  type="button"
                  class="secondary"
                  :disabled="color.busy"
                  @click="saveColor('')"
                >
                  {{ t('graph.resetColor') }}
                </button>
              </div>
            </form>
          </template>
        </aside>
      </div>
    </template>
  </section>
</template>
