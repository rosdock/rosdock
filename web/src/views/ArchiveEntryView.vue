<script setup lang="ts">
// One entry of the archive (B2.4, D-189): the files of a removed stack as the repository keeps
// them, each to read like in the editor; the editor of the entry changes them. A file with
// passwords is listed and never shown. The entry can be restored as a stack, on its host or
// another, or deleted for good: it then stays only in the history of Git.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { formatBytes } from '../agents'
import { ApiError } from '../api'
import ArchiveRestore from '../components/ArchiveRestore.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCodeEditor from '../components/ui/UiCodeEditor.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { languageOf, type EditorFile, type FileContent, type StackFiles } from '../editor'
import { errorText } from '../format'
import { useText } from '../i18n'
import { archiveFilesPath, deleteArchived, getArchive, getArchiveFile, getArchiveFiles, type ArchiveEntry } from '../remove'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const host = computed(() => String(route.params.host ?? ''))
const name = computed(() => String(route.params.name ?? ''))
const files = ref<StackFiles | null>(null)
const entry = ref<ArchiveEntry | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
/** Counts the entries shown, so that an answer for an earlier one lands nowhere. */
let shown = 0

async function load() {
  const mine = shown
  try {
    // The facts of the entry come from the list; without them the files still show.
    const list = getArchive().catch(() => null)
    const f = await getArchiveFiles(host.value, name.value)
    if (mine !== shown) {
      return
    }
    files.value = f
    error.value = null
    missing.value = false
    const l = await list
    if (mine === shown) {
      entry.value = l?.items.find((e) => e.host === host.value && e.name === name.value) ?? null
    }
  } catch (e) {
    if (mine === shown) {
      missing.value = e instanceof ApiError && e.status === 404
      error.value = e
    }
  }
}
onMounted(() => void load())
watch([host, name], () => {
  shown++
  files.value = null
  entry.value = null
  file.value = null
  void load()
})

// The file read, one at a time.
const file = ref<FileContent | null>(null)
const opening = ref('')
const openError = ref('')
async function open(f: EditorFile) {
  const mine = shown
  opening.value = f.path
  openError.value = ''
  try {
    const c = await getArchiveFile(host.value, name.value, f.path)
    if (mine === shown) {
      file.value = c
    }
  } catch (e) {
    if (mine === shown) {
      openError.value = errorText(e, t, te, locale.value)
    }
  } finally {
    if (opening.value === f.path) {
      opening.value = ''
    }
  }
}

const path = computed(() => [{ label: t('archive.title'), to: '/archive' }, { label: name.value }])
const facts = computed<Fact[]>(() => {
  const e = entry.value
  const out: Fact[] = [{ key: 'host', label: t('archive.host'), value: host.value }]
  if (e) {
    out.push({ key: 'archived', label: t('archive.archived'), value: e.archived })
    out.push({ key: 'actor', label: t('archive.actor'), value: e.actor })
    if (e.changed) {
      out.push({ key: 'changed', label: t('archive.changed'), value: e.changed })
    }
    out.push({ key: 'volumes', label: t('archive.volumes'), value: t(e.without_volumes ? 'archive.volumesGone' : 'archive.volumesKept') })
  }
  return out
})
const columns = computed<Column[]>(() => [
  { key: 'path', label: t('stacks.file'), mono: true, wrap: true },
  { key: 'state', label: t('editor.state') },
  { key: 'size', label: t('stacks.size'), align: 'end', mono: true },
  { key: 'actions', label: t('stacks.adopt.actions'), hideLabel: true, action: true },
])

const restorer = ref<InstanceType<typeof ArchiveRestore>>()

// Deleting for good, behind the typed name and, if it was entered a while ago, the password.
const dialog = ref<DialogHandle>()
const typed = ref('')
const deleting = ref(false)
const deleteError = ref('')
function askDelete() {
  typed.value = ''
  deleteError.value = ''
  dialog.value?.open()
}
async function remove() {
  if (typed.value !== name.value || deleting.value) {
    return
  }
  deleting.value = true
  deleteError.value = ''
  try {
    await deleteArchived(host.value, name.value, typed.value)
    dialog.value?.close()
    await router.push({ path: '/archive', query: { deleted: name.value } })
  } catch (e) {
    deleteError.value = errorText(e, t, te, locale.value)
  } finally {
    deleting.value = false
  }
}
const nameError = computed(() => (typed.value && !name.value.startsWith(typed.value) ? t('stacks.remove.nameWrong') : ''))
</script>

