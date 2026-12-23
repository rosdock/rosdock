<script setup lang="ts">
// Who looks a name up (D-186): the agents of the site of its host always do; here more agents,
// such as those of another site, look it up too, to see what their DNS servers answer.
import { computed, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'
import { type DomainLooker, type DomainRow, sameSite, setAlsoFrom } from '../domains'
import { errorText } from '../format'
import { useText } from '../i18n'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{ lookers: DomainLooker[] }>()
const emit = defineEmits<{ saved: [] }>()
const { t, te, locale } = useText()
const id = useId()
const dialog = ref<DialogHandle>()
const row = ref<DomainRow | null>(null)
const chosen = ref<string[]>([])
const busy = ref(false)
const formError = ref('')

/** Every agent that looks names up, and those the settings name that do not look up now. */
const choices = computed(() => {
  const r = row.value
  if (!r) {
    return []
  }
  const all: DomainLooker[] = [...props.lookers]
  for (const a of r.also_from) {
    if (!all.some((l) => l.host === a)) {
      all.push({ host: a })
    }
  }
  return all.map((l) => {
    const known = props.lookers.some((x) => x.host === l.host)
    const anyway = known && sameSite(l, r.host, r.site)
    let hint = l.site ? t('domains.alsoFrom.site', { site: l.site }) : t('domains.alsoFrom.noSite')
    if (anyway) {
      hint = t('domains.alsoFrom.anyway')
    } else if (!known) {
      hint = t('domains.alsoFrom.notLooking')
    }
    return { host: l.host, hint, anyway }
  })
})

function open(r: DomainRow) {
  row.value = r
  // The agents of the same site check it anyway: their boxes stand ticked and locked.
  const anyway = props.lookers.filter((l) => sameSite(l, r.host, r.site)).map((l) => l.host)
  chosen.value = [...new Set([...r.also_from, ...anyway])]
  formError.value = ''
  dialog.value?.open()
}
function close() {
  dialog.value?.close()
  row.value = null
}
async function save() {
  const r = row.value
  if (!r || busy.value) {
    return
  }
  busy.value = true
  formError.value = ''
  try {
    // An agent of the same site looks it up anyway: it needs no entry.
    const anyway = new Set(choices.value.filter((c) => c.anyway).map((c) => c.host))
    await setAlsoFrom(r.name, chosen.value.filter((a) => !anyway.has(a)))
    close()
    emit('saved')
  } catch (e) {
    formError.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

defineExpose({ open })
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="t('domains.alsoFrom.title', { name: row?.name ?? '' })"
    @close="close"
  >
    <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
    <form
      v-if="row"
      :id="`${id}-form`"
      class="domain-also"
      @submit.prevent="save"
    >
      <p>{{ row.site ? t('domains.alsoFrom.introSite', { site: row.site }) : t('domains.alsoFrom.introHost', { host: row.host }) }}</p>
      <UiNotice
        v-if="!choices.length"
        tone="info"
      >
        {{ t('domains.alsoFrom.none') }}
        <RouterLink to="/settings/integrations">
          {{ t('domains.toSettings') }}
        </RouterLink>
      </UiNotice>
      <UiCheckGroup
        v-else
        :label="t('domains.alsoFrom.agents')"
      >
        <UiCheck
          v-for="c in choices"
          :key="c.host"
          v-model="chosen"
          :value="c.host"
          :label="c.host"
          :hint="c.hint"
          :disabled="c.anyway"
        />
      </UiCheckGroup>
      <UiNotice
        v-if="formError"
        tone="error"
        role="alert"
      >
        {{ formError }}
      </UiNotice>
    </form>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="close"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        type="submit"
        :form="`${id}-form`"
        :disabled="busy || !choices.length"
      >
        {{ t('domains.alsoFrom.save') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.domain-also {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.domain-also p {
  margin: 0;
}
</style>
