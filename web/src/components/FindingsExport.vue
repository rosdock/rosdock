<script setup lang="ts">
// Dialog of the export of the findings (D-146), opened from the page "Findings": what its filters
// show, as a report to read (Markdown) or as a table (CSV), with the text and the advice of every
// finding. The data come from the export of the server, which anonymises them when asked and
// writes every export to the audit log.
import { computed, reactive, ref, useId } from 'vue'
import { download, fileName, madeBy, requestExport } from '../exporting'
import type { FindingFilter } from '../findings'
import { csv, markdown } from '../findingsreport'
import { errorText } from '../format'
import { useText } from '../i18n'
import ExportPrivacy from './ExportPrivacy.vue'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'

/** What a page may call on this dialog through a template ref. */
export interface FindingsExportHandle {
  open: () => void
}

const props = defineProps<{
  /** The filters of the page; the export keeps to them. */
  filter: FindingFilter
  /** The hosts of the findings on the page: those of the export when a host or site is chosen. */
  hosts: string[]
  /** The filters in words; real: with the name of a host or site, which an anonymised report leaves out. */
  chosen: { text: string; real: boolean }[]
  /** How many hidden findings the page has. */
  hidden: number
}>()

const { t, te, locale } = useText()
const id = useId()
const dialog = ref<DialogHandle>()
const form = reactive<{ format: 'md' | 'csv'; hidden: boolean; anonymized: boolean; stackNames: boolean }>({
  format: 'md', hidden: false, anonymized: true, stackNames: true,
})
const busy = ref(false)
const error = ref<unknown>(null)
// As in ExportDialog: closed, the form is not in the page.
const shown = ref(false)
const words = (anonymized: boolean) => props.chosen.filter((c) => !(anonymized && c.real)).map((c) => c.text).join(', ')
const some = computed(() => Boolean(props.filter.host || props.filter.site))

defineExpose<FindingsExportHandle>({
  open() {
    error.value = null
    form.hidden = false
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

async function run() {
  busy.value = true
  error.value = null
  try {
    const data = await requestExport({
      scope: some.value ? 'selection' : 'all',
      hosts: some.value ? props.hosts : [],
      format: form.format,
      anonymized: form.anonymized,
      stack_names: !form.anonymized || form.stackNames,
    })
    const filter = { level: props.filter.level, code: props.filter.code, hidden: form.hidden }
    const filters = words(data.anonymized)
    const head = [...madeBy(data, t), ...(filters ? [t('findings.export.filtered', { filters })] : [])]
    const text = form.format === 'md' ? markdown(data, filter, head, { t, te }) : csv(data, filter, locale.value, { t, te })
    const type = form.format === 'md' ? 'text/markdown;charset=utf-8' : 'text/csv;charset=utf-8'
    download(new Blob([text], { type }), fileName(data, form.format, 'findings'))
    busy.value = false
    close()
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="t('findings.export.title')"
    @close="close"
  >
    <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
    <form
      v-if="shown"
      :id="`${id}-form`"
      class="findings-export"
      @submit.prevent="run"
    >
      <p class="findings-export-text">
        {{ t('findings.export.intro') }}
        <template v-if="chosen.length">
          {{ t('findings.export.filtered', { filters: words(false) }) }}
        </template>
      </p>
      <UiCheckGroup :label="t('export.format')">
        <UiCheck
          v-for="f in ['md', 'csv'] as const"
          :key="f"
          v-model="form.format"
          type="radio"
          :name="`${id}-format`"
          :value="f"
          :label="t(`findings.export.formats.${f}`)"
          :hint="t(`findings.export.formatHints.${f}`)"
        />
      </UiCheckGroup>
      <UiCheck
        v-if="hidden"
        v-model="form.hidden"
        :label="t('findings.export.withHidden', { count: hidden })"
      />
      <ExportPrivacy
        v-model:anonymized="form.anonymized"
        v-model:stack-names="form.stackNames"
      />
      <p class="findings-export-text quiet">
        {{ t('export.logged') }}
      </p>
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ errorText(error, t, te, locale) }}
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
      >
        {{ busy ? t('export.busy') : t('export.start') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.findings-export {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.findings-export-text {
  margin: 0;
}
</style>
