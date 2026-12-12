<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { languageName, languages, setLanguage } from '../i18n'

const { t, locale } = useI18n()
const id = useId()

function change(ev: Event) {
  setLanguage((ev.target as HTMLSelectElement).value)
}
</script>

<template>
  <div class="language">
    <label
      :for="id"
      class="visually-hidden"
    >{{ t('header.language') }}</label>
    <select
      :id="id"
      :value="locale"
      @change="change"
    >
      <option
        v-for="lang in languages"
        :key="lang"
        :value="lang"
        :lang="lang"
      >
        {{ languageName(lang) }}
      </option>
    </select>
  </div>
</template>
