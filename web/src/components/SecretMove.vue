<script setup lang="ts">
// "Take over as a secret" at the finding repo.secret (D-163): the password of a Compose file
// that is in the repository already goes encrypted into the .env of its stack, and the file
// gets ${NAME} in its place, in one commit. The server says first whether the value can move and
// proposes a name; the old value stays in the history of the repository, which the dialog says.
import { computed, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'
import { errorText } from '../format'
import { useText } from '../i18n'
import { moveOffer, moveSecret, validSecretName, type MoveOffer, type SecretPlace } from '../stacks'
import UiButton from './ui/UiButton.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTextField from './ui/UiTextField.vue'

const emit = defineEmits<{ done: [] }>()
const { t, te, locale } = useText()
const id = useId()

const dialog = ref<DialogHandle>()
const place = ref<SecretPlace | null>(null)
const offer = ref<MoveOffer | null>(null)
const name = ref('')
const failure = ref('')
const busy = ref(false)
const loading = ref(false)

/** Why the value cannot move, in words: a setting of the encryption, or a reason of the server. */
const whyText = computed(() => {
  const why = offer.value?.why ?? ''
  const p = place.value
  if (!why || !p) {
    return ''
  }
  const key = `stacks.move.why.${why}`
  if (te(key)) {
    return t(key, { path: p.path, line: p.line })
  }
  return te(`stacks.adopt.secretWhy.${why}`) ? t(`stacks.adopt.secretWhy.${why}`) : t('stacks.move.why.other')
})
/** How the Compose file names the password afterwards: ${NAME}. */
const reference = computed(() => `\${${name.value.trim() || 'NAME'}}`)
const nameError = computed(() => (name.value.trim() && !validSecretName(name.value.trim()) ? t('stacks.adopt.nameForm') : undefined))

/** Counts the openings: an answer for an earlier one does not overwrite the dialog. */
let opened = 0

async function open(p: SecretPlace) {
  const mine = ++opened
  place.value = p
  offer.value = null
  name.value = ''
  failure.value = ''
  loading.value = true
  dialog.value?.open()
  try {
    const o = await moveOffer(p)
    if (mine !== opened) {
      return
    }
    offer.value = o
    name.value = o.name ?? ''
  } catch (e) {
    if (mine === opened) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    if (mine === opened) {
      loading.value = false
    }
  }
}

async function submit() {
  const p = place.value
  if (!p || busy.value || !offer.value?.movable) {
    return
  }
  if (!validSecretName(name.value.trim())) {
    failure.value = t('stacks.adopt.nameForm')
    return
  }
  busy.value = true
  failure.value = ''
  try {
    await moveSecret(p, name.value.trim())
    dialog.value?.close()
    emit('done')
  } catch (e) {
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

defineExpose({ open })
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="t('stacks.move.title')"
    @close="dialog?.close()"
  >
    <div
      v-if="place"
      class="move-form"
    >
      <p>{{ t(offer?.on_deploy ? 'stacks.move.textConfig' : 'stacks.move.text', { path: place.path, line: place.line, stack: place.stack, host: place.host }) }}</p>
      <p
        v-if="loading"
        class="quiet"
      >
        {{ t('stacks.move.checking') }}
      </p>
      <!-- The form is there only with its submit button, which stands in the footer of the dialog
           and names it with its attribute form: not while the offer is still being checked. -->
      <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
      <form
        v-else-if="offer?.movable"
        :id="`${id}-move`"
        class="move-form"
        @submit.prevent="submit"
      >
        <UiTextField
          v-model="name"
          :label="t('stacks.move.name')"
          :hint="t('stacks.adopt.secretNameHint', { ref: reference })"
          :error="nameError"
          autocomplete="off"
          maxlength="64"
          required
          width="20rem"
        />
        <UiNotice tone="warn">
          {{ t('stacks.move.history') }}
        </UiNotice>
      </form>
      <template v-else-if="offer">
        <UiNotice tone="info">
          {{ whyText }}
        </UiNotice>
        <p v-if="offer.why === 'no-key'">
          <RouterLink to="/settings/encryption">
            {{ t('stacks.adopt.envSetup') }}
          </RouterLink>
        </p>
      </template>
      <UiNotice
        v-if="failure"
        tone="error"
        role="alert"
      >
        {{ failure }}
      </UiNotice>
    </div>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="dialog?.close()"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        v-if="offer?.movable"
        variant="primary"
        type="submit"
        :form="`${id}-move`"
        :busy="busy"
      >
        {{ t('stacks.move.submit') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.move-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
