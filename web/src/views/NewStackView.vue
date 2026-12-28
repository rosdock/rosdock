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
  SCAFFOLD, addressWhy, composeServices, getProxyDefaults, getTemplateFile, getTemplateFiles, getTemplates, mainCompose, planNetworks,
  MAX_REASON, putDraft, readFiles, reasonWhy, stackNameWhy, stackTaken, type Draft, type DraftFile, type PlanProxy, type ProxyDefaults, type Taken,
  type TemplateList,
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
const nets = reactive({ on: false, purposes: [] as string[] })

// The way in through Traefik (D-189): the labels of a router for the address, with the entry
// points, the certificate and the login service of most routes of the proxy, or public on purpose
// with a reason. Caddy and nginx-proxy get a hint only.
const proxies = ref<ProxyDefaults | null>(null)
onMounted(async () => {
  try {
    const d = await getProxyDefaults(host.value)
    if (!left) {
      proxies.value = d
      way.proxy = d.traefik[0]?.proxy ?? ''
    }
  } catch {
    // Without the defaults no labels can be written: the box stays away.
  }
})
const way = reactive({ on: false, proxy: '', address: '', port: '80', login: '', public: false, reason: '' })
const traefik = computed(() => proxies.value?.traefik.find((p) => p.proxy === way.proxy) ?? null)
watch(traefik, (d) => {
  if (d && !d.logins.some((l) => l.provider === way.login)) {
    way.login = d.logins[0]?.provider ?? ''
  }
}, { immediate: true })
const routing = computed(() => way.on && !!traefik.value)
const proxyOptions = computed<Option[]>(() => (proxies.value?.traefik ?? []).map((p) => ({ value: p.proxy, label: p.proxy })))
const loginOptions = computed<Option[]>(() => (traefik.value?.logins ?? []).map((l) => ({
  value: l.provider, label: t('newStack.proxy.loginOption', { provider: l.provider, count: l.routes }),
})))
const chosenLogin = computed(() => traefik.value?.logins.find((l) => l.provider === way.login) ?? null)
/** takes says what the new route takes from the routes of the proxy. */
const takes = computed(() => {
  const d = traefik.value
  if (!d) {
    return ''
  }
  const tls = d.cert_resolver ? t('newStack.proxy.tlsResolver', { resolver: d.cert_resolver }) : t(d.tls ? 'newStack.proxy.tlsOn' : 'newStack.proxy.tlsOff')
  const entrypoints = d.entrypoints.length ? d.entrypoints.join(', ') : t('newStack.proxy.allEntrypoints')
  return t(d.routes ? 'newStack.proxy.takes' : 'newStack.proxy.takesNone', { proxy: d.proxy, entrypoints, tls })
})
const port = computed(() => (/^\d{1,5}$/.test(way.port.trim()) ? Number(way.port.trim()) : 0))
const portOk = computed(() => port.value >= 1 && port.value <= 65535)
const addressError = computed(() => {
  const why = addressWhy(way.address)
  return why === 'name' ? t('newStack.proxy.addressWhy') : undefined
})
const reasonError = computed(() => {
  const why = reasonWhy(way.reason)
  return why === 'long' || why === 'line' ? t(`newStack.proxy.reasonWhy.${why}`) : undefined
})
const wayReady = computed(() => {
  if (addressWhy(way.address) || !portOk.value) {
    return false
  }
  return way.public ? !reasonWhy(way.reason) : !!chosenLogin.value
})
/** wayIn is the way in for the plan, from the fields. */
const wayIn = (): PlanProxy => ({
  proxy: way.proxy, address: way.address, port: port.value, login: way.public ? '' : way.login, public: way.public, reason: way.public ? way.reason.trim() : '',
})

/** The service that joins the networks and that the proxy leads to. */
const service = ref('')
const needService = computed(() => (nets.on && plannable.value) || routing.value)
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
  if (list && !list.includes(service.value)) {
    service.value = list[0] ?? ''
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
  if (needService.value && services.value === null) {
    return false
  }
  // A way in needs a service, an address, a port, and a login or a reason.
  if (routing.value && (!services.value?.length || !wayReady.value)) {
    return false
  }
  if (source.value === 'template') {
    return !!template.value
  }
  return source.value === 'copy' ? !!fromHost.value && !!fromStack.value : source.value === 'empty'
})

