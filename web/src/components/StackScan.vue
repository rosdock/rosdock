<script setup lang="ts">
// How fresh the files of the stacks are (D-150), with a button to read them again, and why they
// are missing: the folder is not mounted, the rosdock of the host is too old. The same on the
// list of a host and on the page of a stack.
import { computed, ref } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { defaultDir, likelyDir, mountLines, scanStacks, type ScanInfo, type Stack } from '../stacks'
import TimeText from './TimeText.vue'
import UiButton from './ui/UiButton.vue'
import UiCode from './ui/UiCode.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{
  host: string
  scan: ScanInfo
  /** All stacks of the host, on their list: to propose their folder and say what is missing. */
  stacks?: Stack[]
}>()
const emit = defineEmits<{ done: [] }>()
const { t, te, locale } = useText()
const busy = ref(false)
const error = ref<unknown>(null)

async function again() {
  busy.value = true
  try {
    await scanStacks(props.host)
    error.value = null
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
    emit('done')
  }
}

const noDir = computed(() => props.scan.code === 'stacks.dir_missing')
const looked = computed(() => props.scan.stacks_dir || defaultDir)
const proposal = computed(() => likelyDir(props.stacks ?? []) || looked.value)
const problem = computed(() => {
  const code = props.scan.code
  if (!code || noDir.value) {
    return ''
  }
  return te(`stacks.codes.${code}`) ? t(`stacks.codes.${code}`) : t('stacks.codes.other', { code })
})
</script>

<template>
  <div class="stack-scan">
    <p class="stack-scan-line">
      <span class="quiet">
        <template v-if="scan.at">
          {{ t('stacks.read') }}: <TimeText :iso="scan.at" />
        </template>
        <template v-else>
          {{ scan.code ? t('stacks.neverRead') : t('stacks.reading') }}
        </template>
      </span>
      <UiButton
        size="sm"
        icon="refresh"
        :busy="busy || scan.running"
        @click="again"
      >
        {{ t('stacks.readAgain') }}
      </UiButton>
    </p>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="problem"
      tone="warn"
    >
      {{ problem }}
    </UiNotice>
    <template v-if="noDir">
      <UiNotice>
        {{ t('stacks.noDir', { dir: looked }) }}
      </UiNotice>
      <p>{{ t('stacks.noDirSteps') }}</p>
      <UiCode
        :code="mountLines(proposal)"
        :copy-label="t('stacks.copy')"
        :copied-label="t('stacks.copied')"
      />
      <p class="quiet">
        {{ t('stacks.noDirOther') }}
      </p>
    </template>
    <UiNotice
      v-if="stacks && scan.skipped?.length"
      tone="warn"
    >
      {{ t('stacks.skipped', { count: scan.skipped.length, names: scan.skipped.join(', ') }) }}
    </UiNotice>
    <UiNotice
      v-if="stacks && scan.truncated"
      tone="warn"
    >
      {{ t('stacks.truncated') }}
    </UiNotice>
  </div>
</template>

<style scoped>
.stack-scan {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
}

.stack-scan > p {
  margin: 0;
}

.stack-scan-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2) var(--space-4);
}
</style>
