<script setup lang="ts">
// Restoring an entry of the archive (B2.4, D-189): the entry moves back out of the archive as a
// stack, on the host it was on or another, under its name or another; its .env goes with it,
// still encrypted. Values its Compose files need and its .env does not set are asked for. The
// host checks the stack first; nothing is deployed: the page of the stack follows, and deploying
// it starts it. An entry archived without its data warns that they are gone.
import { computed, nextTick, ref } from 'vue'
import { useRouter } from 'vue-router'
import { errorText } from '../format'
import { listHosts } from '../hosts'
import { useText } from '../i18n'
import { restoreName, stackNameWhy, valueWhy, type CreateResult } from '../newstack'
import { unarchive } from '../remove'
import StackValues from './StackValues.vue'
import UiButton from './ui/UiButton.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{
  /** The host the entry was removed from. */
  host: string
  /** The name of the entry. */
  name: string
  /** It was archived with its volumes deleted. */
  withoutVolumes: boolean
}>()
const { t, te, locale } = useText()
const router = useRouter()
const dialog = ref<DialogHandle>()
const fields = ref<InstanceType<typeof StackValues>>()

const hosts = ref<string[]>([])
const target = ref('')
const stack = ref('')
const missing = ref<string[]>([])
const values = ref<Record<string, string>>({})
const busy = ref(false)
const failure = ref('')
const result = ref<CreateResult | null>(null)
/** Counts the openings, so that the list of an earlier one does not land in a later one. */
let round = 0

async function open() {
  const mine = ++round
  target.value = props.host
  stack.value = restoreName(props.name)
  missing.value = []
  values.value = {}
  failure.value = ''
  result.value = null
  busy.value = false
  dialog.value?.open()
  try {
    const list = (await listHosts({ limit: 500, sort: 'name' })).items.map((h) => h.name)
    if (mine === round) {
      hosts.value = list
    }
  } catch (e) {
    if (mine === round) {
      failure.value = errorText(e, t, te, locale.value)
    }
  }
}
defineExpose({ open })

function close() {
  round++
  dialog.value?.close()
}

// The host it was on stays a choice even when it is no longer known, so that the field shows it;
// the server then says so.
const options = computed<Option[]>(() => {
  const all = hosts.value.includes(props.host) ? hosts.value : [props.host, ...hosts.value]
  return all.map((h) => ({ value: h, label: h === props.host ? t('archive.restore.wasHere', { host: h }) : h }))
})
const nameWhy = computed(() => stackNameWhy(stack.value))
const nameError = computed(() => (stack.value && nameWhy.value ? t(`archive.restore.nameWhy.${nameWhy.value}`) : ''))
const valuesOk = computed(() => missing.value.every((n) => valueWhy(values.value[n] ?? '') === ''))
const canSend = computed(() => !!target.value && !nameWhy.value && valuesOk.value && !busy.value)
/** What it left on the host it was on stays there: another host starts it without it. */
const otherHost = computed(() => target.value !== '' && target.value !== props.host)

async function send() {
  if (!canSend.value) {
    return
  }
  // An answer that comes after the dialog closed lands nowhere, and leads nowhere.
  const mine = round
  busy.value = true
  failure.value = ''
  result.value = null
  try {
    // The stack it becomes is what was sent: the fields may not lead elsewhere afterwards.
    const to = { host: target.value, stack: stack.value }
    const given = Object.fromEntries(missing.value.map((n) => [n, values.value[n] ?? '']))
    const res = await unarchive(props.host, props.name, { ...to, values: given })
    if (mine !== round) {
      return
    }
    if (res.missing.length) {
      // The server names only what is still missing: the names asked before stay with their
      // values, as the files may have changed in between.
      missing.value = [...new Set([...missing.value, ...res.missing])]
      await nextTick()
      void fields.value?.focusFirst()
      return
    }
    if (res.commit) {
      close()
      await router.push({ name: 'stack', params: to, query: { restored: props.name } })
      return
    }
    result.value = res
  } catch (e) {
    if (mine === round) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    if (mine === round) {
      busy.value = false
    }
  }
}
</script>

<template>
  <UiDialog
    ref="dialog"
    wide
    :title="t('archive.restore.title', { name })"
    @close="close"
  >
    <p>{{ t('archive.restore.intro') }}</p>
    <UiNotice
      v-if="withoutVolumes"
      tone="warn"
    >
      {{ t('archive.restore.withoutVolumes', { host }) }}
    </UiNotice>
    <UiSelectField
      v-model="target"
      :label="t('archive.restore.host')"
      :options="options"
      :disabled="busy"
    />
    <UiNotice
      v-if="otherHost"
      tone="info"
    >
      {{ t(withoutVolumes ? 'archive.restore.otherHostFolders' : 'archive.restore.otherHost', { host }) }}
    </UiNotice>
    <UiTextField
      v-model="stack"
      :label="t('archive.restore.name')"
      :hint="t('archive.restore.nameHint')"
      :error="nameError"
      :disabled="busy"
      autocomplete="off"
      spellcheck="false"
    />
    <StackValues
      v-if="missing.length"
      ref="fields"
      v-model="values"
      :names="missing"
    />
    <UiNotice
      v-if="result && (result.error || result.error_hidden)"
      tone="error"
      role="alert"
      :title="t('editor.composeTitle')"
    >
      <span class="lines">
        <span>{{ result.error_hidden ? t('archive.restore.composeHidden') : t('archive.restore.composeText') }}</span>
        <code
          v-if="result.error"
          class="restore-error"
        >{{ result.error }}</code>
      </span>
    </UiNotice>
    <UiNotice
      v-if="failure"
      tone="error"
      role="alert"
    >
      {{ failure }}
    </UiNotice>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="close"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        icon="history"
        :disabled="!canSend"
        :busy="busy"
        @click="send"
      >
        {{ t('archive.restore.submit') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.restore-error {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
