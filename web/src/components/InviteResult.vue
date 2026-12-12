<script setup lang="ts">
// An invite, shown once (prompt 6.12, 5.11): the token is in no other answer of the server.
// The block to paste writes the Compose file and the token on the new host (D-51).
import { ref } from 'vue'
import type { Invite } from '../agents'
import { useText } from '../i18n'
import AppIcon from './AppIcon.vue'
import TimeText from './TimeText.vue'

defineProps<{ invite: Invite }>()
const { t } = useText()
const copied = ref('')

async function copy(what: 'token' | 'commands', value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = what
  } catch {
    copied.value = ''
  }
}
</script>

<template>
  <div class="invite">
    <p class="banner warn">
      <AppIcon name="warn" /> {{ t('invite.once') }}
    </p>
    <dl class="facts">
      <dt>{{ t('agents.name') }}</dt>
      <dd><code>{{ invite.agent }}</code></dd>
      <dt>{{ t('invite.expires') }}</dt>
      <dd><TimeText :iso="invite.expires" /></dd>
      <dt>{{ t('invite.addresses') }}</dt>
      <dd>
        <code
          v-for="u in invite.server_urls"
          :key="u"
          class="block"
        >{{ u }}</code>
      </dd>
      <dt>{{ t('invite.fingerprint') }}</dt>
      <dd><code class="wrap">{{ invite.server_fingerprint }}</code></dd>
    </dl>
    <h3>{{ t('invite.commands') }}</h3>
    <p class="hint">
      {{ t('invite.commandsHint') }}
    </p>
    <pre class="code"><code>{{ invite.commands }}</code></pre>
    <div class="actions start">
      <button
        type="button"
        @click="copy('commands', invite.commands)"
      >
        <AppIcon name="copy" /> {{ copied === 'commands' ? t('invite.copied') : t('invite.copyCommands') }}
      </button>
      <button
        type="button"
        class="secondary"
        @click="copy('token', invite.token)"
      >
        <AppIcon name="copy" /> {{ copied === 'token' ? t('invite.copied') : t('invite.copyToken') }}
      </button>
    </div>
    <details>
      <summary>{{ t('invite.token') }}</summary>
      <code class="wrap">{{ invite.token }}</code>
    </details>
  </div>
</template>
