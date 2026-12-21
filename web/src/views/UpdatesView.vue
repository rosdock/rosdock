<script setup lang="ts">
// Image updates (stage A4.4, D-129): every container grouped by its stack (D-139) or by its
// image, those that need an action first; the state of the checks with "Check now". A filter
// shows updates, upgrades or images without an update for a long time; the numbers above are
// links to their filter. Each stack and each image with an update opens a window with its
// command, and each can be checked at once, with the same two symbols (D-141, D-142). The
// filters stand in the address, so the numbers of a host link to its updates.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { debounce } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import RowActions from '../components/RowActions.vue'
import StackHead from '../components/StackHead.vue'
import TimeText from '../components/TimeText.vue'
import TriggerMark from '../components/TriggerMark.vue'
import UpdateState from '../components/UpdateState.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCommandDialog, { type CommandDialogHandle, type Way } from '../components/ui/UiCommandDialog.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiExternalLink from '../components/ui/UiExternalLink.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiIconButton from '../components/ui/UiIconButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiStat from '../components/ui/UiStat.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTip from '../components/ui/UiTip.vue'
import { on } from '../events'
import { errorText, formatAgo, formatNumber, formatTime } from '../format'
import { useText } from '../i18n'
import { resolveZone, serverZone, zoneMode } from '../timezone'
import {
  checkedOf,
  checkNow,
  filterStacks,
  getUpdates,
  rank,
  refsOf,
  shortRef,
  shown,
  stackParts,
  STATES,
  type ImageCommand,
  type StackPart,
  type UpdateContainer,
  type UpdateGroup,
  type UpdatesPage,
  type UpdateStack,
} from '../updates'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const n = (v: number) => formatNumber(v, locale.value)

const FILTERS = ['show', 'stacks', 'host'] as const
type Filter = (typeof FILTERS)[number]
const fromQuery = () => Object.fromEntries(FILTERS.map((k) => [k, typeof route.query[k] === 'string' ? route.query[k] : ''])) as Record<Filter, string>

const form = reactive(fromQuery())
const page = ref<UpdatesPage | null>(null)
const error = ref<unknown>(null)
const checkError = ref<unknown>(null)
const checking = ref(false)
const dialog = ref<CommandDialogHandle>()

let seq = 0
async function load() {
  const s = ++seq
  try {
    const p = await getUpdates()
    if (s === seq) {
      page.value = p
      error.value = null
    }
  } catch (e) {
    if (s === seq) {
      error.value = e
    }
  }
}

watch(form, () => {
  const query = Object.fromEntries(FILTERS.filter((k) => form[k]).map((k) => [k, form[k]]))
  void router.replace({ query })
})
watch(
  () => route.query,
  () => {
    if (route.name === 'updates') {
      Object.assign(form, fromQuery())
    }
  },
)

const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  offs.push(on('updates', later), on('host', later))
})
onBeforeUnmount(() => offs.forEach((off) => off()))

/** The clock of the button "Check now": how long ago the last check was. */
const now = ref(Date.now())
const ticking = setInterval(() => (now.value = Date.now()), 20_000)
onBeforeUnmount(() => clearInterval(ticking))

async function check() {
  checking.value = true
  checkError.value = null
  try {
    await checkNow()
    await load()
  } catch (e) {
    checkError.value = e
  } finally {
    checking.value = false
  }
}

const meta = computed(() => page.value?.meta)
/** "No update for a long time" is on: stale_after_days above 0. */
const staleDays = computed(() => meta.value?.settings.stale_after_days ?? 0)

/** The stack view (on by default); off groups by image. */
const byStack = computed({
  get: () => form.stacks !== 'off',
  set: (on: boolean) => (form.stacks = on ? '' : 'off'),
})

/** The groups of the filter: on one host only its containers, and the state among them. */
/** A group with its stacks; only: its one command, several: more than one. */
interface GroupRow extends UpdateGroup {
  parts: StackPart[]
  only?: ImageCommand
  several: boolean
}
const groups = computed<GroupRow[]>(() => {
  const out: GroupRow[] = []
  for (const g of page.value?.groups ?? []) {
    const containers = g.containers.filter((c) => (!form.host || c.host === form.host) && shown(c, form.show))
    if (!containers.length) {
      continue
    }
    const state = containers.reduce((s, c) => (rank(c.update.state) < rank(s) ? c.update.state : s), containers[0]?.update.state ?? 'none')
    const parts = stackParts({ ...g, containers })
    const commands = parts.flatMap((p) => p.commands)
    out.push({ ...g, containers, state, parts, only: commands.length === 1 ? commands[0] : undefined, several: commands.length > 1 })
  }
  return out
})
const total = computed(() => (page.value?.groups ?? []).length)

