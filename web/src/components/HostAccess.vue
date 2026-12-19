<script setup lang="ts">
// How a person gets to the host to update it by hand (D-145): an ssh address, a page such as
// MeshCentral, and a command of one's own for the stacks of the host. The update window shows
// them; rosdock itself uses none of it.
import { computed, reactive, ref, useId } from 'vue'
import { ApiError } from '../api'
import { errorText } from '../format'
import { putHostAccess, type HostDetail } from '../hosts'
import { useText } from '../i18n'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiExternalLink from './ui/UiExternalLink.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{ host: HostDetail }>()
const emit = defineEmits<{ changed: [] }>()

const { t, te, locale } = useText()
const id = useId()
const dialog = ref<DialogHandle>()
const form = reactive({ ssh: '', url: '', command: '' })
const busy = ref(false)
const error = ref<unknown>(null)

const access = computed(() => props.host.access)
const facts = computed<Fact[]>(() => [
  ...(access.value?.ssh ? [{ key: 'ssh', label: t('host.access.ssh') }] : []),
  ...(access.value?.url ? [{ key: 'url', label: t('host.access.url') }] : []),
  ...(access.value?.command ? [{ key: 'command', label: t('host.access.command') }] : []),
])

/** Each wrong value is named at its field, anything else below the form. */
const codes = { ssh: 'host.ssh.invalid', url: 'host.url.invalid', command: 'host.command.invalid' }
const code = computed(() => (error.value instanceof ApiError ? error.value.code : ''))
const message = computed(() => (error.value ? errorText(error.value, t, te, locale.value) : ''))
const errorOf = (field: keyof typeof codes) => (code.value === codes[field] ? message.value : undefined)
const other = computed(() => (error.value && !Object.values(codes).includes(code.value) ? message.value : ''))

function open() {
  Object.assign(form, { ssh: access.value?.ssh ?? '', url: access.value?.url ?? '', command: access.value?.command ?? '' })
  error.value = null
  dialog.value?.open()
}

async function save() {
  busy.value = true
  error.value = null
  try {
    await putHostAccess(props.host.name, {
      // Whoever types the whole command means its address.
      ssh: form.ssh.trim().replace(/^ssh\s+/, ''),
      url: form.url.trim(),
      command: form.command.trim(),
    })
    dialog.value?.close()
    emit('changed')
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiBox :title="t('host.access.title')">
    <template #intro>
      {{ t('host.access.intro') }}
    </template>
    <UiFacts
      v-if="facts.length"
      :facts="facts"
    >
      <template
        v-if="access?.ssh"
        #ssh
      >
        <a
          v-if="access.ssh_link"
          :href="access.ssh_link"
          class="host-access-value mono"
        >{{ access.ssh }}</a>
      </template>
      <template
        v-if="access?.url"
        #url
      >
        <UiExternalLink
          :href="access.url"
          :new-tab="t('common.newTab')"
        >
          {{ access.url }}
        </UiExternalLink>
      </template>
      <template
        v-if="access?.command"
        #command
      >
        <code class="host-access-value">{{ access.command }}</code>
      </template>
    </UiFacts>
    <div>
      <UiButton
        size="sm"
        @click="open"
      >
        {{ facts.length ? t('host.access.edit') : t('host.access.add') }}
      </UiButton>
    </div>

    <UiDialog
      ref="dialog"
      :title="t('host.access.title')"
      @close="dialog?.close()"
    >
      <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
      <form
        :id="`${id}-access`"
        class="host-access-form"
        @submit.prevent="save"
      >
        <p>{{ t('host.access.optional') }}</p>
        <UiTextField
          v-model="form.ssh"
          :label="t('host.access.ssh')"
          :hint="t('host.access.sshHint')"
          :error="errorOf('ssh')"
          placeholder="root@192.168.1.5"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
        />
        <UiTextField
          v-model="form.url"
          :label="t('host.access.url')"
          :hint="t('host.access.urlHint')"
          :error="errorOf('url')"
          placeholder="https://mesh.example.org"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          inputmode="url"
        />
        <UiTextField
          v-model="form.command"
          :label="t('host.access.command')"
          :hint="t('host.access.commandHint', { placeholder: '{stack}' })"
          :error="errorOf('command')"
          placeholder="./update.sh {stack}"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
        />
        <UiNotice
          v-if="other"
          tone="error"
          role="alert"
        >
          {{ other }}
        </UiNotice>
      </form>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="dialog?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="primary"
          type="submit"
          :form="`${id}-access`"
          :busy="busy"
        >
          {{ t('host.access.save') }}
        </UiButton>
      </template>
    </UiDialog>
  </UiBox>
</template>

<style scoped>
.host-access-value {
  overflow-wrap: anywhere;
}

.host-access-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.host-access-form p {
  margin: 0;
}
</style>
