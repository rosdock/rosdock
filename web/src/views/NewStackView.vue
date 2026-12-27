<script setup lang="ts">
// A new stack (B2.4, D-189), its first step: the name and where the files come from: one Compose
// file to start with, a template of the repository (a folder of _templates/), a copy of a stack
// of any host without its .env and its files with passwords, or an entry of the archive, which
// is restored there. The files then wait in the editor, only on the page, until saving there
// checks them on the host and creates the stack in one commit.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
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
  SCAFFOLD, getTemplateFile, getTemplateFiles, getTemplates, putDraft, readFiles, stackNameWhy, stackTaken,
  type Draft, type Taken, type TemplateList,
} from '../newstack'
import { getStacks } from '../stacks'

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
  if (source.value === 'template') {
    return !!template.value
  }
  return source.value === 'copy' ? !!fromHost.value && !!fromStack.value : source.value === 'empty'
})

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
    if (kind === 'template') {
      const tpl = template.value
      const list = await getTemplateFiles(tpl)
      d = { ...to, source: 'template', from: tpl, truncated: !!list.truncated, ...(await readFiles(list, (p) => getTemplateFile(tpl, p))) }
    } else if (kind === 'copy') {
      const from = { host: fromHost.value, stack: fromStack.value }
      const list = await getStackFiles(from.host, from.stack)
      d = {
        ...to, source: 'copy', from: `${from.host}/${from.stack}`, truncated: !!list.truncated,
        ...(await readFiles(list, (p) => getFile(from.host, from.stack, p))),
      }
    } else {
      d = { ...to, source: 'empty', files: [SCAFFOLD], skipped: [] }
    }
    if (left) {
      return
    }
    if (d.files.length === 0) {
      failure.value = t('newStack.nothing')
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