const stackKey = (host: string, project?: string) => `${host}/${project ?? ''}`
/** The stacks of the filter (D-139), as rows of one table grouped by stack. */
const stacks = computed(() => filterStacks(page.value?.stacks ?? [], form.host, form.show))
const stackRows = computed(() => stacks.value.flatMap(({ stack }) => stack.containers))
/** A stack by its key, as the server sent it (all its containers), and how many the filter left out. */
const stackInfo = computed(() => {
  const all = new Map((page.value?.stacks ?? []).map((st) => [stackKey(st.host, st.project), st]))
  return new Map(stacks.value.map(({ stack, hidden }) => [stackKey(stack.host, stack.project), { stack: all.get(stackKey(stack.host, stack.project)) ?? stack, hidden }]))
})
const groupOf = (c: UpdateContainer) => stackKey(c.host, c.project)
const stackName = (c: UpdateContainer) => c.project || t('updates.stacks.none')
const partName = (p: Pick<StackPart, 'host' | 'project'>) => (p.project ? t('updates.stacks.on', { project: p.project, host: p.host }) : t('updates.stacks.loose', { host: p.host }))
const infoOf = (c: UpdateContainer | undefined) => (c ? stackInfo.value.get(groupOf(c)) : undefined)
const hostLink = (host: string) => `/hosts/${encodeURIComponent(host)}`
const containerLink = (host: string, name: string) => `${hostLink(host)}/containers/${encodeURIComponent(name)}`

/** The references waiting for a check asked by hand. */
const asked = computed(() => new Set(meta.value?.asked ?? []))
const waiting = (refs: string[]) => refs.some((r) => asked.value.has(r))

/** The changelog of an image group: that of its first container that has one. */
const groupChangelog = (g: UpdateGroup) => g.containers.find((c) => c.update.changelog)?.update.changelog

/** A stack with an update or a pulled image of a container without a command: the page says why. */
const needsCommand = (st: UpdateStack) => st.containers.some((c) => (c.update.state === 'update' || c.update.state === 'moved') && !c.command)

/**
 * explain is what the command window says about a command: what the fixed Compose command
 * does, or where a command of one's own comes from (D-141). One from a label was set by
 * whoever started the container, so the window asks to read it first.
 */
function explain(c: Shown, text: string) {
  if (c.command_from === 'rule' || c.command_from === 'host') {
    return { copied: t('updates.run.copiedOwn'), text: t(c.command_from === 'rule' ? 'updates.run.fromRule' : 'updates.run.fromHost') }
  }
  if (c.command_from === 'label') {
    return { copied: t('updates.run.copiedOwn'), text: t('updates.run.fromLabel'), warning: t('updates.run.labelWarning') }
  }
  const hint = t('updates.commands.upgrade')
  if (c.command_there) {
    return { copied: t('updates.run.copiedSSH', { host: c.host }), text, hint }
  }
  return { copied: t('updates.run.copied', { host: c.host }), text: accessOf(c.host) ? text : `${text} ${t('updates.run.accessTip')}`, hint }
}

type Shown = Pick<ImageCommand, 'host' | 'command' | 'command_from' | 'command_there'>
const accessOf = (host: string) => page.value?.access?.[host]

/** connect are the ways to the host that its page names (D-145), with the command to paste there. */
function connect(c: Shown) {
  const a = accessOf(c.host)
  const ways: Way[] = [
    ...(a?.ssh_link ? [{ label: t('updates.run.openSSH'), icon: 'terminal' as const, href: a.ssh_link }] : []),
    ...(a?.url ? [{ label: t('updates.run.openPage'), icon: 'external' as const, href: a.url, newTab: true }] : []),
  ]
  if (!ways.length) {
    return undefined
  }
  return {
    intro: t('updates.run.connect'),
    ways,
    command: c.command_there ?? c.command,
    copied: t('updates.run.connected', { host: c.host }),
    hint: a?.ssh_link ? t('updates.run.connectHint') : undefined,
  }
}

