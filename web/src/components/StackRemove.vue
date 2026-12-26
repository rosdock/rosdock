<script setup lang="ts">
// Removing a stack (B2.4, D-189): the dialog names what goes from the host, the containers and,
// only if the person ticks it, the volumes of the stack, and lets the person choose: move the
// files of the stack into the archive of the repository (the default) or delete them for good.
// Data folders of the stack stay on the host either way. The name of the stack must be typed,
// and the server asks for the password again if it was entered a while ago. The page of the
// job follows.
import { computed, ref, useId } from 'vue'
import { useRouter } from 'vue-router'
import { formatBytes } from '../agents'
import { blocked } from '../deploy'
import { errorText } from '../format'
import { useText } from '../i18n'
import { previewRemove, removeStack, type RemovePreview } from '../remove'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{
  host: string
  stack: string
}>()
const { t, te, locale } = useText()
const router = useRouter()
const dialog = ref<DialogHandle>()
const id = useId()

const preview = ref<RemovePreview | null>(null)
const loading = ref(false)
const busy = ref(false)
const failure = ref('')
const way = ref<'archive' | 'delete'>('archive')
const volumes = ref(false)
const knowLost = ref(false)
const typed = ref('')
/** Counts the openings, so that the answer of an earlier preview does not land in a later one. */
let round = 0

function open() {
  way.value = 'archive'
  volumes.value = false
  knowLost.value = false
  typed.value = ''
  busy.value = false
  dialog.value?.open()
  void load()
}
defineExpose({ open })

async function load() {
  const mine = ++round
  preview.value = null
  failure.value = ''
  loading.value = true
  try {
    const p = await previewRemove(props.host, props.stack)
    if (mine === round) {
      preview.value = p
      // Without the folder in the repository there is nothing to archive.
      if (!p.in_repo) {
        way.value = 'delete'
      }
    }
  } catch (e) {
    if (mine === round) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    if (mine === round) {
      loading.value = false
    }
  }
}

function close() {
  round++
  dialog.value?.close()
}

const hostBlocked = computed(() => (preview.value && blocked(preview.value.deploy) ? preview.value.deploy : ''))
const sizeText = (n: number) => (n >= 0 ? formatBytes(n, locale.value) : t('stacks.remove.sizeUnknown'))
const nameOk = computed(() => typed.value === props.stack)
const canSend = computed(() => !!preview.value && !hostBlocked.value && nameOk.value && (!volumes.value || knowLost.value) && !loading.value)
const nameError = computed(() => (typed.value && !props.stack.startsWith(typed.value) ? t('stacks.remove.nameWrong') : ''))

async function send() {
  if (!canSend.value || busy.value) {
    return
  }
  busy.value = true
  failure.value = ''
  try {
    const res = await removeStack(props.host, props.stack, { confirm: typed.value, archive: way.value === 'archive', volumes: volumes.value && !!preview.value?.volumes_sure })
    close()
    await router.push({ name: 'job', params: { id: res.job } })
  } catch (e) {
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiDialog
    ref="dialog"
    wide
    :title="t('stacks.remove.title', { stack })"
    @close="close"
  >
    <p
      v-if="loading"
      role="status"
    >
      {{ t('stacks.remove.loading') }}
    </p>
    <template v-if="preview">
      <UiNotice
        v-if="hostBlocked"
        tone="info"
      >
        {{ t(`stacks.remove.blocked.${hostBlocked}`) }}
      </UiNotice>
      <h3 class="remove-head">
        {{ t('stacks.remove.onHostTitle', { host }) }}
      </h3>
      <p v-if="preview.containers.length">
        {{ t('stacks.remove.containers', { count: preview.containers.length }) }}
      </p>
      <p v-else>
        {{ t('stacks.remove.noContainers') }}
      </p>
      <ul
        v-if="preview.containers.length"
        class="remove-list"
      >
        <li
          v-for="c in preview.containers"
          :key="c"
        >
          <code>{{ c }}</code>
        </li>
      </ul>
      <p class="quiet">
        {{ t('stacks.remove.filesStay') }}
      </p>

      <h3 class="remove-head">
        {{ t('stacks.remove.volumesTitle') }}
      </h3>
      <template v-if="preview.volumes.length">
        <p>{{ t('stacks.remove.volumesIntro', { count: preview.volumes.length }) }}</p>
        <ul class="remove-list">
          <li
            v-for="v in preview.volumes"
            :key="v.name"
          >
            <code>{{ v.name }}</code>
            <span class="quiet">{{ sizeText(v.size_bytes) }}</span>
          </li>
        </ul>
        <UiCheck
          v-if="preview.volumes_sure"
          v-model="volumes"
          :label="t('stacks.remove.volumes')"
          :hint="t('stacks.remove.volumesHint')"
        />
        <p v-else>
          {{ t('stacks.remove.volumesUnsure') }}
        </p>
        <UiNotice
          v-if="volumes && preview.volumes_sure"
          tone="warn"
        >
          <div class="lines">
            <span>{{ t('stacks.remove.volumesWarn') }}</span>
            <UiCheck
              v-model="knowLost"
              :label="t('stacks.remove.knowLost')"
            />
          </div>
        </UiNotice>
      </template>
      <p v-else>
        {{ t('stacks.remove.noVolumes') }}
      </p>

      <h3 class="remove-head">
        {{ t('stacks.remove.repoTitle') }}
      </h3>
      <UiCheckGroup :label="t('stacks.remove.repoWay')">
        <UiCheck
          v-model="way"
          type="radio"
          value="archive"
          :name="`${id}-way`"
          :disabled="!preview.in_repo"
          :label="t('stacks.remove.archive')"
          :hint="preview.in_repo ? t('stacks.remove.archiveHint') : t('stacks.remove.archiveNone')"
        />
        <UiCheck
          v-model="way"
          type="radio"
          value="delete"
          :name="`${id}-way`"
          :label="t('stacks.remove.delete')"
          :hint="preview.in_repo ? t('stacks.remove.deleteHint') : t('stacks.remove.deleteHostOnly')"
        />
      </UiCheckGroup>

      <UiTextField
        v-model="typed"
        class="remove-name"
        :label="t('stacks.remove.typeName', { stack })"
        :error="nameError"
        autocomplete="off"
        spellcheck="false"
      />
    </template>
    <UiNotice
      v-if="failure"
      tone="error"
      role="alert"
    >
      {{ failure }}
    </UiNotice>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="close"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="danger"
        :icon="way === 'archive' ? 'archive' : 'trash'"
        :disabled="!canSend"
        :busy="busy || loading"
        @click="send"
      >
        {{ way === 'archive' ? t('stacks.remove.submitArchive') : t('stacks.remove.submitDelete') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.remove-head {
  margin: 0;
  font-size: var(--text-md);
}

.remove-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin: 0;
  padding-inline-start: var(--space-5);
}

.remove-list li {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-2);
  overflow-wrap: anywhere;
}

.remove-name {
  margin-top: var(--space-2);
}
</style>