/** plan puts the networks and the way in into the files of d, and for a copy gives its taken
 *  subnets free ones (D-189); without any of them the files stay as they are. */
async function plan(d: Draft) {
  const planning = nets.on && plannable.value
  if (!planning && !routing.value && d.source !== 'copy') {
    return
  }
  const ans = await planNetworks(d.host, d.stack, {
    files: d.files.map((f) => ({ path: f.path, content: f.content })),
    service: planning || routing.value ? service.value : '',
    purposes: planning ? nets.purposes : [],
    stack_net: planning && !!ipPlan.value?.stack,
    proxy: routing.value ? wayIn() : undefined,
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
  // The archive restores there (ArchiveRestore), with its own name: this page only leads there.
  if (source.value === 'archive') {
    failure.value = ''
    try {
      await router.push({ name: 'archive' })
    } catch (e) {
      // Its page may fail to load, such as after an update of rosdock: say so instead of nothing.
      failure.value = errorText(e, t, te, locale.value)
    }
    return
  }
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
          <UiCheckGroup
            v-if="nets.on && ipPlan.purposes.length"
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

        <template v-if="source !== 'archive' && proxies">
          <template v-if="proxies.traefik.length">
            <UiCheck
              v-model="way.on"
              :label="t('newStack.proxy.on')"
              :hint="t('newStack.proxy.hint')"
              :disabled="busy"
            />
            <template v-if="routing && traefik">
              <UiSelectField
                v-if="proxies.traefik.length > 1"
                v-model="way.proxy"
                :label="t('newStack.proxy.proxy')"
                :options="proxyOptions"
                :disabled="busy"
              />
              <p class="quiet new-stack-note">
                {{ takes }}
              </p>
              <UiTextField
                v-model.trim="way.address"
                :label="t('newStack.proxy.address')"
                :hint="t('newStack.proxy.addressHint')"
                :error="addressError"
                :disabled="busy"
                placeholder="app.example.org"
                autocomplete="off"
                spellcheck="false"
                required
              />
              <UiTextField
                v-model="way.port"
                inputmode="numeric"
                :label="t('newStack.proxy.port')"
                :hint="t('newStack.proxy.portHint')"
                :error="way.port !== '' && !portOk ? t('newStack.proxy.portWhy') : undefined"
                :disabled="busy"
                width="10rem"
                autocomplete="off"
                required
              />
              <UiNotice
                v-if="traefik.logins.length === 0"
                tone="warn"
              >
                {{ t('newStack.proxy.noLogin', { proxy: traefik.proxy }) }}
              </UiNotice>
              <UiSelectField
                v-else-if="!way.public"
                v-model="way.login"
                :label="t('newStack.proxy.login')"
                :hint="chosenLogin ? t('newStack.proxy.loginHint', { middleware: chosenLogin.middleware }) : undefined"
                :options="loginOptions"
                :disabled="busy"
              />
              <UiCheck
                v-model="way.public"
                :label="t('newStack.proxy.public')"
                :hint="t('newStack.proxy.publicHint')"
                :disabled="busy"
              />
              <UiTextField
                v-if="way.public"
                v-model="way.reason"
                :label="t('newStack.proxy.reason')"
                :hint="t('newStack.proxy.reasonHint')"
                :error="reasonError"
                :disabled="busy"
                :maxlength="MAX_REASON * 2"
                required
              />
            </template>
          </template>
          <UiNotice
            v-else-if="proxies.others.some((k) => k === 'caddy' || k === 'nginx-proxy')"
            tone="info"
          >
            {{ t('newStack.proxy.others', { proxies: proxies.others.filter((k) => k === 'caddy' || k === 'nginx-proxy').join(', ') }) }}
          </UiNotice>
        </template>

        <template v-if="source !== 'archive' && needService">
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
            v-model="service"
            :label="t('newStack.nets.service')"
            :hint="t('newStack.nets.serviceHint')"
            :options="serviceOptions"
            :disabled="busy"
          />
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
          <!-- A submit button, not a link: a form needs one (WCAG H32), and Enter leads there too. -->
          <UiButton
            v-if="source === 'archive'"
            variant="primary"
            type="submit"
            icon="archive"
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
