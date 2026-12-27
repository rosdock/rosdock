<script setup lang="ts">
// A new stack (B2.4, D-189), its first step: the name and where the files come from: one Compose
// file to start with, a template of the repository (a folder of _templates/), a copy of a stack
// of any host without its .env and its files with passwords, or an entry of the archive, which
// is restored there. The files then wait in the editor, only on the page, until saving there
// checks them on the host and creates the stack in one commit.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { debounce } from '../agents'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCheckGroup from '../components/ui/UiCheckGroup.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { getFile, getStackFiles } from '../editor'
import { errorText } from '../format'
import { listHosts } from '../hosts'
import { useText } from '../i18n'
import {
  SCAFFOLD, composeServices, getTemplateFile, getTemplateFiles, getTemplates, mainCompose, planNetworks, putDraft, readFiles,
  stackNameWhy, stackTaken, type Draft, type DraftFile, type Taken, type TemplateList,
} from '../newstack'
import { getStacks } from '../stacks'
import { getIPPlan, type IPPlanPage } from '../view'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const host = computed(() => String(route.params.host ?? ''))
const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const path = computed(() => [
  { label: t('nav.hosts'), to: '/hosts' },
  { label: host.value, to: base.value },
  { label: t('host.tabs.stacks'), to: `${base.value}/stacks` },
  { label: t('newStack.crumb') },
])

// The name: its rules at once, and whether the host has it already a moment after typing.
const name = ref('')
const nameWhy = computed(() => stackNameWhy(name.value))
const taken = ref<Taken>('')
/** The name taken was asked for; another name typed is not checked yet. */
const checked = ref('')
const checkError = ref('')
let checks = 0
async function check(n: string) {
  const mine = ++checks
  try {
    const at = await stackTaken(host.value, n)
    if (mine === checks) {
      taken.value = at
      checked.value = n
      checkError.value = ''
    }
  } catch (e) {
    if (mine === checks) {
      checked.value = ''
      checkError.value = errorText(e, t, te, locale.value)
    }
  }
}
const later = debounce(() => {
  if (name.value && !nameWhy.value) {
    void check(name.value)
  }
})
watch(name, () => {
  checks++
  taken.value = ''
  checked.value = ''
  checkError.value = ''
  later()
})
const nameError = computed(() => {
  if (name.value && nameWhy.value) {
    return t(`stackName.why.${nameWhy.value}`)
  }
  return checked.value === name.value && taken.value ? t(`newStack.taken.${taken.value}`) : ''
})

// Where the files come from.
type From = 'empty' | 'template' | 'copy' | 'archive'
const source = ref<From>('empty')
const froms: From[] = ['empty', 'template', 'copy', 'archive']

const templates = ref<TemplateList | null>(null)
const template = ref('')
const templateError = ref('')
async function loadTemplates() {
  templateError.value = ''
  try {
    templates.value = await getTemplates()
    template.value = templates.value.items[0]?.name ?? ''
  } catch (e) {
    templateError.value = errorText(e, t, te, locale.value)
  }
}
const templateOptions = computed<Option[]>(() =>
  (templates.value?.items ?? []).map((x) => ({ value: x.name, label: t('newStack.template.option', { name: x.name, count: x.files }) })),
)

