<script setup lang="ts">
// Colour picker (6.21, D-97): one of the 24 tones of the palette or any #rrggbb. The text on
// the colour is picked by rosdock, so the preview shows it as it will look. "" means automatic.
import { computed, ref, useId, watch } from 'vue'
import { isColor, textOn } from '../colors'
import AppIcon from './AppIcon.vue'
import { useText } from '../i18n'

const props = defineProps<{ modelValue: string; palette: string[]; label: string; autoLabel?: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useText()
const id = useId()

const free = ref(props.modelValue)
watch(
  () => props.modelValue,
  (v) => {
    free.value = v
  },
)
const example = '#2f6fdf'
const preview = computed(() => (isColor(props.modelValue) ? props.modelValue : ''))

function pick(c: string) {
  emit('update:modelValue', c)
}

function typed() {
  const v = free.value.trim()
  if (v === '' || isColor(v)) {
    emit('update:modelValue', v.toLowerCase())
  }
}
</script>

<template>
  <fieldset class="color-picker">
    <legend>{{ label }}</legend>
    <div
      class="swatches"
      role="group"
      :aria-label="t('colors.palette')"
    >
      <button
        v-for="c in palette"
        :key="c"
        type="button"
        class="swatch-button"
        :style="{ background: c, color: textOn(c) }"
        :aria-label="c"
        :aria-pressed="modelValue.toLowerCase() === c"
        @click="pick(c)"
      >
        <AppIcon
          v-if="modelValue.toLowerCase() === c"
          name="ok"
        />
      </button>
    </div>
    <label :for="`${id}-free`">{{ t('colors.free') }}</label>
    <input
      :id="`${id}-free`"
      v-model.trim="free"
      type="text"
      autocomplete="off"
      spellcheck="false"
      :placeholder="example"
      :aria-invalid="free !== '' && !isColor(free)"
      @change="typed"
      @blur="typed"
    >
    <p
      v-if="free !== '' && !isColor(free)"
      class="hint tag-error"
    >
      {{ t('colors.invalid') }}
    </p>
    <div class="color-preview">
      <span
        v-if="preview"
        class="chip"
        :style="{ background: preview, color: textOn(preview) }"
      >{{ t('colors.preview') }}</span>
      <span
        v-else
        class="muted"
      >{{ autoLabel ?? t('colors.auto') }}</span>
      <button
        v-if="modelValue"
        type="button"
        class="secondary"
        @click="pick('')"
      >
        {{ t('colors.reset') }}
      </button>
    </div>
  </fieldset>
</template>
