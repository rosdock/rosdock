<script setup lang="ts">
// A new task or a change of one (6.26, D-160). A new task can start with links and a title
// from the page it came from: a host, a stack, a container or a finding.
import { computed, onMounted, ref, useId } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import TaskLinks from '../components/TaskLinks.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiIconButton from '../components/ui/UiIconButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { listHosts } from '../hosts'
import { useText } from '../i18n'
import {
  createTask,
  getTask,
  linkName,
  linksFromQuery,
  MAX_LINKS,
  sameLink,
  splitTags,
  SUGGESTED_TAGS,
  updateTask,
  type Link,
  type Priority,
  type Repeat,
  type Task,
} from '../tasks'
import { listSites } from '../view'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const id = useId()
const editing = computed(() => typeof route.params.id === 'string' && route.params.id !== '')
const original = ref<Task | null>(null)
const error = ref<unknown>(null)
const busy = ref(false)

const title = ref('')
const priority = ref<Priority>('normal')
const tags = ref('')
const due = ref('')
const repeat = ref<Repeat>('')
const body = ref('')
const links = ref<Link[]>([])
const fromFinding = ref(false)

const hosts = ref<string[]>([])
const sites = ref<string[]>([])
const addKind = ref<'host' | 'container' | 'stack' | 'network' | 'volume' | 'site' | 'machine'>('host')
const addHost = ref('')
const addName = ref('')

onMounted(async () => {
  if (editing.value) {
    try {
      const tk = await getTask(String(route.params.id))
      original.value = tk
      title.value = tk.title
      priority.value = tk.priority
      tags.value = tk.tags.join(', ')
      due.value = tk.due ?? ''
      repeat.value = tk.repeat ?? ''
      body.value = tk.body
      links.value = tk.links
    } catch (e) {
      error.value = e
    }
  } else {
    links.value = linksFromQuery(route.query.links)
    title.value = typeof route.query.title === 'string' ? route.query.title.slice(0, 200) : ''
    fromFinding.value = route.query.from === 'finding'
  }
  try {
    const [h, s] = await Promise.all([listHosts({ limit: 500 }), listSites()])
    hosts.value = h.items.map((x) => x.name)
    sites.value = s.items.map((x) => x.name)
    addHost.value = hosts.value[0] ?? ''
  } catch {
    // without the lists a link is typed by hand
  }
})

const priorityOptions = computed<Option[]>(() => (['high', 'normal', 'low'] as const).map((p) => ({ value: p, label: t(`tasks.priority.${p}`) })))
const repeatOptions = computed<Option[]>(() => (['', 'weekly', 'monthly', 'yearly'] as const).map((r) => ({ value: r, label: t(`tasks.repeat.${r || 'none'}`) })))
const kindOptions = computed<Option[]>(() =>
  (['host', 'container', 'stack', 'network', 'volume', 'site', 'machine'] as const).map((k) => ({ value: k, label: t(`tasks.kind.${k}`) })),
)
const hostOptions = computed<Option[]>(() => hosts.value.map((h) => ({ value: h, label: h })))
const siteOptions = computed<Option[]>(() => sites.value.map((s) => ({ value: s, label: s })))
const needsHost = computed(() => !['site', 'machine'].includes(addKind.value))
const needsName = computed(() => addKind.value !== 'host' && !(addKind.value === 'site' && sites.value.length))

function addLink() {
  const name = addName.value.trim()
  const l: Link = {}
  switch (addKind.value) {
    case 'site':
      l.site = sites.value.length ? addName.value || sites.value[0] : name
      break
    case 'machine':
      l.machine = name
      break
    default:
      l.host = addHost.value.trim()
      if (addKind.value !== 'host') {
        l[addKind.value] = name
      }
  }
  if (Object.values(l).some((v) => !v) || links.value.some((x) => sameLink(x, l)) || links.value.length >= MAX_LINKS) {
    return
  }
  links.value = [...links.value, l]
  addName.value = ''
}

function removeLink(i: number) {
  links.value = links.value.filter((_, j) => j !== i)
}

