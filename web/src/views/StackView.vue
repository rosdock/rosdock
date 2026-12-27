<script setup lang="ts">
// One stack of a host (prompt 6.3, D-150): its state and the files of its folder, each compared
// with rosdock's repository. Files that may hold passwords are named, but not read (D-151).
// From here a stack goes into the repository, and later single files of it (D-161). A file named
// like YAML and like a password of a stack that does not run may be a Compose file that only
// docker compose -f uses: a button names it so in compose_files (D-169). A stack can be removed
// from its host, into the archive of the repository or for good (D-189).
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { debounce, formatBytes } from '../agents'
import { ApiError } from '../api'
import TaskCount from '../components/TaskCount.vue'
import StackAdopt from '../components/StackAdopt.vue'
import StackDeploy from '../components/StackDeploy.vue'
import StackRemove from '../components/StackRemove.vue'
import StackScan from '../components/StackScan.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { blocked } from '../deploy'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { stackNameWhy, takeConnect } from '../newstack'
import {
  addComposeFiles, canAdopt, canTake, fileLook, getStack, stackLook, unsureCompose, type AdoptResult, type StackFile, type StackPage,
} from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
/** The entry of the archive this stack was just restored from (D-189): said once, above it. The
 *  address loses it at once, so that going back or reloading does not say it again, and only
 *  the name of an entry is taken from it. */
const restored = ref('')
/** The stack was just created as a new one (D-189), and deploying it was asked for: said and
 *  opened once, as restored. */
const created = ref(false)
/** The commands that connect the hubs to the networks planned for it (D-95), once. */
const connect = ref('')
const deployAsked = ref(false)
watch(
  () => [route.query.restored, route.query.created, route.query.deploy],
  ([r, c, d]) => {
    if (typeof r !== 'string' && typeof c !== 'string' && typeof d !== 'string') {
      return
    }
    restored.value = typeof r === 'string' && stackNameWhy(r) === '' ? r : ''
    created.value = c === '1'
    connect.value = c === '1' ? takeConnect(String(route.params.host ?? ''), String(route.params.stack ?? '')).join('\n') : ''
    deployAsked.value = c === '1' && d === '1'
    const rest = { ...route.query }
    delete rest.restored
    delete rest.created
    delete rest.deploy
    void router.replace({ query: rest })
  },
  { immediate: true },
)
const host = computed(() => String(route.params.host ?? ''))
const name = computed(() => String(route.params.stack ?? ''))
const page = ref<StackPage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)

