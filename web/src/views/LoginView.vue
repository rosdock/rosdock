<script setup lang="ts">
// Login page (prompt 5.2): public, contains no data (D-11). The field for the one-time
// code is always there and optional, so the page does not tell whether TOTP is set up.
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import signet from '../assets/signet.svg'
import signetWhite from '../assets/signet-white.svg'
import LanguageSelect from '../components/LanguageSelect.vue'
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
  <main class="login">
    <form
      class="card login-card"
      @submit.prevent="submit"
    >
      <picture>
        <source
          :srcset="signetWhite"
          media="(prefers-color-scheme: dark)"
        >
        <img
          :src="signet"
          alt=""
          width="112"
          height="112"
        >
      </picture>
      <h1>{{ t('app.name') }}</h1>
      <p class="muted">
        {{ t('login.intro') }}
      </p>
      <label for="password">{{ t('login.password') }}</label>
      <input
        id="password"
        v-model="password"
        type="password"
        autocomplete="current-password"
        required
        autofocus
      >
      <label for="totp">{{ t('login.totp') }}</label>
      <input
        id="totp"
        v-model="totp"
        type="text"
        inputmode="numeric"
        autocomplete="one-time-code"
        pattern="[0-9]{6}"
        maxlength="6"
        aria-describedby="totp-hint"
      >
      <p
        id="totp-hint"
        class="hint"
      >
        {{ t('login.totpHint') }}
      </p>
      <p
        v-if="error"
        class="error"
        role="alert"
      >
        {{ error }}
      </p>
      <button
        type="submit"
        :disabled="busy"
      >
        {{ busy ? t('login.busy') : t('login.submit') }}
      </button>
      <LanguageSelect />
    </form>
  </main>
</template>