function openStack(st: UpdateStack) {
  if (!st.command) {
    return
  }
  void dialog.value?.open({
    title: t('updates.run.stackTitle', { project: st.project ?? '' }),
    command: st.command,
    ...explain({ ...st, command: st.command }, t('updates.run.stackText')),
    connect: connect({ ...st, command: st.command }),
  })
}

/** The title of the command for an image; with several stacks the button also names its own. */
function commandTitle(image: string, cmd: ImageCommand, part?: StackPart): string {
  const title = cmd.stack ? t('updates.run.stackTitle', { project: cmd.project ?? '' }) : t('updates.run.imageTitle', { image: shortRef(image) })
  return part ? `${title} · ${partName(part)}` : title
}

/** The command for one image in one stack, or for its whole stack when the stack has its own. */
function openImage(image: string, cmd: Pick<ImageCommand, 'host' | 'project' | 'command' | 'command_from' | 'command_there' | 'containers' | 'stack'>) {
  const names = new Intl.ListFormat(locale.value, { type: 'conjunction' }).format(cmd.containers)
  void dialog.value?.open({
    title: commandTitle(image, cmd),
    command: cmd.command,
    ...explain(cmd, t('updates.run.imageText', { names })),
    connect: connect(cmd),
  })
}

const hosts = computed(() => [...new Set((page.value?.groups ?? []).flatMap((g) => g.containers.map((c) => c.host)))].sort())
const showOptions = computed<Option[]>(() => [
  { value: '', label: t('updates.show.action') },
  { value: 'update', label: t('updates.show.update') },
  { value: 'newer', label: t('updates.show.newer') },
  ...(staleDays.value > 0 || form.show === 'stale' ? [{ value: 'stale', label: t('updates.show.stale') }] : []),
  { value: 'all', label: t('updates.show.all') },
])
const hostOptions = computed<Option[]>(() => {
  const all = form.host && !hosts.value.includes(form.host) ? [...hosts.value, form.host] : hosts.value
  return [{ value: '', label: t('list.all') }, ...all.map((h) => ({ value: h, label: h }))]
})
/** The filter in words above the list; nothing for all. */
const listMeta = computed(() => {
  const key = `updates.listMeta.${form.show || 'action'}`
  return te(key) ? t(key) : ''
})
/** The empty list says what the filter looked for. */
const noneKey = computed(() => (['update', 'newer', 'stale'].includes(form.show) ? form.show : 'action'))
/** The address of the page with another filter, the others kept: the numbers link there. */
const withShow = (show: string) => ({ query: { ...route.query, show } })

const columns = computed<Column[]>(() => [
  { key: 'image', label: t('updates.image'), mono: true, wrap: true },
  { key: 'state', label: t('updates.state'), wrap: true },
  { key: 'containers', label: t('updates.containers'), wrap: true },
  { key: 'checked', label: t('updates.checked') },
  { key: 'actions', label: t('updates.actions'), hideLabel: true, action: true },
])
const stackColumns = computed<Column[]>(() => [
  { key: 'name', label: t('updates.stacks.container'), wrap: true },
  { key: 'image', label: t('updates.image'), mono: true, wrap: true },
  { key: 'state', label: t('updates.state'), wrap: true },
  { key: 'actions', label: t('updates.actions'), hideLabel: true, action: true },
])

/** How far a running check is. */
const progress = computed(() => (meta.value?.running ? t('updates.meta.running', { done: n(meta.value.done), total: n(meta.value.total) }) : ''))

/** The second line of "Check now": how far the check is, or when the last one ended. */
const checkState = computed(() => {
  const m = meta.value
  if (m?.running) {
    return progress.value
  }
  if (!m?.finished) {
    return t('updates.checkedNever')
  }
  // The clock ticks every 20 seconds: a check that has just ended is not in the future.
  const at = Math.max(now.value, Date.parse(m.finished))
  return at - Date.parse(m.finished) < 60_000 ? t('updates.checkOne.recent') : t('updates.checkedAgo', { ago: formatAgo(m.finished, at, locale.value) })
})
const checkedAt = computed(() => {
  const zone = resolveZone(zoneMode.value, serverZone.value, undefined)
  return meta.value?.finished ? t('updates.checkedAt', { time: formatTime(meta.value.finished, locale.value, zone.timeZone) }) : t('updates.checkedNever')
})

/** The states with their explanation, for "What do the states mean?". */
const legend = computed(() => STATES.filter((s) => te(`updates.states.${s}.text`)))
</script>

