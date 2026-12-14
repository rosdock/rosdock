<script setup lang="ts">
// Colour picker (6.21, D-97): one of the 24 tones of the palette or any #rrggbb. The text on
// the colour is picked by rosdock, so the preview shows it as it will look. "" means automatic.
import { computed, ref, watch } from 'vue'
import { isColor, textOn } from '../colors'
import AppIcon from './AppIcon.vue'
import UiButton from './ui/UiButton.vue'
import UiChip from './ui/UiChip.vue'
import UiTextField from './ui/UiTextField.vue'
import { useText } from '../i18n'

const props = defineProps<{ modelValue: string; palette: string[]; label: string; autoLabel?: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useText()

const free = ref(props.modelValue)
watch(
  () => props.modelValue,
  (v) => {
    free.value = v
  },
)
const example = '#2f6fdf'
const preview = computed(() => (isColor(props.modelValue) ? props.modelValue : ''))
const invalid = computed(() => free.value !== '' && !isColor(free.value))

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
    <legend class="color-picker-label">
      {{ label }}
    </legend>
    <div
      class="color-picker-swatches"
      role="group"
      :aria-label="t('colors.palette')"
    >
      <button
        v-for="c in palette"
        :key="c"
        type="button"
        class="color-picker-swatch"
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
    <UiTextField
      v-model.trim="free"
      :label="t('colors.free')"
      :placeholder="example"
      :error="invalid ? t('colors.invalid') : undefined"
      autocomplete="off"
      spellcheck="false"
      width="10rem"
      @change="typed"
      @blur="typed"
    />
    <div class="color-picker-preview">
      <UiChip
        v-if="preview"
        :label="t('colors.preview')"
        :color="preview"
        :text-color="textOn(preview)"
      />
      <span
        v-else
        class="quiet"
      >{{ autoLabel ?? t('colors.auto') }}</span>
      <UiButton
        v-if="modelValue"
        variant="quiet"
        size="sm"
        @click="pick('')"
      >
        {{ t('colors.reset') }}
      </UiButton>
    </div>
  </fieldset>
</template>

<style scoped>
.color-picker {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.color-picker-label {
  margin-bottom: var(--space-1);
  padding: 0;
  color: var(--color-text);
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
}

.color-picker-swatches {
  display: grid;
  grid-template-columns: repeat(auto-fill, var(--control-height));
  gap: var(--space-1);
}

/* The swatches are as big as a control; the border in the colour of the page keeps two
   neighbours apart, the chosen one gets a dark border and a tick. */
.color-picker-swatch {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: var(--control-height);
  min-width: 0;
  height: var(--control-height);
  min-height: 0;
  padding: 0;
  border: 2px solid var(--color-surface);
  border-radius: var(--radius-sm);
  cursor: pointer;
  outline-offset: 1px;
}

.color-picker-swatch[aria-pressed='true'] {
  border-color: var(--color-text);
}

.color-picker-preview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3);
}
</style>