const hosts = ref<string[]>([])
const fromHost = ref('')
const stacks = ref<string[] | null>(null)
const fromStack = ref('')
const copyError = ref('')
async function loadHosts() {
  copyError.value = ''
  try {
    hosts.value = (await listHosts({ limit: 500, sort: 'name' })).items.map((h) => h.name)
    fromHost.value = hosts.value.includes(host.value) ? host.value : (hosts.value[0] ?? '')
  } catch (e) {
    copyError.value = errorText(e, t, te, locale.value)
  }
}
let reads = 0
watch(fromHost, async (h) => {
  const mine = ++reads
  stacks.value = null
  fromStack.value = ''
  if (!h) {
    return
  }
  try {
    const page = await getStacks(h)
    if (mine !== reads) {
      return
    }
    // Only what the repository has can be copied: its files are read from there.
    stacks.value = [...new Set(page.stacks.filter((s) => s.state !== 'not-in-repo').map((s) => s.name))].sort()
    fromStack.value = stacks.value[0] ?? ''
    copyError.value = ''
  } catch (e) {
    if (mine === reads) {
      copyError.value = errorText(e, t, te, locale.value)
    }
  }
})
const hostOptions = computed<Option[]>(() => hosts.value.map((h) => ({ value: h, label: h === host.value ? t('newStack.copy.thisHost', { host: h }) : h })))
const stackOptions = computed<Option[]>(() => (stacks.value ?? []).map((s) => ({ value: s, label: s })))

watch(source, (s) => {
  if (s === 'template' && !templates.value) {
    void loadTemplates()
  }
  if (s === 'copy' && hosts.value.length === 0) {
    void loadHosts()
  }
})

// The files of the chosen template or stack, read once it is chosen: the services to choose from
// come from them, and going on takes them.
interface Read {
  key: string
  files: DraftFile[]
  skipped: string[]
  truncated: boolean
}
const read = ref<Read | null>(null)
const readError = ref('')
const sourceKey = computed(() => {
  if (source.value === 'template') {
    return template.value ? `template:${template.value}` : ''
  }
  return source.value === 'copy' && fromHost.value && fromStack.value ? `copy:${fromHost.value}/${fromStack.value}` : ''
})
async function readSource(key: string): Promise<Read> {
  if (key.startsWith('template:')) {
    const tpl = key.slice('template:'.length)
    const list = await getTemplateFiles(tpl)
    return { key, truncated: !!list.truncated, ...(await readFiles(list, (p) => getTemplateFile(tpl, p))) }
  }
  const [h, st] = key.slice('copy:'.length).split('/') as [string, string]
  const list = await getStackFiles(h, st)
  return { key, truncated: !!list.truncated, ...(await readFiles(list, (p) => getFile(h, st, p))) }
}
let readings = 0
watch(sourceKey, async (key) => {
  const mine = ++readings
  read.value = null
  readError.value = ''
  if (!key) {
    return
  }
  try {
    const r = await readSource(key)
    if (mine === readings) {
      read.value = r
    }
  } catch (e) {
    if (mine === readings) {
      readError.value = errorText(e, t, te, locale.value)
    }
  }
})

// The networks (D-95): the stack network from the stack range and the hub networks of the
// chosen purposes, planned into the Compose file on going on, for the service chosen.
const ipPlan = ref<IPPlanPage | null>(null)
onMounted(async () => {
  try {
    const p = await getIPPlan(host.value)
    if (!left) {
      ipPlan.value = p
      nets.on = !!p.stack
      nets.purposes = p.purposes.map((x) => x.name)
    }
  } catch {
    // Without the IP plan there is nothing to plan: the box stays away.
  }
})
const plannable = computed(() => !!ipPlan.value && (!!ipPlan.value.stack || ipPlan.value.purposes.length > 0))
const nets = reactive({ on: false, purposes: [] as string[], service: '' })
/** The services of the Compose file of the source; null while it is read. */
const services = computed<string[] | null>(() => {
  if (source.value === 'empty') {
    return composeServices(SCAFFOLD.content)
  }
  const r = read.value
  if (!r || r.key !== sourceKey.value) {
    return null
  }
  // A stack that names its files only in compose_files has none of the usual names.
  const yml = (f: DraftFile) => /\.ya?ml$/i.test(f.path) && composeServices(f.content).length > 0
  return composeServices((mainCompose(r.files) ?? r.files.find(yml))?.content ?? '')
})
watch(services, (list) => {
  if (list && !list.includes(nets.service)) {
    nets.service = list[0] ?? ''
  }
}, { immediate: true })
const serviceOptions = computed<Option[]>(() => (services.value ?? []).map((x) => ({ value: x, label: x })))
const purposeLabel = (name: string) => ipPlan.value?.purposes.find((p) => p.name === name)?.label || name

