<script setup lang="ts">
// The update state of a container's image on its page (D-129): the state with what it means,
// when rosdock last asked the registry, the build dates and, for a self-built image, its base.
// The labels that steer the check stand here too, so that the state can be understood.
import { computed } from 'vue'
import { useText } from '../i18n'
import { shortRef, stateText, type UpdateStatus } from '../updates'
import TimeText from './TimeText.vue'
import UpdateState from './UpdateState.vue'
import UiBox from './ui/UiBox.vue'
import UiExternalLink from './ui/UiExternalLink.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import { RouterLink } from 'vue-router'

const props = defineProps<{ status: UpdateStatus }>()
const { t, te } = useText()

const text = computed(() => stateText(props.status, t, te))
const facts = computed<Fact[]>(() => {
  const s = props.status
  return [
    { key: 'state', label: t('updates.state') },
    { key: 'ref', label: t('containerUpdate.ref'), value: s.ref ? shortRef(s.ref) : null, mono: true },
    { key: 'base', label: t('containerUpdate.base'), value: s.base ? shortRef(s.base) : null, mono: true },
    { key: 'baseFrom', label: t('containerUpdate.baseFrom'), value: s.base_file || (s.base_from === 'label' ? t('containerUpdate.baseLabel') : s.base_from === 'oci' ? t('containerUpdate.baseOci') : null), mono: Boolean(s.base_file) },
    { key: 'registry', label: t('containerUpdate.registry'), value: s.state === 'skip' && s.registry ? s.registry : null, mono: true },
    { key: 'since', label: t('containerUpdate.since') },
    { key: 'created', label: t('containerUpdate.created') },
    { key: 'baseCreated', label: t('containerUpdate.baseCreated') },
    { key: 'checked', label: t('updates.checked') },
    { key: 'changelog', label: t('updates.changelog'), value: s.changelog ?? null },
    { key: 'mode', label: t('containerUpdate.mode'), value: s.mode ? `rosdock.update: ${s.mode}` : null, mono: true },
    { key: 'pattern', label: t('containerUpdate.pattern'), value: s.pattern ? `rosdock.update.tags: ${s.pattern}` : null, mono: true },
  ]
})
const has = (key: 'since' | 'created' | 'base_created' | 'checked') => Boolean(props.status[key])
</script>

<template>
  <UiBox :title="t('containerUpdate.title')">
    <UiFacts :facts="facts">
      <template #state>
        <span class="lines">
          <UpdateState
            :status="status"
            reason
          />
          <span
            v-if="text"
            class="quiet"
          >{{ text }}</span>
          <RouterLink to="/updates">{{ t('containerUpdate.all') }}</RouterLink>
        </span>
      </template>
      <template
        v-if="has('since')"
        #since
      >
        <TimeText :iso="status.since" />
      </template>
      <template
        v-if="has('created')"
        #created
      >
        <TimeText :iso="status.created" />
      </template>
      <template
        v-if="has('base_created')"
        #baseCreated
      >
        <TimeText :iso="status.base_created" />
      </template>
      <template
        v-if="has('checked')"
        #checked
      >
        <TimeText :iso="status.checked" />
      </template>
      <template
        v-if="status.changelog"
        #changelog
      >
        <UiExternalLink
          :href="status.changelog"
          :new-tab="t('common.newTab')"
        >
          {{ status.changelog }}
        </UiExternalLink>
      </template>
    </UiFacts>
  </UiBox>
</template>
