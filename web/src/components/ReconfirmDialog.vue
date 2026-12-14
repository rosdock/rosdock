<script setup lang="ts">
// Reconfirmation before dangerous actions (prompt 5.2, architecture 7): every route under
// /api/confirm/ needs it. The API opens this dialog when the server asks for it and sends
// the request again afterwards. Same dialog on every device (prompt 9).
import { computed, ref, useId } from 'vue'
import { setHooks } from '../api'
import { errorText } from '../format'
import { reconfirm, session } from '../session'
import { useText } from '../i18n'
import UiButton from './ui/UiButton.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTextField from './ui/UiTextField.vue'

const { t, te, locale } = useText()
const dialog = ref<DialogHandle>()
const password = ref('')
const totp = ref('')
const text = ref('')
const error = ref('')
const busy = ref(false)
const id = useId()
const ask = computed(() => session.info?.confirm ?? { password: false, totp: false, text: false })

let settle: ((ok: boolean) => void) | null = null
let pending: Promise<boolean> | null = null

// open shows the dialog. Requests that need the confirmation while it is open wait for the
// same answer: one confirmation covers all of them.
function open(): Promise<boolean> {
  if (!session.info || !dialog.value) {
    return Promise.resolve(false)
  }
  if (pending) {
    return pending
  }
  password.value = ''
  totp.value = ''
  text.value = ''
  error.value = ''
  dialog.value.open()
  pending = new Promise((resolve) => {
    settle = resolve
  })
  return pending
}

function finish(ok: boolean) {
  const s = settle
  settle = null
  pending = null
  dialog.value?.close()
  s?.(ok)
}

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await reconfirm(
      ask.value.text ? { text: text.value } : { password: password.value, totp: totp.value },
    )
    finish(true)
  } catch (e) {
    error.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

setHooks({ reconfirm: open })
defineExpose({ open })
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="t('reconfirm.title')"
    @close="finish(false)"
  >
    <form
      :id="`${id}-form`"
      class="reconfirm-form"
      @submit.prevent="submit"
    >
      <p>{{ t('reconfirm.intro') }}</p>
      <UiTextField
        v-if="ask.text"
        v-model="text"
        :label="t('reconfirm.text', { actor: session.info?.actor ?? '' })"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        required
      />
      <template v-else>
        <UiTextField
          v-if="ask.password"
          v-model="password"
          :label="t('reconfirm.password')"
          type="password"
          autocomplete="current-password"
          required
        />
        <UiTextField
          v-if="ask.totp"
          v-model="totp"
          :label="t('reconfirm.totp')"
          inputmode="numeric"
          autocomplete="one-time-code"
          pattern="[0-9]{6}"
          maxlength="6"
          width="8rem"
          required
        />
      </template>
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ error }}
      </UiNotice>
    </form>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="finish(false)"
      >
        {{ t('reconfirm.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        type="submit"
        :form="`${id}-form`"
        :busy="busy"
      >
        {{ t('reconfirm.submit') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.reconfirm-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.reconfirm-form p {
  margin: 0;
}
</style>
