<script setup lang="ts">
// The values a new or restored stack still needs (B2.4, D-189): one field for each variable its
// Compose files read without a default that its .env does not set. The values go into its .env,
// encrypted, so they follow the rules of a value moved there (D-163); a field says what is wrong
// before anything is sent. The values stay in the memory of the page only.
import { computed, ref } from 'vue'
import { useText } from '../i18n'
import { valueWhy } from '../newstack'
import UiCheck from './ui/UiCheck.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{
  names: string[]
}>()
const values = defineModel<Record<string, string>>({ required: true })
const { t } = useText()
const show = ref(false)

/** The error of each field, once something was typed into it. */
const errors = computed(() =>
  Object.fromEntries(
    props.names.map((n) => {
      const v = values.value[n] ?? ''
      const why = v ? valueWhy(v) : ''
      return [n, why ? t(`stackValues.why.${why}`) : '']
    }),
  ),
)

function set(name: string, v: string) {
  values.value = { ...values.value, [name]: v }
}
</script>

<template>
  <div class="stack-values">
    <p>{{ t('stackValues.intro', { count: names.length }) }}</p>
    <UiTextField
      v-for="n in names"
      :key="n"
      :model-value="values[n] ?? ''"
      :label="n"
      :type="show ? 'text' : 'password'"
      :error="errors[n]"
      autocomplete="off"
      spellcheck="false"
      @update:model-value="(v: string) => set(n, v)"
    />
    <UiCheck
      v-model="show"
      :label="t('stackValues.show')"
    />
    <p class="quiet">
      {{ t('stackValues.rules') }}
    </p>
  </div>
</template>

<style scoped>
.stack-values {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.stack-values p {
  margin: 0;
}
</style>
