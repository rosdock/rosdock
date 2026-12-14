<script setup lang="ts">
// An address without a page (D-42): said plainly, with the way back to the start.
import { useI18n } from 'vue-i18n'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'

const { t } = useI18n()
</script>

<template>
  <section class="page">
    <UiEmpty
      icon="search"
      :title="t('notFound.title')"
      :level="1"
    >
      {{ t('notFound.text') }}
      <template #action>
        <UiButton
          variant="primary"
          icon="home"
          to="/"
        >
          {{ t('notFound.home') }}
        </UiButton>
      </template>
    </UiEmpty>
  </section>
</template>
