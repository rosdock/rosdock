<script setup lang="ts">
// The update state of a container or an image (D-129): symbol and word, never colour alone
// (D-106). "Upgrade to 1.27" names the higher tag where it is known; a self-built image with
// a newer base says to rebuild. What comes besides, such as a higher tag next to an update,
// goes on a line below in its own look. With "reason" a failed check also says why, in a
// quiet line below.
import { computed } from 'vue'
import { useText } from '../i18n'
import { checkErrorText, stateLabel, stateLook, type UpdateStatus } from '../updates'
import UiBadge from './ui/UiBadge.vue'

const props = defineProps<{
  status: Pick<UpdateStatus, 'state' | 'newer' | 'base' | 'error' | 'moved'>
  /** "pill" for the head of a page, "plain" (the default) in tables. */
  variant?: 'pill' | 'plain'
  /** Show why a check failed. */
  reason?: boolean
}>()

const { t, te } = useText()
const look = computed(() => stateLook(props.status.state))
const label = computed(() => stateLabel(props.status, t, te))
// What else is worth knowing goes on a line of its own, in its own look: a pulled newer image
// under a base, or a higher tag besides an update under the tag.
const extra = computed(() => {
  const s = props.status
  if (s.moved && s.state !== 'moved') {
    return { look: stateLook('moved'), label: t('updates.states.moved.label') }
  }
  if (s.newer && (s.state === 'update' || s.state === 'moved')) {
    return { look: stateLook('newer'), label: t('updates.states.newer.label', { tag: s.newer }) }
  }
  return undefined
})
const why = computed(() => (props.reason && props.status.error ? checkErrorText(props.status.error, t, te) : ''))
</script>

<template>
  <span class="update-state">
    <UiBadge
      :tone="look.tone"
      :icon="look.icon"
      :variant="variant ?? 'plain'"
      :label="label"
    />
    <UiBadge
      v-if="extra"
      :tone="extra.look.tone"
      :icon="extra.look.icon"
      :variant="variant ?? 'plain'"
      :label="extra.label"
    />
    <span
      v-if="why"
      class="update-state-why"
    >{{ why }}</span>
  </span>
</template>

<style scoped>
.update-state {
  display: inline-flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.125rem;
  min-width: 0;
}

.update-state :deep(.ui-badge) {
  white-space: normal;
}

.update-state-why {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