// On: the files are read and wait in the editor.
const busy = ref(false)
/** The page was left: an answer that comes later leads nowhere. */
let left = false
onBeforeUnmount(() => {
  left = true
})
const failure = ref('')
const ready = computed(() => {
  if (!name.value || nameWhy.value || (checked.value === name.value && taken.value) || busy.value) {
    return false
  }
  // The service to plan for comes from the files of the source: they are read first.
  if (nets.on && plannable.value && services.value === null) {
    return false
  }
  if (source.value === 'template') {
    return !!template.value
  }
  return source.value === 'copy' ? !!fromHost.value && !!fromStack.value : source.value === 'empty'
})

/** plan puts the networks into the files of d, and for a copy gives its taken subnets free
 *  ones (D-189); without either the files stay as they are. */
async function plan(d: Draft) {
  const planning = nets.on && plannable.value
  if (!planning && d.source !== 'copy') {
    return
  }
  const ans = await planNetworks(d.host, d.stack, {
    files: d.files.map((f) => ({ path: f.path, content: f.content })),
    service: planning ? nets.service : '',
    purposes: planning ? nets.purposes : [],
    stack_net: planning && !!ipPlan.value?.stack,
  })
  for (const f of ans.files) {
    const at = d.files.find((x) => x.path === f.path)
    if (at) {
      at.content = f.content
    }
  }
  if (ans.changes.length || ans.warnings.length || ans.connect.length) {
    d.nets = ans
  }
}