async function save() {
  // A task that could not be loaded is never saved as a new one.
  if (editing.value && !original.value) {
    return
  }
  busy.value = true
  const f = {
    title: title.value.trim(),
    priority: priority.value,
    tags: splitTags(tags.value),
    due: due.value || undefined,
    repeat: due.value ? repeat.value : '',
    links: links.value,
  } as const
  try {
    let target = ''
    if (original.value) {
      await updateTask(original.value, { ...f, tags: [...f.tags], links: [...f.links] }, body.value)
      target = original.value.id
    } else {
      target = (await createTask({ ...f, tags: [...f.tags], links: [...f.links] }, body.value, fromFinding.value ? 'finding' : undefined)).id
    }
    await router.push(`/tasks/${encodeURIComponent(target)}`)
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}

// The task of the address, not the loaded one: "Cancel" leads back to it also while it loads.
const back = computed(() => (editing.value ? `/tasks/${encodeURIComponent(String(route.params.id))}` : '/tasks'))
</script>

<template>
  <section class="page task-edit">
    <UiPageHeader
      :title="editing ? t('tasks.form.editTitle') : t('tasks.form.newTitle')"
      variant="detail"
      icon="task"
      :path="[{ label: t('tasks.title'), to: '/tasks' }]"
    />
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="fromFinding"
      tone="info"
    >
      {{ t('tasks.form.fromFinding') }}
    </UiNotice>
    <form
      :id="`${id}-form`"
      class="task-form"
      @submit.prevent="save"
    >
      <UiTextField
        v-model="title"
        :label="t('tasks.form.title')"
        required
        autocomplete="off"
      />
      <div class="row">
        <UiSelectField
          v-model="priority"
          :label="t('tasks.form.priority')"
          :options="priorityOptions"
        />
        <UiTextField
          v-model="due"
          type="date"
          :label="t('tasks.form.due')"
          :hint="t('tasks.form.dueHint')"
        />
        <UiSelectField
          v-model="repeat"
          :label="t('tasks.form.repeat')"
          :options="repeatOptions"
          :hint="t('tasks.form.repeatHint')"
          :disabled="!due"
        />
      </div>
      <UiTextField
        v-model="tags"
        :label="t('tasks.form.tags')"
        :hint="t('tasks.form.tagsHint', { list: SUGGESTED_TAGS.join(', ') })"
        autocomplete="off"
      />
      <UiTextArea
        v-model="body"
        :label="t('tasks.form.body')"
        :hint="t('tasks.form.bodyHint')"
        :rows="10"
        mono
      />
      <UiBox :title="t('tasks.form.links')">
        <p
          v-if="!links.length"
          class="muted"
        >
          {{ t('tasks.form.noLinks') }}
        </p>
        <ul
          v-else
          class="edit-links"
        >
          <li
            v-for="(l, i) in links"
            :key="i"
          >
            <TaskLinks :links="[l]" />
            <UiIconButton
              icon="close"
              :label="t('tasks.form.remove', { name: linkName(l) })"
              @click="removeLink(i)"
            />
          </li>
        </ul>
        <div class="add">
          <UiSelectField
            v-model="addKind"
            :label="t('tasks.form.addKind')"
            :options="kindOptions"
          />
          <UiSelectField
            v-if="needsHost && hostOptions.length"
            v-model="addHost"
            :label="t('tasks.form.addHost')"
            :options="hostOptions"
          />
          <UiTextField
            v-else-if="needsHost"
            v-model="addHost"
            :label="t('tasks.form.addHost')"
            autocomplete="off"
          />
          <UiSelectField
            v-if="addKind === 'site' && siteOptions.length"
            v-model="addName"
            :label="t('tasks.kind.site')"
            :options="siteOptions"
          />
          <UiTextField
            v-if="needsName"
            v-model="addName"
            :label="t('tasks.form.addName')"
            autocomplete="off"
            @keydown.enter.prevent="addLink"
          />
          <UiButton
            variant="secondary"
            icon="plus"
            @click="addLink"
          >
            {{ t('tasks.form.add') }}
          </UiButton>
        </div>
      </UiBox>
      <div class="actions">
        <UiButton
          variant="secondary"
          :to="back"
        >
          {{ t('tasks.form.cancel') }}
        </UiButton>
        <UiButton
          variant="primary"
          type="submit"
          :busy="busy"
          :disabled="editing && !original"
        >
          {{ t('tasks.form.save') }}
        </UiButton>
      </div>
    </form>
  </section>
</template>

<style scoped>
.task-edit {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: var(--layout-form-max);
}

.task-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.row,
.add {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  align-items: flex-end;
}

.edit-links {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0 0 var(--space-4);
  padding: 0;
  list-style: none;
}

.edit-links li {
  display: flex;
  gap: var(--space-2);
  align-items: center;
  justify-content: space-between;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  justify-content: flex-end;
}

.muted {
  margin: 0 0 var(--space-4);
  color: var(--color-text-muted);
}
</style>