<template>
  <section class="page updates">
    <UiPageHeader :title="t('updates.title')">
      {{ t('updates.intro') }}
    </UiPageHeader>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>

    <template v-if="page && meta">
      <UiBox :title="t('updates.meta.title')">
        <div class="updates-meta">
          <UiNotice
            v-if="!meta.enabled"
            tone="info"
          >
            {{ t('updates.meta.off') }}
            <RouterLink to="/settings/registries">
              {{ t('updates.meta.offLink') }}
            </RouterLink>
          </UiNotice>
          <dl
            v-else
            class="updates-times"
          >
            <div>
              <dt>{{ t('updates.meta.last') }}</dt>
              <dd>
                <TimeText
                  v-if="meta.finished"
                  :iso="meta.finished"
                />
                <span v-else>{{ t('updates.meta.never') }}</span>
              </dd>
            </div>
            <div v-if="meta.trigger">
              <dt>{{ t('audit.trigger') }}</dt>
              <dd>
                <TriggerMark
                  v-if="meta.trigger === 'schedule'"
                  trigger="auto"
                >
                  {{ t('updates.meta.schedule', { hours: meta.settings.check_interval_hours }) }}
                </TriggerMark>
                <TriggerMark
                  v-else
                  trigger="person"
                />
              </dd>
            </div>
            <div v-if="meta.next && !meta.running">
              <dt>{{ t('updates.meta.next') }}</dt>
              <dd>
                <TimeText :iso="meta.next" />
              </dd>
            </div>
            <div v-if="meta.queue">
              <dt>{{ t('updates.meta.queue') }}</dt>
              <dd>{{ t('updates.meta.queued', { count: meta.queue }) }}</dd>
            </div>
          </dl>
          <div class="updates-actions">
            <UiTip
              v-if="meta.enabled"
              :text="checkedAt"
              :focusable="false"
            >
              <UiButton
                icon="refresh"
                :busy="checking || meta.running"
                @click="check"
              >
                <span class="updates-check">
                  <span>{{ t('updates.checkNow') }}</span>
                  <span class="updates-check-state">{{ checkState }}</span>
                </span>
              </UiButton>
            </UiTip>
            <span
              class="visually-hidden"
              role="status"
            >{{ progress }}</span>
          </div>
          <p class="quiet updates-hint">
            {{ t('updates.meta.hint') }}
          </p>
          <UiNotice
            v-if="checkError"
            tone="error"
            role="alert"
          >
            {{ errorText(checkError, t, te, locale) }}
          </UiNotice>
        </div>
      </UiBox>

      <div class="updates-stats">
        <UiStat
          icon="refresh"
          :tone="page.counts.update ? 'amber' : 'green'"
          :value="n(page.counts.update)"
          :label="t('updates.counts.update')"
          :to="withShow('update')"
        />
        <UiStat
          icon="arrowRight"
          tone="blue"
          :value="n(page.counts.newer)"
          :label="t('updates.counts.newer')"
          :to="withShow('newer')"
        />
        <UiStat
          v-if="page.counts.moved"
          icon="refresh"
          tone="amber"
          :value="n(page.counts.moved)"
          :label="t('updates.counts.moved')"
          :to="withShow('update')"
        />
        <UiStat
          v-if="staleDays > 0"
          icon="clock"
          tone="grey"
          :value="n(page.counts.stale ?? 0)"
          :label="t('updates.counts.stale')"
          :to="withShow('stale')"
        />
      </div>
      <p class="updates-links">
        <RouterLink to="/updates/images">
          {{ t('updates.allImages') }}
        </RouterLink>
        <RouterLink to="/settings/registries">
          {{ t('updates.settingsLink') }}
        </RouterLink>
      </p>

      <UiBox
        flush
        :title="byStack ? t('updates.listTitleStacks') : t('updates.listTitle')"
        :meta="listMeta"
      >
        <UiFilterBar
          inset
          role="search"
          :aria-label="t('updates.filters')"
        >
          <UiSelectField
            v-model="form.show"
            :label="t('updates.show.label')"
            :options="showOptions"
          />
          <UiSelectField
            v-if="hostOptions.length > 2 || form.host"
            v-model="form.host"
            :label="t('updates.host')"
            :options="hostOptions"
          />
          <UiCheck
            v-model="byStack"
            :label="t('updates.stackView')"
          />
        </UiFilterBar>
        <UiTable
          v-if="byStack && stackRows.length"
          :columns="stackColumns"
          :rows="stackRows"
          :row-key="(c) => `${c.host}/${c.id}`"
          :caption="t('updates.listTitleStacks')"
          :group="groupOf"
          :group-label="stackName"
        >
          <template #group="{ row }">
            <StackHead
              v-if="infoOf(row)"
              :name="stackName(row)"
            >
              <span class="quiet">
                {{ t('updates.stacks.host') }}:
                <RouterLink :to="hostLink(row.host)">{{ row.host }}</RouterLink>
              </span>
              <UpdateState :status="{ state: infoOf(row)?.stack.state ?? 'none' }" />
              <span
                v-if="infoOf(row)?.hidden"
                class="quiet"
              >{{ t('updates.stacks.hidden', { count: infoOf(row)?.hidden ?? 0 }) }}</span>
              <UiTip
                v-if="!infoOf(row)!.stack.command && needsCommand(infoOf(row)!.stack)"
                :text="infoOf(row)!.stack.project ? t('updates.run.noneStack') : t('updates.run.noneLoose')"
              >
                <span class="quiet updates-no-command">
                  <AppIcon name="help" />{{ t('updates.run.none') }}
                </span>
              </UiTip>
              <template #actions>
                <RowActions
                  :run="infoOf(row)?.stack.command ? t('updates.run.stackTitle', { project: row.project ?? '' }) : undefined"
                  :refs="meta.enabled ? refsOf(infoOf(row)!.stack.containers) : []"
                  :waiting="waiting(refsOf(infoOf(row)!.stack.containers))"
                  :check="t('updates.checkOne.stack', { stack: stackName(row) })"
                  :checked="checkedOf(infoOf(row)!.stack.containers)"
                  @run="openStack(infoOf(row)!.stack)"
                />
              </template>
            </StackHead>
          </template>
          <template #cell-name="{ row: c }">
            <RouterLink :to="containerLink(c.host, c.name)">
              {{ c.name }}
            </RouterLink>
          </template>
          <template #cell-image="{ row: c }">
            {{ shortRef(c.image) }}
          </template>
          <template #cell-state="{ row: c }">
            <span class="updates-state">
              <UpdateState
                :status="c.update"
                reason
              />
              <UiBadge
                v-if="c.stale"
                tone="quiet"
                icon="clock"
                variant="plain"
                :label="t('updates.stale.label')"
              />
              <UiExternalLink
                v-if="c.update.changelog"
                :href="c.update.changelog"
                :new-tab="t('common.newTab')"
              >
                {{ t('updates.changelog') }}
              </UiExternalLink>
            </span>
          </template>
          <template #cell-actions="{ row: c }">
            <RowActions
              :run="c.command ? t('updates.run.imageTitle', { image: shortRef(c.image) }) : undefined"
              :refs="meta.enabled ? refsOf([c]) : []"
              :waiting="waiting(refsOf([c]))"
              :check="t('updates.checkOne.image', { image: shortRef(c.image) })"
              :checked="c.update.checked"
              @run="openImage(c.image, { ...c, command: c.command ?? '', containers: c.command_for ?? [c.name] })"
            />
          </template>
        </UiTable>
        <UiTable
          v-else-if="!byStack && groups.length"
          :columns="columns"
          :rows="groups"
          :row-key="(g) => `${g.base ? 'base:' : ''}${g.image}`"
          :caption="t('updates.listTitle')"
        >
          <template #cell-image="{ row }">
            <span class="lines">
              <span>{{ shortRef(row.image) }}</span>
              <span
                v-if="row.base"
                class="quiet"
              >{{ t('updates.baseOf') }}</span>
            </span>
          </template>
          <template #cell-state="{ row }">
            <span class="updates-state">
              <UpdateState
                :status="{ state: row.state, newer: row.newer, base: row.base ? row.image : undefined, error: row.error }"
                reason
              />
              <UiBadge
                v-if="row.containers.some((c) => c.stale)"
                tone="quiet"
                icon="clock"
                variant="plain"
                :label="t('updates.stale.label')"
              />
              <UiExternalLink
                v-if="groupChangelog(row)"
                :href="groupChangelog(row) ?? ''"
                :new-tab="t('common.newTab')"
              >
                {{ t('updates.changelog') }}
              </UiExternalLink>
            </span>
          </template>
          <template #cell-containers="{ row }">
            <span class="updates-parts">
              <span
                v-for="part in row.parts"
                :key="`${part.host}/${part.project ?? ''}`"
                class="updates-part"
              >
                <span class="lines">
                  <span
                    v-for="c in part.containers"
                    :key="c.id"
                  >
                    <RouterLink :to="containerLink(c.host, c.name)">
                      {{ c.name }}
                    </RouterLink>
                    <span
                      v-if="c.update.state !== row.state"
                      class="quiet"
                    > · <UpdateState :status="c.update" /></span>
                  </span>
                  <span class="quiet updates-part-stack">{{ partName(part) }}</span>
                </span>
                <!-- Several stacks use the image: each has its command beside it. -->
                <template v-if="row.several">
                  <UiIconButton
                    v-for="cmd in part.commands"
                    :key="cmd.command"
                    icon="terminal"
                    :label="commandTitle(row.image, cmd, part)"
                    @click="openImage(row.image, cmd)"
                  />
                </template>
              </span>
            </span>
          </template>
          <template #cell-checked="{ row }">
            <TimeText
              v-if="row.checked"
              :iso="row.checked"
              stacked
            />
            <span v-else>–</span>
          </template>
          <template #cell-actions="{ row }">
            <RowActions
              :run="row.only ? commandTitle(row.image, row.only) : undefined"
              :refs="meta.enabled ? refsOf(row.containers) : []"
              :waiting="waiting(refsOf(row.containers))"
              :check="t('updates.checkOne.image', { image: shortRef(row.image) })"
              :checked="checkedOf(row.containers)"
              @run="row.only && openImage(row.image, row.only)"
            />
          </template>
        </UiTable>
        <UiEmpty
          v-if="total === 0"
          icon="box"
          :title="t('updates.empty')"
        >
          {{ t('updates.emptyText') }}
        </UiEmpty>
        <UiEmpty
          v-else-if="byStack ? !stackRows.length : !groups.length"
          icon="ok"
          :title="t(`updates.none.${noneKey}.title`)"
        >
          {{ t(`updates.none.${noneKey}.text`, { days: staleDays }) }}
          {{ t('updates.none.all') }}
        </UiEmpty>
      </UiBox>

      <UiDetails :summary="t('updates.legend')">
        <dl class="updates-legend">
          <div
            v-for="s in legend"
            :key="s"
          >
            <dt>
              <UpdateState :status="{ state: s, newer: s === 'newer' ? t('updates.legendTag') : undefined }" />
            </dt>
            <dd>{{ t(`updates.states.${s}.text`, { registry: 'ghcr.io', tag: t('updates.legendTag'), base: '', pattern: '' }) }}</dd>
          </div>
          <div v-if="staleDays > 0">
            <dt>
              <UiBadge
                tone="quiet"
                icon="clock"
                variant="plain"
                :label="t('updates.stale.label')"
              />
            </dt>
            <dd>{{ t('updates.stale.text', { days: staleDays }) }}</dd>
          </div>
        </dl>
      </UiDetails>
    </template>
    <p
      v-else-if="!error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <UiCommandDialog ref="dialog" />
  </section>
</template>

<style scoped>
.updates {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.updates-meta {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.updates-times {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-6);
  margin: 0;
}

.updates-times dt {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.updates-times dd {
  margin: 0;
}

.updates-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

/* "Check now" and below it when the last check was. */
.updates-check {
  display: inline-flex;
  flex-direction: column;
  align-items: flex-start;
  padding-block: var(--space-1);
  white-space: normal;
  text-align: start;
}

.updates-check-state {
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
}

.updates-hint,
.updates-text {
  margin: 0;
}

.updates-stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 13rem), 1fr));
  gap: var(--space-3);
}

.updates-links {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-5);
  margin: 0;
}

/* By image: the containers of each stack in one part, its command beside it. */
.updates-parts {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.updates-part {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.updates-part-stack {
  font-size: var(--text-sm);
}

/* The state and what belongs to it (long without an update, the changelog) on one line,
   centred on each other, wrapping with a gap. */
.updates-no-command {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-sm);
}

.updates-no-command .icon {
  width: 1em;
  height: 1em;
}

.updates-state {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-3);
}

.updates-legend {
  display: grid;
  gap: var(--space-3);
  margin: 0;
}

.updates-legend dd {
  margin: var(--space-1) 0 0;
  color: var(--color-text-muted);
}
</style>
