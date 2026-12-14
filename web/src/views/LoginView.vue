<script setup lang="ts">
// Login page (prompt 5.2): public, contains no data (D-11). The field for the one-time
// code is always there and optional, so the page does not tell whether TOTP is set up.
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AuthFrame from '../components/AuthFrame.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { safeNext } from '../router'
import { login } from '../session'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const password = ref('')
const totp = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await login(password.value, totp.value.trim())
    password.value = ''
    await router.replace(safeNext(route.query.next))
  } catch (e) {
    error.value = errorText(e, t, te, locale.value)
    totp.value = ''
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AuthFrame :title="t('app.name')">
    <form
      class="login-form"
      @submit.prevent="submit"
    >
      <p class="login-intro">
        {{ t('login.intro') }}
      </p>
      <UiTextField
        v-model="password"
        type="password"
        :label="t('login.password')"
        autocomplete="current-password"
        required
        autofocus
      />
      <UiTextField
        v-model="totp"
        :label="t('login.totp')"
        :hint="t('login.totpHint')"
        inputmode="numeric"
        autocomplete="one-time-code"
        pattern="[0-9]{6}"
        maxlength="6"
        width="8rem"
      />
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ error }}
      </UiNotice>
      <UiButton
        variant="primary"
        type="submit"
        :busy="busy"
      >
        {{ busy ? t('login.busy') : t('login.submit') }}
      </UiButton>
    </form>
  </AuthFrame>
</template>

<style scoped>
.login-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.login-intro {
  margin: 0;
  color: var(--color-text-muted);
  text-align: center;
}
</style>
