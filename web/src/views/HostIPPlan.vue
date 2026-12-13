<script setup lang="ts">
// IP plan of a host (prompt 2.1, D-95, D-96): the hub networks by service number, the grid of
// the stack range, the way away from the old flat network, the forbidden ranges and a planner
// for the networks of a new service. The checks of the plan come as findings in A4.3 (D-94).
import { computed, onBeforeUnmount, onMounted, reactive, ref, useId, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { composeSnippet, connectCommands, numberFor, plan, randomULA, SERVICE, stackPlan } from '../ipplan'
import { getIPPlan, type IPPlanPage, type PurposeInfo } from '../view'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<IPPlanPage | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    page.value = await getIPPlan(host.value)
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(host, () => {
  page.value = null
  void load()
})

const purposeOf = (name: string): PurposeInfo | undefined => page.value?.purposes.find((p) => p.name === name)
const cellsOf = (row: IPPlanPage['rows'][number], purpose: string) => row.cells.filter((c) => c.purpose === purpose)

// Planner
const planner = reactive({ service: '', chosen: [] as string[] })
watch(
  () => page.value?.purposes,
  (ps) => {
    if (ps && planner.chosen.length === 0) {
      planner.chosen = ps.map((p) => p.name)
    }
  },
)
const planned = computed(() => (page.value && planner.service ? plan(page.value, planner.service, planner.chosen) : []))
const plannedNumber = computed(() => (page.value && planner.service ? numberFor(page.value, planner.service) : 0))
// A new random IPv6 ULA for every service typed in (D-95).
const ula = ref(randomULA())
watch(
  () => planner.service,
  () => (ula.value = randomULA()),
)
const stack = computed(() => (page.value && plannedNumber.value > 0 ? stackPlan(page.value, planner.service, ula.value) : null))
const snippet = computed(() => composeSnippet(planner.service, planned.value, stack.value))
const commands = computed(() => connectCommands(planned.value))
const copied = ref<'' | 'snippet' | 'commands'>('')
async function copy(which: 'snippet' | 'commands') {
  try {
    await navigator.clipboard.writeText(which === 'snippet' ? snippet.value : commands.value)
    copied.value = which
    setTimeout(() => (copied.value = ''), 2000)
  } catch {
    copied.value = ''
  }
}

// Stack grid: one cell per /24.
const gridCells = computed(() => {
  const g = page.value?.stack
  if (!g) {
    return []
  }
  const used = new Map(g.used.map((u) => [u.index, u]))
  const reserved = new Set(g.reserved)
  return Array.from({ length: g.cells }, (_, i) => {
    const u = used.get(i)
    const nets = u?.networks ?? []
    const more = u?.more ? [t('ipPlan.moreNetworks', { count: u.more })] : []
    const state = reserved.has(i) ? t('ipPlan.reserved') : t('ipPlan.free')
    return {
      index: i,
      count: nets.length + (u?.more ?? 0),
      reserved: reserved.has(i),
      title: [...nets.map((n) => `${n.name} ${n.subnet}`), ...more].join('\n') || state,
      text: [...nets.map((n) => n.name), ...more].join(', ') || state,
    }
  })
})
</script>

<template>
  <section class="ip-plan">
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <template v-if="page">
      <p
        v-if="page.purposes.length === 0 && !page.stack && !page.legacy && page.forbidden_cidrs.length === 0"
        class="hint"
      >
        {{ t('ipPlan.empty') }}
        <RouterLink to="/settings/ip-plan">
          {{ t('ipSettings.title') }}
        </RouterLink>
      </p>

      <section v-if="page.purposes.length">
        <h2>{{ t('ipPlan.hubTitle') }}</h2>
        <ul class="purpose-legend">
          <li
            v-for="p in page.purposes"
            :key="p.name"
          >
            <span
              class="chip"
              :style="{ background: p.color, color: p.text_color }"
            >{{ p.label || p.name }}</span>
            <code>{{ p.cidr }}</code>
            <span class="muted">{{ t('ipPlan.pattern', { pattern: p.pattern }) }}</span>
            <span
              v-if="p.hub"
              class="muted"
            >· {{ t('ipPlan.hub', { hub: p.hub }) }}</span>
          </li>
        </ul>
        <p class="hint">
          {{ t('ipPlan.numbers', { next: page.next_number || '–', max: page.max_number }) }}
        </p>
        <p
          v-if="page.rows.length === 0"
          class="hint"
        >
          {{ t('ipPlan.noRows') }}
        </p>
        <table
          v-else
          class="table ip-table"
        >
          <thead>
            <tr>
              <th scope="col">
                {{ t('ipPlan.number') }}
              </th>
              <th scope="col">
                {{ t('ipPlan.service') }}
              </th>
              <th
                v-for="p in page.purposes"
                :key="p.name"
                scope="col"
              >
                {{ p.label || p.name }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in page.rows"
              :key="r.number"
            >
              <th
                scope="row"
                :data-label="t('ipPlan.number')"
              >
                {{ r.number }}
              </th>
              <td :data-label="t('ipPlan.service')">
                {{ r.service || '–' }}
              </td>
              <td
                v-for="p in page.purposes"
                :key="p.name"
                :data-label="p.label || p.name"
              >
                <span
                  v-if="cellsOf(r, p.name).length === 0"
                  class="muted"
                >–</span>
                <div
                  v-for="c in cellsOf(r, p.name)"
                  :key="c.network"
                >
                  <span
                    class="chip"
                    :style="{ background: purposeOf(c.purpose)?.color, color: purposeOf(c.purpose)?.text_color }"
                  >{{ c.network }}</span>
                  <code class="muted"> {{ c.subnet }}</code>
                  <span
                    v-if="!c.service"
                    class="tag tag-warn"
                  >{{ t('ipPlan.offPattern') }}</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>

        <section class="card planner">
          <h3>{{ t('ipPlan.plannerTitle') }}</h3>
          <p class="hint">
            {{ t('ipPlan.plannerHint') }}
          </p>
          <label :for="`${id}-service`">{{ t('ipPlan.service') }}</label>
          <input
            :id="`${id}-service`"
            v-model.trim="planner.service"
            type="text"
            autocomplete="off"
            spellcheck="false"
            :placeholder="t('ipPlan.serviceExample')"
          >
          <p
            v-if="planner.service && !SERVICE.test(planner.service)"
            class="hint tag-error"
          >
            {{ t('ipPlan.serviceInvalid') }}
          </p>
          <fieldset>
            <legend>{{ t('ipPlan.purposes') }}</legend>
            <label
              v-for="p in page.purposes"
              :key="p.name"
              class="check"
            >
              <input
                v-model="planner.chosen"
                type="checkbox"
                :value="p.name"
              > {{ p.label || p.name }}
            </label>
          </fieldset>
          <template v-if="planned.length">
            <p>
              {{ page.service_numbers[planner.service] ? t('ipPlan.hasNumber', { number: plannedNumber }) : t('ipPlan.newNumber', { number: plannedNumber }) }}
            </p>
            <ul class="planned">
              <li
                v-for="n in planned"
                :key="n.name"
                :class="{ preview: !n.exists }"
              >
                <span
                  class="chip"
                  :class="{ dashed: !n.exists }"
                  :style="n.exists ? { background: purposeOf(n.purpose)?.color, color: purposeOf(n.purpose)?.text_color } : { borderColor: purposeOf(n.purpose)?.color }"
                >{{ n.name }}</span>
                <code v-if="n.subnet"> {{ n.subnet }}</code>
                <span
                  v-if="n.exists"
                  class="muted"
                > · {{ t('ipPlan.exists') }}</span>
                <span
                  v-else-if="!n.subnet"
                  class="tag tag-warn"
                > {{ t('ipPlan.noRoom') }}</span>
              </li>
              <li v-if="stack">
                <span class="chip dashed">{{ `${planner.service}_default` }}</span>
                <code>{{ stack.subnet }}</code>
                <code>{{ stack.ula }}</code>
                <span class="muted">· {{ t('ipPlan.stackNetwork') }}</span>
              </li>
            </ul>
            <template v-if="snippet">
              <pre class="code">{{ snippet }}</pre>
              <button
                type="button"
                class="secondary"
                @click="copy('snippet')"
              >
                {{ copied === 'snippet' ? t('ipPlan.copied') : t('ipPlan.copy') }}
              </button>
            </template>
            <template v-if="commands">
              <h4>{{ t('ipPlan.commandsTitle') }}</h4>
              <p class="hint">
                {{ t('ipPlan.commandsHint') }}
              </p>
              <pre class="code">{{ commands }}</pre>
              <button
                type="button"
                class="secondary"
                @click="copy('commands')"
              >
                {{ copied === 'commands' ? t('ipPlan.copied') : t('ipPlan.copyCommands') }}
              </button>
            </template>
          </template>
          <p
            v-else-if="planner.service && SERVICE.test(planner.service) && plannedNumber < 1"
            class="hint tag-warn"
          >
            {{ t('ipPlan.full') }}
          </p>
        </section>
      </section>

      <section v-if="page.stack">
        <h2>{{ t('ipPlan.stackTitle', { cidr: page.stack.cidr }) }}</h2>
        <p class="hint">
          {{ t('ipPlan.stackHint', { used: formatNumber(page.stack.used.length, locale), cells: formatNumber(page.stack.cells, locale) }) }}
          <template v-if="page.stack.next_free">
            {{ t('ipPlan.nextFree', { cidr: page.stack.next_free }) }}
          </template>
        </p>
        <ol
          class="stack-grid"
          :aria-label="t('ipPlan.stackTitle', { cidr: page.stack.cidr })"
        >
          <li
            v-for="c in gridCells"
            :key="c.index"
            :class="{ used: c.count, reserved: c.reserved, clash: c.count > 1 }"
            :title="c.title"
          >
            <span class="visually-hidden">{{ c.index }}: {{ c.text }}</span>
          </li>
        </ol>
        <ul class="legend">
          <li><span class="grid-swatch used" /> {{ t('ipPlan.used') }}</li>
          <li><span class="grid-swatch reserved" /> {{ t('ipPlan.reserved') }}</li>
          <li><span class="grid-swatch clash" /> {{ t('ipPlan.clash') }}</li>
          <li><span class="grid-swatch" /> {{ t('ipPlan.free') }}</li>
        </ul>
      </section>

      <section v-if="page.legacy">
        <h2>{{ t('ipPlan.legacyTitle', { network: page.legacy.network }) }}</h2>
        <p>{{ t('ipPlan.legacyProgress', { percent: page.legacy.percent, done: page.legacy.done.length, total: page.legacy.done.length + page.legacy.open.length }) }}</p>
        <progress
          max="100"
          :value="page.legacy.percent"
          :aria-label="t('ipPlan.legacyTitle', { network: page.legacy.network })"
        />
        <details v-if="page.legacy.open.length">
          <summary>{{ t('ipPlan.legacyOpen', { count: page.legacy.open.length }) }}</summary>
          <ul>
            <li
              v-for="c in page.legacy.open"
              :key="c"
            >
              {{ c }}
            </li>
          </ul>
        </details>
        <details v-if="page.legacy.done.length">
          <summary>{{ t('ipPlan.legacyDone', { count: page.legacy.done.length }) }}</summary>
          <ul>
            <li
              v-for="c in page.legacy.done"
              :key="c"
            >
              {{ c }}
            </li>
          </ul>
        </details>
      </section>

      <section v-if="page.forbidden_cidrs.length">
        <h2>{{ t('ipPlan.forbiddenTitle') }}</h2>
        <ul>
          <li
            v-for="f in page.forbidden_cidrs"
            :key="f"
          >
            <code>{{ f }}</code>
          </li>
        </ul>
      </section>
    </template>
  </section>
</template>
