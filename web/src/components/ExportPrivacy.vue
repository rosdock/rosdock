<script setup lang="ts">
// The choices of every export about names (6.17, D-140): anonymise, chosen at first, with that
// whether the stack names stay, and a warning when the real names go out.
import { useText } from '../i18n'
import UiCheck from './ui/UiCheck.vue'
import UiNotice from './ui/UiNotice.vue'

const anonymized = defineModel<boolean>('anonymized', { required: true })
const stackNames = defineModel<boolean>('stackNames', { required: true })
const { t } = useText()
</script>

<template>
  <UiCheck
    v-model="anonymized"
    :label="t('export.anonymize')"
    :hint="t('export.anonymizeHint')"
  />
  <UiCheck
    v-if="anonymized"
    v-model="stackNames"
    :label="t('export.stackNames')"
    :hint="t('export.stackNamesHint')"
  />
  <UiNotice
    v-else
    tone="warn"
  >
    {{ t('export.realNames') }}
  </UiNotice>
</template>
