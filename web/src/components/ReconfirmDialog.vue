<script setup lang="ts">
// Reconfirmation before dangerous actions (prompt 5.2, architecture 7): every route under
// /api/confirm/ needs it. The API opens this dialog when the server asks for it and sends
// the request again afterwards. Same dialog on every device (prompt 9).
import { computed, ref, useId } from 'vue'
import { setHooks } from '../api'
import { errorText } from '../format'
import { reconfirm, session } from '../session'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const dialog = ref<HTMLDialogElement | null>(null)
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
  dialog.value.showModal()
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
  <dialog
    ref="dialog"
    class="dialog"
    :aria-labelledby="`${id}-title`"
    @cancel.prevent="finish(false)"
  >
    <form
      method="dialog"
      @submit.prevent="submit"
    >
      <h2 :id="`${id}-title`">
        {{ t('reconfirm.title') }}
      </h2>
      <p>{{ t('reconfirm.intro') }}</p>
      <template v-if="ask.text">
        <label :for="`${id}-text`">{{ t('reconfirm.text', { actor: session.info?.actor ?? '' }) }}</label>
        <input
          :id="`${id}-text`"
          v-model="text"
          type="text"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
        >
      </template>
      <template v-else>
        <template v-if="ask.password">
          <label :for="`${id}-password`">{{ t('reconfirm.password') }}</label>
          <input
            :id="`${id}-password`"
            v-model="password"
            type="password"
            autocomplete="current-password"
            required
          >
        </template>
        <template v-if="ask.totp">
          <label :for="`${id}-totp`">{{ t('reconfirm.totp') }}</label>
          <input
            :id="`${id}-totp`"
            v-model="totp"
            type="text"
            inputmode="numeric"
            autocomplete="one-time-code"
            pattern="[0-9]{6}"
            maxlength="6"
            required
          >
        </template>
      </template>
      <p
        v-if="error"
        class="error"
        role="alert"
      >
        {{ error }}
      </p>
      <div class="actions">
        <button
          type="button"
          class="secondary"
          @click="finish(false)"
        >
          {{ t('reconfirm.cancel') }}
        </button>
        <button
          type="submit"
          :disabled="busy"
        >
          {{ t('reconfirm.submit') }}
        </button>
      </div>
    </form>
  </dialog>
</template>