<template>
  <section class="page archive-entry">
    <UiPageHeader
      :title="name"
      variant="detail"
      icon="archive"
      :path="path"
    >
      <template
        v-if="entry?.without_volumes"
        #status
      >
        <UiBadge
          tone="warn"
          :label="t('archive.withoutVolumes')"
        />
      </template>
      <template
        v-if="files"
        #actions
      >
        <UiButton
          v-if="entry"
          variant="primary"
          icon="history"
          @click="restorer?.open()"
        >
          {{ t('archive.restore.button') }}
        </UiButton>
        <UiButton
          icon="edit"
          :to="archiveFilesPath(host, name)"
        >
          {{ t('archive.edit') }}
        </UiButton>
        <UiButton
          variant="danger"
          icon="trash"
          @click="askDelete"
        >
          {{ t('archive.delete') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.archive.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="files">
      <UiBox :title="t('archive.about')">
        <UiFacts :facts="facts">
          <template
            v-if="entry"
            #archived
          >
            <TimeText :iso="entry.archived" />
          </template>
          <template
            v-if="entry?.changed"
            #changed
          >
            <TimeText :iso="entry.changed" />
          </template>
        </UiFacts>
      </UiBox>
      <UiBox
        flush
        :title="t('stacks.files')"
      >
        <UiTable
          :columns="columns"
          :rows="files.files"
          :row-key="(f) => f.path"
          :caption="t('stacks.files')"
          :empty="t('archive.noFiles')"
        >
          <template #cell-state="{ row }">
            <span
              v-if="!row.editable && row.why"
              class="quiet"
            >{{ row.why === 'secret' ? t('editor.archiveSecretWhy') : t(`editor.why.${row.why}`) }}</span>
          </template>
          <template #cell-size="{ row }">
            {{ formatBytes(row.size, locale) }}
          </template>
          <template #cell-actions="{ row }">
            <UiButton
              v-if="row.editable"
              size="sm"
              icon="eye"
              :busy="opening === row.path"
              @click="open(row)"
            >
              {{ t('archive.read') }}
            </UiButton>
          </template>
        </UiTable>
        <UiBox
          v-if="files.truncated"
          part
        >
          <p class="quiet archive-note">
            {{ t('editor.truncated') }}
          </p>
        </UiBox>
      </UiBox>
      <UiNotice
        v-if="openError"
        tone="error"
        role="alert"
      >
        {{ openError }}
      </UiNotice>
      <UiBox
        v-if="file"
        :title="file.path"
      >
        <UiCodeEditor
          :key="file.path"
          :model-value="file.content"
          :label="t('editor.textOf', { path: file.path })"
          :language="languageOf(file.path)"
          readonly
        />
      </UiBox>
    </template>
    <ArchiveRestore
      v-if="entry"
      ref="restorer"
      :host="host"
      :name="name"
      :without-volumes="!!entry.without_volumes"
    />
    <UiDialog
      ref="dialog"
      :title="t('archive.deleteTitle', { name })"
      @close="dialog?.close()"
    >
      <p>{{ t('archive.deleteText') }}</p>
      <UiTextField
        v-model="typed"
        :label="t('archive.typeName', { name })"
        :error="nameError"
        autocomplete="off"
        spellcheck="false"
      />
      <UiNotice
        v-if="deleteError"
        tone="error"
        role="alert"
      >
        {{ deleteError }}
      </UiNotice>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="dialog?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="danger"
          icon="trash"
          :disabled="typed !== name"
          :busy="deleting"
          @click="remove"
        >
          {{ t('archive.deleteSubmit') }}
        </UiButton>
      </template>
    </UiDialog>
  </section>
</template>

<style scoped>
.archive-entry {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.archive-note {
  margin: 0;
}
</style>