async function load() {
  try {
    page.value = await getStack(host.value, name.value)
    error.value = null
    missing.value = false
  } catch (e) {
    missing.value = e instanceof ApiError && e.status === 404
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
watch([host, name], () => {
  restored.value = ''
  created.value = false
  connect.value = ''
  deployAsked.value = false
  page.value = null
  done.value = null
  marked.value = []
  markError.value = ''
  void load()
})

// Taking over (D-161): the whole stack while it is not in the repository, single files after.
const adopt = ref<InstanceType<typeof StackAdopt>>()
const done = ref<AdoptResult | null>(null)
const inRepo = computed(() => !!page.value && page.value.stack.state !== 'not-in-repo')
const adoptable = computed(() => !!page.value && canAdopt(page.value.stack, page.value.scan))
function adopted(res: AdoptResult) {
  done.value = res
  void load()
}
// Deploying (B2.1): a stack in the repository, on a host that takes a deploy (D-184).
const deployer = ref<InstanceType<typeof StackDeploy>>()
const deployable = computed(() => inRepo.value && !!page.value?.deploy && !blocked(page.value.deploy))
// Deploying asked for when creating opens once the page knows the stack can be deployed; a host
// that takes no deploy says why below instead.
watch([page, deployAsked], async ([p, asked]) => {
  if (!p || !asked) {
    return
  }
  deployAsked.value = false
  if (deployable.value) {
    await nextTick()
    deployer.value?.open()
  }
})
// Removing (B2.4): a stack of this host, not one of a folder outside the stacks directory.
const remover = ref<InstanceType<typeof StackRemove>>()
const removable = computed(() => !!page.value && !page.value.stack.outside)
const deployBlocked = computed(() => {
  const d = page.value?.deploy
  return inRepo.value && blocked(d) ? d : ''
})
/** The buttons of a file of a stack in the repository: what is only on the host, or differs. */
function rowActions(f: StackFile): ('take' | 'ignore' | 'host')[] {
  if (!page.value || !inRepo.value || !adoptable.value || !canTake(f, page.value.env_mode)) {
    return []
  }
  if (f.state === 'only-host') {
    return ['take', 'ignore']
  }
  return f.state === 'differs' ? ['host'] : []
}

const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const path = computed(() => [
  { label: t('nav.hosts'), to: '/hosts' },
  { label: host.value, to: base.value },
  { label: t('host.tabs.stacks'), to: `${base.value}/stacks` },
  { label: name.value },
])
const facts = computed<Fact[]>(() => {
  const s = page.value?.stack
  if (!s) {
    return []
  }
  const out: Fact[] = []
  if (s.dir) {
    out.push({ key: 'dir', label: t('stacks.dir'), value: s.dir, mono: true })
  }
  if (s.project) {
    out.push({ key: 'project', label: t('stacks.projectLabel'), value: s.project, mono: true })
  }
  if (s.compose_files?.length) {
    out.push({ key: 'compose', label: t('stacks.compose.listed'), value: s.compose_files.join(', '), mono: true })
  }
  out.push({
    key: 'containers',
    label: t('stacks.containers'),
    value: s.containers ? t('stacks.running', { running: s.running, total: s.containers }) : t('stacks.noContainers'),
  })
  return out
})

const columns = computed<Column[]>(() => [
  { key: 'path', label: t('stacks.file'), mono: true, wrap: true },
  { key: 'kind', label: t('stacks.kind') },
  { key: 'state', label: t('stacks.compared') },
  { key: 'size', label: t('stacks.size'), align: 'end', mono: true },
  ...(inRepo.value && adoptable.value ? [{ key: 'actions', label: t('stacks.adopt.actions'), hideLabel: true, action: true }] : []),
])
const tooLarge = (f: StackFile) => !!f.kind && f.kind !== 'secret' && !f.readable && !f.reserved && f.state !== 'ignored'
const rowTone = (f: StackFile) => (f.state === 'differs' || f.state === 'missing' ? 'warn' : undefined)
const hasSecret = computed(() => page.value?.stack.files?.some((f) => f.kind === 'secret'))

// Compose files that only docker compose -f uses (D-169): rosdock cannot tell them from a file
// with passwords while the stack does not run.
const unsure = computed(() => {
  const p = page.value
  if (!p || p.stack.running > 0 || p.stack.outside || !p.scan.at || p.scan.code) {
    return []
  }
  return (p.stack.files ?? []).filter(unsureCompose).map((f) => f.path)
})
const marking = ref('')
const marked = ref<string[]>([])
const markError = ref('')
async function markCompose(path: string) {
  if (marking.value) {
    return
  }
  marking.value = path
  markError.value = ''
  try {
    await addComposeFiles(host.value, name.value, [path])
    marked.value = [...marked.value, path]
    await load()
  } catch (e) {
    markError.value = errorText(e, t, te, locale.value)
  } finally {
    marking.value = ''
  }
}
</script>

<template>
  <section class="page stack">
    <UiPageHeader
      :title="name"
      variant="detail"
      icon="layers"
      :path="path"
    >
      <template
        v-if="page"
        #status
      >
        <UiBadge
          :tone="stackLook[page.stack.state].tone"
          :icon="stackLook[page.stack.state].icon"
          :label="t(`stacks.states.${page.stack.state}`)"
        />
      </template>
      <template #actions>
        <UiButton
          v-if="page && adoptable && !inRepo"
          variant="primary"
          icon="git"
          @click="adopt?.open()"
        >
          {{ t('stacks.adopt.button') }}
        </UiButton>
        <UiButton
          v-if="deployable"
          variant="primary"
          icon="refresh"
          @click="deployer?.open()"
        >
          {{ t('stacks.deploy.button') }}
        </UiButton>
        <UiButton
          v-if="inRepo"
          icon="edit"
          :to="`${base}/stacks/${encodeURIComponent(name)}/files`"
        >
          {{ t('editor.button') }}
        </UiButton>
        <UiButton
          v-if="removable"
          icon="trash"
          @click="remover?.open()"
        >
          {{ t('stacks.remove.button') }}
        </UiButton>
        <TaskCount :target="{ host, stack: name }" />
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.stack.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiNotice
        v-if="restored"
        tone="ok"
        role="status"
      >
        {{ t('archive.restore.done', { name: restored }) }}
      </UiNotice>
      <UiNotice
        v-if="created"
        tone="ok"
        role="status"
      >
        {{ t('newStack.done') }}
      </UiNotice>
      <UiBox
        v-if="connect"
        :title="t('ipPlan.commandsTitle')"
      >
        <p class="quiet">
          {{ t('newStack.nets.connectHint') }}
        </p>
        <UiCode
          :code="connect + '\n'"
          :copy-label="t('ipPlan.copyCommands')"
          :copied-label="t('ipPlan.copied')"
        />
      </UiBox>
      <UiNotice
        v-if="done"
        :tone="done.plain.length ? 'warn' : 'ok'"
        role="status"
      >
        <span class="lines">
          <span>{{ done.commit ? t('stacks.adopt.done', { count: done.adopted.length, ignored: done.ignored.length }) : t('stacks.adopt.unchanged') }}</span>
          <span v-if="done.hidden.length">{{ t('stacks.adopt.doneHidden', { files: done.hidden.join(', ') }) }}</span>
          <span v-if="done.moved.length">{{ t('stacks.adopt.doneMoved', { names: done.moved.map((m) => m.name).join(', ') }) }}</span>
          <span v-if="done.left_out.length">{{ t(`stacks.adopt.doneLeftOut.${done.left_out[0]!.why}`, { files: done.left_out.map((l) => l.path).join(', ') }) }}</span>
          <span v-if="done.plain.length">{{ t('stacks.adopt.donePlain', { files: done.plain.join(', ') }) }}</span>
          <span v-if="done.compose_files.length">{{ t('stacks.adopt.doneCompose', { files: done.compose_files.join(', ') }) }}</span>
        </span>
      </UiNotice>
      <UiNotice
        v-if="marked.length"
        tone="ok"
        role="status"
      >
        {{ t('stacks.compose.marked', { files: marked.join(', ') }) }}
      </UiNotice>
      <UiNotice
        v-if="unsure.length"
        tone="info"
      >
        <span class="lines">
          <span>{{ t('stacks.compose.unsure', { files: unsure.join(', ') }) }}</span>
          <span>{{ t('stacks.compose.unsureHint') }}</span>
        </span>
        <span class="stack-marks">
          <UiButton
            v-for="f in unsure"
            :key="f"
            size="sm"
            icon="layers"
            :busy="marking === f"
            @click="markCompose(f)"
          >
            {{ t('stacks.compose.markButton', { path: f }) }}
          </UiButton>
        </span>
      </UiNotice>
      <UiNotice
        v-if="markError"
        tone="error"
        role="alert"
      >
        {{ markError }}
      </UiNotice>
      <UiNotice
        v-if="deployBlocked"
        tone="info"
      >
        {{ t(`stacks.deploy.blocked.${deployBlocked}`) }}
      </UiNotice>
      <UiNotice :tone="page.stack.state === 'changed-on-host' ? 'warn' : 'info'">
        {{ t(`stacks.meaning.${page.stack.state}`) }}
      </UiNotice>
      <UiBox :title="t('stacks.about')">
        <UiFacts :facts="facts" />
      </UiBox>
      <UiBox
        flush
        :title="t('stacks.files')"
      >
        <UiBox part>
          <StackScan
            :host="host"
            :scan="page.scan"
            @done="load"
          />
        </UiBox>
        <UiTable
          v-if="page.stack.files?.length"
          :columns="columns"
          :rows="page.stack.files"
          :row-key="(f) => f.path"
          :row-tone="rowTone"
          :caption="t('stacks.files')"
        >
          <template #cell-kind="{ row }">
            <span class="lines">
              <span>{{ row.kind ? t(`stacks.kinds.${row.kind}`) : '–' }}</span>
              <span
                v-if="row.compose"
                class="quiet"
              >{{ t('stacks.compose.alsoCompose') }}</span>
            </span>
          </template>
          <template #cell-state="{ row }">
            <span class="lines">
              <UiBadge
                variant="plain"
                :tone="fileLook[row.state].tone"
                :icon="fileLook[row.state].icon"
                :label="t(`stacks.fileStates.${row.state}`)"
              />
              <span
                v-if="tooLarge(row)"
                class="quiet"
              >{{ t('stacks.tooLarge') }}</span>
              <span
                v-if="row.reserved"
                class="quiet"
              >{{ t('stacks.reserved') }}</span>
              <span
                v-if="row.moved"
                class="quiet"
              >{{ t('stacks.moved') }}</span>
            </span>
          </template>
          <template #cell-size="{ row }">
            {{ row.kind ? formatBytes(row.size, locale) : '–' }}
          </template>
          <template #cell-actions="{ row }">
            <span class="stack-actions">
              <template
                v-for="a in rowActions(row)"
                :key="a"
              >
                <UiButton
                  v-if="a === 'take'"
                  size="sm"
                  icon="git"
                  @click="adopt?.open({ path: row.path, choice: 'take' })"
                >
                  {{ t('stacks.adopt.intoRepo') }}
                </UiButton>
                <UiButton
                  v-else-if="a === 'ignore'"
                  size="sm"
                  icon="eyeOff"
                  @click="adopt?.open({ path: row.path, choice: 'ignore' })"
                >
                  {{ t('stacks.adopt.ignore') }}
                </UiButton>
                <UiButton
                  v-else
                  size="sm"
                  icon="download"
                  @click="adopt?.open({ path: row.path, choice: 'take' })"
                >
                  {{ t('stacks.adopt.hostVersion') }}
                </UiButton>
              </template>
            </span>
          </template>
        </UiTable>
        <UiBox
          v-if="hasSecret || page.stack.truncated || page.stack.unclear"
          part
        >
          <p
            v-if="page.stack.unclear"
            class="quiet stack-note"
          >
            {{ page.stack.cause ? t('stacks.unclearBy', { name: page.stack.cause }) : t('stacks.unclear') }}
          </p>
          <p
            v-if="hasSecret"
            class="quiet stack-note"
          >
            {{ t('stacks.secretHint') }}
          </p>
          <p
            v-if="page.stack.truncated"
            class="quiet stack-note"
          >
            {{ t('stacks.moreFiles') }}
          </p>
        </UiBox>
      </UiBox>
      <StackAdopt
        ref="adopt"
        :host="host"
        :stack="page.stack"
        :env-mode="page.env_mode"
        @done="adopted"
      />
      <StackDeploy
        v-if="deployable"
        ref="deployer"
        :host="host"
        :stack="name"
        :stacks-dir="page.scan.stacks_dir"
      />
      <StackRemove
        v-if="removable"
        ref="remover"
        :host="host"
        :stack="name"
      />
    </template>
  </section>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.stack-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-2);
}

.stack-note {
  margin: 0;
}

.stack-marks {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-top: var(--space-2);
}
</style>
