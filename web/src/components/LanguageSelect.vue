<script setup lang="ts">
// The language as its short code ("DE", "EN"), so the header stays narrow; the name of the
// language in itself is the tooltip of each option.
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
        :title="languageName(lang)"
      >
        {{ lang.toUpperCase() }}
      </option>
    </select>
  </div>
</template>
