<script setup lang="ts">
// An invite, shown once (prompt 6.12, 5.11): the token is in no other answer of the server.
// The block to paste writes the Compose file and the token on the new host (D-51).
import { computed, ref } from 'vue'
import type { Invite } from '../agents'
import { useText } from '../i18n'
import TimeText from './TimeText.vue'
import UiButton from './ui/UiButton.vue'
import UiCode from './ui/UiCode.vue'
import UiDetails from './ui/UiDetails.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{ invite: Invite }>()
const { t } = useText()
const tokenCopied = ref(false)

const facts = computed<Fact[]>(() => [
  { key: 'agent', label: t('agents.name'), value: props.invite.agent, mono: true },
  { key: 'expires', label: t('invite.expires') },
  { key: 'addresses', label: t('invite.addresses') },
  { key: 'fingerprint', label: t('invite.fingerprint') },
])

async function copyToken() {
  try {
    await navigator.clipboard.writeText(props.invite.token)
    tokenCopied.value = true
  } catch {
    tokenCopied.value = false
  }
}
</script>

<template>
  <div class="invite">
    <UiNotice tone="warn">
      {{ t('invite.once') }}
    </UiNotice>
    <UiFacts :facts="facts">
      <template #expires>
        <TimeText :iso="invite.expires" />
      </template>
      <template #addresses>
        <span class="lines">
          <code
            v-for="u in invite.server_urls"
            :key="u"
          >{{ u }}</code>
        </span>
      </template>
      <template #fingerprint>
        <code class="invite-wrap">{{ invite.server_fingerprint }}</code>
      </template>
    </UiFacts>
    <h3 class="invite-title">
      {{ t('invite.commands') }}
    </h3>
    <p class="quiet">
      {{ t('invite.commandsHint') }}
    </p>
    <UiCode
      :code="invite.commands"
      :copy-label="t('invite.copyCommands')"
      :copied-label="t('invite.copied')"
      primary
    >
      <template #actions>
        <UiButton
          size="sm"
          icon="copy"
          @click="copyToken"
        >
          {{ tokenCopied ? t('invite.copied') : t('invite.copyToken') }}
        </UiButton>
      </template>
    </UiCode>
    <UiDetails :summary="t('invite.token')">
      <code class="invite-wrap">{{ invite.token }}</code>
    </UiDetails>
  </div>
</template>

<style scoped>
.invite {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
}

.invite-title {
  margin: var(--space-2) 0 0;
  font-size: var(--text-md);
}

.invite-wrap {
  overflow-wrap: anywhere;
}
</style>