async function next() {
  if (!ready.value) {
    return
  }
  busy.value = true
  failure.value = ''
  // What the files are for is what was asked: changing the fields meanwhile changes nothing.
  const to = { host: host.value, stack: name.value }
  const kind = source.value
  try {
    const at = await stackTaken(to.host, to.stack)
    if (left) {
      return
    }
    if (at) {
      if (name.value === to.stack) {
        taken.value = at
        checked.value = to.stack
      }
      return
    }
    let d: Draft
    if (kind === 'archive') {
      return
    }
    if (kind === 'empty') {
      d = { ...to, source: 'empty', files: [{ ...SCAFFOLD }], skipped: [] }
    } else {
      const key = sourceKey.value
      const r = read.value?.key === key ? read.value : await readSource(key)
      const from = kind === 'template' ? template.value : `${fromHost.value}/${fromStack.value}`
      d = { ...to, source: kind, from, truncated: r.truncated, files: r.files.map((f) => ({ ...f })), skipped: r.skipped }
    }
    if (left) {
      return
    }
    if (d.files.length === 0) {
      failure.value = t('newStack.nothing')
      return
    }
    await plan(d)
    if (left) {
      return
    }
    putDraft(d)
    await router.push({ name: 'new-stack-files', params: to })
  } catch (e) {
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="page new-stack">
    <UiPageHeader
      :title="t('newStack.title', { host })"
      variant="detail"
      icon="plus"
      :path="path"
    />
    <UiNotice tone="info">
      {{ t('newStack.intro') }}
    </UiNotice>
    <UiBox>
      <form
        id="new-stack-form"
        class="new-stack-form"
        @submit.prevent="next"
      >
        <UiCheckGroup :label="t('newStack.source')">
          <UiCheck
            v-for="f in froms"
            :key="f"
            v-model="source"
            type="radio"
            name="new-stack-source"
            :value="f"
            :disabled="busy"
            :label="t(`newStack.sources.${f}`)"
            :hint="t(`newStack.sourceHints.${f}`)"
          />
        </UiCheckGroup>

        <UiTextField
          v-if="source !== 'archive'"
          v-model="name"
          :label="t('stackName.label')"
          :hint="checkError ? t('newStack.uncheckedName', { error: checkError }) : t('stackName.hint')"
          :error="nameError || undefined"
          :disabled="busy"
          autocomplete="off"
          spellcheck="false"
          required
        />

        <template v-if="source === 'template'">
          <UiNotice
            v-if="templateError"
            tone="error"
            role="alert"
          >
            {{ templateError }}
          </UiNotice>
          <UiNotice
            v-else-if="templates && templates.items.length === 0"
            tone="info"
          >
            {{ t('newStack.template.none') }}
          </UiNotice>
          <template v-else-if="templates">
            <UiSelectField
              v-model="template"
              :label="t('newStack.template.label')"
              :options="templateOptions"
              :disabled="busy"
            />
            <p
              v-if="templates.truncated"
              class="quiet new-stack-note"
            >
              {{ t('newStack.template.truncated') }}
            </p>
          </template>
        </template>

        <template v-if="source === 'copy'">
          <UiNotice
            v-if="copyError"
            tone="error"
            role="alert"
          >
            {{ copyError }}
          </UiNotice>
          <template v-if="hosts.length">
            <UiSelectField
              v-model="fromHost"
              :label="t('newStack.copy.host')"
              :options="hostOptions"
              :disabled="busy"
            />
            <UiNotice
              v-if="stacks && stacks.length === 0"
              tone="info"
            >
              {{ t('newStack.copy.none', { host: fromHost }) }}
            </UiNotice>
            <UiSelectField
              v-else-if="stacks"
              v-model="fromStack"
              :label="t('newStack.copy.stack')"
              :options="stackOptions"
              :disabled="busy"
            />
          </template>
        </template>

        <UiNotice
          v-if="readError"
          tone="error"
          role="alert"
        >
          {{ readError }}
        </UiNotice>

        <template v-if="source !== 'archive' && plannable && ipPlan">
          <UiCheck
            v-model="nets.on"
            :label="t('newStack.nets.on')"
            :hint="t(ipPlan.stack ? 'newStack.nets.hint' : 'newStack.nets.hintHubs')"
            :disabled="busy"
          />
          <template v-if="nets.on">
            <p
              v-if="services === null"
              class="quiet new-stack-note"
            >
              {{ t('newStack.nets.reading') }}
            </p>
            <UiNotice
              v-else-if="services.length === 0"
              tone="warn"
            >
              {{ t('newStack.nets.noService') }}
            </UiNotice>
            <UiSelectField
              v-else
              v-model="nets.service"
              :label="t('newStack.nets.service')"
              :hint="t('newStack.nets.serviceHint')"
              :options="serviceOptions"
              :disabled="busy"
            />
            <UiCheckGroup
              v-if="ipPlan.purposes.length"
              :label="t('newStack.nets.purposes')"
              inline
            >
              <UiCheck
                v-for="p in ipPlan.purposes"
                :key="p.name"
                v-model="nets.purposes"
                :value="p.name"
                :label="purposeLabel(p.name)"
                :disabled="busy"
              />
            </UiCheckGroup>
          </template>
        </template>
        <p
          v-if="source === 'copy' && !(nets.on && plannable)"
          class="quiet new-stack-note"
        >
          {{ t('newStack.nets.copy') }}
        </p>

        <UiNotice
          v-if="failure"
          tone="error"
          role="alert"
        >
          {{ failure }}
        </UiNotice>
        <p class="new-stack-actions">
          <UiButton
            v-if="source === 'archive'"
            variant="primary"
            icon="archive"
            to="/archive"
          >
            {{ t('newStack.toArchive') }}
          </UiButton>
          <UiButton
            v-else
            variant="primary"
            type="submit"
            icon="edit"
            :busy="busy"
            :disabled="!ready"
          >
            {{ t('newStack.next') }}
          </UiButton>
        </p>
      </form>
    </UiBox>
  </section>
</template>

<style scoped>
.new-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.new-stack-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.new-stack-note,
.new-stack-actions {
  margin: 0;
}
</style>
