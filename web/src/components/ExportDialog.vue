<script setup lang="ts">
// Dialog of the export (6.17, D-140), opened from the graph of a host and from the host list.
// It asks for the format, the hosts, whether to anonymise (chosen at first), with that whether
// the stack names stay, and for pictures of several hosts whether one picture or one per host.
// The server builds the data set and logs the export; the file is made here and saved.
import { computed, reactive, ref, useId } from 'vue'
import interURL from '@fontsource-variable/inter/files/inter-latin-wght-normal.woff2?url'
import { useText } from '../i18n'
import { errorText } from '../format'
import {
  base64,
  download,
  makeFile,
  requestExport,
  svgToPNG,
  TOO_BIG,
  type ExportData,
  type ExportFormat,
  type ExportHost,
  type ExportRequest,
  type ExportScope,
  type Pictures,
} from '../exporting'
import { colorsOfPage, renderSVG } from '../exportsvg'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'

/** What a page may call on the export dialog through a template ref. */
export interface ExportHandle {
  open: () => void
}

const props = withDefaults(
  defineProps<{
    /** The host of the graph: the dialog offers it or all hosts. */
    host?: string
    /** The hosts chosen in the list: the dialog offers them or all hosts. */
    selected?: string[]
  }>(),
  { host: undefined, selected: () => [] },
)

const { t, te, locale } = useText()
const id = useId()
const dialog = ref<DialogHandle>()

interface Form {
  format: ExportFormat
  scope: ExportScope
  anonymized: boolean
  stackNames: boolean
  pictures: Pictures
}
const form = reactive<Form>({ format: 'svg', scope: 'all', anonymized: true, stackNames: true, pictures: 'one' })
const busy = ref(false)
const error = ref<unknown>(null)
// The form exists only while the dialog is open: closed, its choices (such as "All hosts")
// would stand beside the controls of the page under the same names.
const shown = ref(false)

const chosen = computed(() => (props.host ? [props.host] : props.selected))
const several = computed(() => form.scope === 'all' || chosen.value.length > 1)
const picture = computed(() => form.format !== 'json')

defineExpose<ExportHandle>({
  open() {
    Object.assign(form, { scope: chosen.value.length ? (props.host ? 'host' : 'selection') : 'all' })
    error.value = null
    shown.value = true
    dialog.value?.open()
  },
})

function close() {
  if (!busy.value) {
    dialog.value?.close()
    shown.value = false
  }
}

/** The font of the UI, loaded once from rosdock itself, for the SVG (6.17: embedded). */
let font: Promise<string | undefined> | null = null
function loadFont(): Promise<string | undefined> {
  font ??= fetch(interURL)
    .then(async (r) => (r.ok ? base64(new Uint8Array(await r.arrayBuffer())) : undefined))
    .catch(() => undefined)
  return font
}

const utcTime = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`

function footer(data: ExportData): string[] {
  const lines = [t('export.footer.made', { instance: data.instance, time: utcTime(data.created) })]
  if (data.anonymized) {
    lines.push(data.stack_names ? `${t('export.footer.anon')} ${t('export.footer.stacks')}` : t('export.footer.anon'))
  }
  return lines
}

async function run() {
  const req: ExportRequest = {
    scope: form.scope,
    hosts: form.scope === 'all' ? [] : chosen.value,
    format: form.format,
    anonymized: form.anonymized,
    stack_names: !form.anonymized || form.stackNames,
    ...(picture.value ? { pictures: several.value ? form.pictures : 'one' } : {}),
  }
  busy.value = true
  error.value = null
  try {
    const [data, f] = await Promise.all([requestExport(req), picture.value ? loadFont() : Promise.resolve(undefined)])
    const colors = colorsOfPage()
    const file = await makeFile(data, req, {
      svg: (hosts: ExportHost[]) =>
        renderSVG(data, hosts, { t, te }, {
          font: f,
          colors,
          footer: footer(data),
          title: t('export.pictureTitle', { hosts: hosts.map((h) => h.name).join(', ') }),
        }),
      png: svgToPNG,
    })
    download(file.blob, file.name)
    busy.value = false
    close()
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}

const errorMessage = computed(() => {
  const e = error.value
  if (!e) {
    return ''
  }
  return e instanceof Error && e.message === TOO_BIG ? t('export.tooBig') : errorText(e, t, te, locale.value)
})
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="t('export.title')"
    @close="close"
  >
    <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
    <form
      v-if="shown"
      :id="`${id}-form`"
      class="export-form"
      @submit.prevent="run"
    >
      <p class="export-intro">
        {{ t('export.intro') }}
      </p>
      <UiCheckGroup :label="t('export.format')">
        <UiCheck
          v-for="f in ['svg', 'png', 'json'] as const"
          :key="f"
          v-model="form.format"
          type="radio"
          :name="`${id}-format`"
          :value="f"
          :label="t(`export.formats.${f}`)"
          :hint="t(`export.formatHints.${f}`)"
        />
      </UiCheckGroup>
      <UiCheckGroup :label="t('export.scope')">
        <UiCheck
          v-if="host"
          v-model="form.scope"
          type="radio"
          :name="`${id}-scope`"
          value="host"
          :label="t('export.scopeHost', { host })"
        />
        <UiCheck
          v-else
          v-model="form.scope"
          type="radio"
          :name="`${id}-scope`"
          value="selection"
          :disabled="!selected.length"
          :label="t('export.scopeSelection', { count: selected.length })"
          :hint="selected.length ? undefined : t('export.scopeSelectionHint')"
        />
        <UiCheck
          v-model="form.scope"
          type="radio"
          :name="`${id}-scope`"
          value="all"
          :label="t('export.scopeAll')"
        />
      </UiCheckGroup>
      <UiCheckGroup
        v-if="picture && several"
        :label="t('export.pictures')"
      >
        <UiCheck
          v-model="form.pictures"
          type="radio"
          :name="`${id}-pictures`"
          value="one"
          :label="t('export.picturesOne')"
        />
        <UiCheck
          v-model="form.pictures"
          type="radio"
          :name="`${id}-pictures`"
          value="each"
          :label="t('export.picturesEach')"
        />
      </UiCheckGroup>
      <UiCheck
        v-model="form.anonymized"
        :label="t('export.anonymize')"
        :hint="t('export.anonymizeHint')"
      />
      <UiCheck
        v-if="form.anonymized"
        v-model="form.stackNames"
        class="export-sub"
        :label="t('export.stackNames')"
        :hint="t('export.stackNamesHint')"
      />
      <UiNotice
        v-if="!form.anonymized"
        tone="warn"
      >
        {{ t('export.realNames') }}
      </UiNotice>
      <p class="export-note">
        {{ t('export.logged') }}
      </p>
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ errorMessage }}
      </UiNotice>
    </form>
    <template #actions>
      <UiButton
        variant="quiet"
        :disabled="busy"
        @click="close"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        type="submit"
        variant="primary"
        icon="download"
        :form="`${id}-form`"
        :busy="busy"
        :disabled="form.scope === 'selection' && !selected.length"
      >
        {{ busy ? t('export.busy') : t('export.start') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.export-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.export-intro,
.export-note {
  margin: 0;
}

.export-note {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* The box for the stack names belongs to the one above it. */
.export-sub {
  margin-top: calc(-1 * var(--space-3));
  margin-inline-start: var(--space-5);
}
</style>
