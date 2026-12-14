<script setup lang="ts">
// The language of the pages outside the shell (sign-in, failed start); inside, the button for
// zone and language in the top bar takes its place (D-108). Each language by its own name.
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { languageName, languages, setLanguage } from '../i18n'
import UiSelectField from './ui/UiSelectField.vue'

const { t, locale } = useI18n()
const options = languages.map((l) => ({ value: l, label: languageName(l), lang: l }))
const model = computed({
  get: () => locale.value,
  set: (lang: string) => setLanguage(lang),
})
</script>

<template>
  <UiSelectField
    v-model="model"
    :label="t('header.language')"
    :options="options"
    hide-label
    width="10rem"
  />
</template>
