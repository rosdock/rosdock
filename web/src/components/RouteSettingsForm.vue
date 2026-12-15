<script setup lang="ts">
// The route settings of one level (D-117): internet access, VPN ranges, proxies (only a host)
// and login services of one's own (not a site). Each save is a commit and an audit entry; a
// field left empty takes the value of the level above, which the form names.
import { computed, reactive, watch } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import {
  AUTH_KINDS,
  EXPOSURES,
  formOf,
  INBOUNDS,
  inheritedAuth,
  inheritedInternet,
  inheritedVPN,
  levelOf,
  OUTBOUNDS,
  PROXY_KINDS,
  putRouteSettings,
  twice,
  type Inherited,
  type RouteForm,
  type RouteLevel,
  type RouteLevels,
  type SettingsLevel,
} from '../routes'
import UiButton from './ui/UiButton.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextArea from './ui/UiTextArea.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{
  level: SettingsLevel
  /** The site or the host; empty for all hosts. */
  name?: string
  levels: RouteLevels
}>()
const emit = defineEmits<{ saved: [] }>()

const { t, te, locale } = useText()

const own = computed<RouteLevel>(() => {
  const empty: RouteLevel = { internet: { inbound: '', outbound: '' }, vpn_cidrs: [], proxies: {}, auth_providers: {} }
  switch (props.level) {
    case 'site':
      return props.levels.site_level ?? empty
    case 'agent':
      return props.levels.agent ?? empty
    default:
      return props.levels.global
  }
})
const form = reactive<RouteForm>(formOf(own.value))
watch(own, (l) => Object.assign(form, formOf(l)))
const state = reactive<{ busy: boolean; error: unknown; saved: boolean }>({ busy: false, error: null, saved: false })

/** Examples in the fields; the same in every language. */
const ex = { vpn: '10.8.0.0/24', container: 'traefik', entrypoint: 'websecure', name: 'my-sso' }

// What the level takes from above when a field stays empty.
const inherited = computed(() => inheritedInternet(props.levels, props.level))
const vpnAbove = computed(() => inheritedVPN(props.levels, props.level))
const authAbove = computed(() => inheritedAuth(props.levels, props.level))

function inheritText(i: Inherited<string>, word: string): string {
  switch (i.from) {
    case 'site':
      return t('routeSettings.inheritSite', { site: props.levels.site ?? '', value: word })
    case 'global':
      return t('routeSettings.inheritGlobal', { value: word })
    default:
      return t('routeSettings.inheritDefault', { value: word })
  }
}
const inboundOptions = computed<Option[]>(() => [
  { value: '', label: inheritText(inherited.value.inbound, t(`routeSettings.in.${inherited.value.inbound.value}`)) },
  ...INBOUNDS.map((v) => ({ value: v, label: t(`routeSettings.in.${v}`) })),
])
const outboundOptions = computed<Option[]>(() => [
  { value: '', label: inheritText(inherited.value.outbound, t(`routeSettings.out.${inherited.value.outbound.value}`)) },
  ...OUTBOUNDS.map((v) => ({ value: v, label: t(`routeSettings.out.${v}`) })),
])
const kindOptions = computed<Option[]>(() => [
  { value: '', label: t('routeSettings.kindAuto') },
  ...PROXY_KINDS.map((k) => ({ value: k, label: k === 'none' ? t('routeSettings.kindNone') : te(`routes.kinds.${k}`) ? t(`routes.kinds.${k}`) : k })),
])
const exposureOptions = computed<Option[]>(() => EXPOSURES.map((e) => ({ value: e, label: t(`routes.exp.${e}`) })))
const authKindOptions = computed<Option[]>(() => AUTH_KINDS.map((k) => ({ value: k, label: t(`routeSettings.authKinds.${k}`) })))

const doubled = computed(() => twice(form))
const scopeHint = computed(() => t(`routeSettings.scope.${props.level}`))

function addProxy() {
  form.proxies.push({ container: '', kind: '', entrypoints: [] })
}
function addAuth() {
  form.auth.push({ name: '', kind: 'login', middlewares: '', urls: '', images: '' })
}

async function save() {
  if (doubled.value) {
    return
  }
  Object.assign(state, { busy: true, saved: false, error: null })
  try {
    await putRouteSettings(props.level, props.name ?? '', levelOf(form))
    state.saved = true
    emit('saved')
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}
</script>

<template>
  <form
    class="rs-form"
    @submit.prevent="save"
  >
    <p class="rs-hint">
      {{ scopeHint }}
    </p>
    <fieldset class="rs-group">
      <legend>{{ t('routeSettings.internet') }}</legend>
      <div class="rs-grid">
        <UiSelectField
          v-model="form.inbound"
          :label="t('routeSettings.inbound')"
          :hint="t('routeSettings.inboundHint')"
          :options="inboundOptions"
        />
        <UiSelectField
          v-model="form.outbound"
          :label="t('routeSettings.outbound')"
          :hint="t('routeSettings.outboundHint')"
          :options="outboundOptions"
        />
      </div>
    </fieldset>

    <fieldset class="rs-group">
      <legend>{{ t('routeSettings.vpn') }}</legend>
      <UiTextArea
        v-model="form.vpn"
        :label="t('routeSettings.vpnRanges')"
        :hint="t('routeSettings.vpnHint', { example: ex.vpn })"
        mono
        spellcheck="false"
      />
      <p
        v-if="vpnAbove.length"
        class="rs-hint"
      >
        {{ t('routeSettings.vpnAbove', { list: vpnAbove.join(', ') }) }}
      </p>
    </fieldset>

    <fieldset
      v-if="level === 'agent'"
      class="rs-group"
    >
      <legend>{{ t('routeSettings.proxies') }}</legend>
      <p class="rs-hint">
        {{ t('routeSettings.proxiesHint') }}
      </p>
      <p
        v-if="form.proxies.length === 0"
        class="rs-hint"
      >
        {{ t('routeSettings.noProxies') }}
      </p>
      <fieldset
        v-for="(p, i) in form.proxies"
        :key="i"
        class="rs-item"
      >
        <legend>{{ p.container || t('routeSettings.newProxy') }}</legend>
        <div class="rs-grid">
          <UiTextField
            v-model="p.container"
            :label="t('routeSettings.container')"
            :placeholder="ex.container"
            autocomplete="off"
            spellcheck="false"
            required
          />
          <UiSelectField
            v-model="p.kind"
            :label="t('routeSettings.kind')"
            :options="kindOptions"
          />
        </div>
        <p class="rs-hint">
          {{ t('routeSettings.entrypointsHint') }}
        </p>
        <div
          v-for="(e, j) in p.entrypoints"
          :key="j"
          class="rs-row"
        >
          <UiTextField
            v-model="e.name"
            :label="t('routeSettings.entrypoint')"
            :placeholder="ex.entrypoint"
            autocomplete="off"
            spellcheck="false"
            required
          />
          <UiSelectField
            v-model="e.exposure"
            :label="t('routeSettings.exposure')"
            :options="exposureOptions"
          />
          <UiButton
            size="sm"
            variant="quiet"
            class="rs-end"
            :aria-label="t('routeSettings.removeEntrypoint', { name: e.name || j + 1 })"
            @click="p.entrypoints.splice(j, 1)"
          >
            {{ t('machines.form.remove') }}
          </UiButton>
        </div>
        <div class="rs-row">
          <UiButton
            size="sm"
            icon="plus"
            @click="p.entrypoints.push({ name: '', exposure: 'lan' })"
          >
            {{ t('routeSettings.addEntrypoint') }}
          </UiButton>
          <UiButton
            size="sm"
            variant="quiet"
            :aria-label="t('routeSettings.removeProxy', { name: p.container || i + 1 })"
            @click="form.proxies.splice(i, 1)"
          >
            {{ t('machines.form.remove') }}
          </UiButton>
        </div>
      </fieldset>
      <div>
        <UiButton
          icon="plus"
          @click="addProxy"
        >
          {{ t('routeSettings.addProxy') }}
        </UiButton>
      </div>
    </fieldset>

    <fieldset
      v-if="level !== 'site'"
      class="rs-group"
    >
      <legend>{{ t('routeSettings.auth') }}</legend>
      <p class="rs-hint">
        {{ t('routeSettings.authHint') }}
      </p>
      <p
        v-if="authAbove.length"
        class="rs-hint"
      >
        {{ t('routeSettings.authAbove', { list: authAbove.join(', ') }) }}
      </p>
      <p
        v-if="form.auth.length === 0"
        class="rs-hint"
      >
        {{ t('routeSettings.noAuth') }}
      </p>
      <fieldset
        v-for="(a, i) in form.auth"
        :key="i"
        class="rs-item"
      >
        <legend>{{ a.name || t('routeSettings.newAuth') }}</legend>
        <div class="rs-grid">
          <UiTextField
            v-model="a.name"
            :label="t('routeSettings.authName')"
            :hint="t('routeSettings.authNameHint')"
            :placeholder="ex.name"
            autocomplete="off"
            spellcheck="false"
            required
          />
          <UiSelectField
            v-model="a.kind"
            :label="t('routeSettings.kind')"
            :options="authKindOptions"
          />
        </div>
        <p class="rs-hint">
          {{ t('routeSettings.matchHint') }}
        </p>
        <div class="rs-grid">
          <UiTextArea
            v-model="a.middlewares"
            :label="t('routeSettings.middlewares')"
            :hint="t('routeSettings.middlewaresHint')"
            mono
            spellcheck="false"
          />
          <UiTextArea
            v-model="a.urls"
            :label="t('routeSettings.urls')"
            :hint="t('routeSettings.urlsHint')"
            mono
            spellcheck="false"
          />
          <UiTextArea
            v-model="a.images"
            :label="t('routeSettings.images')"
            :hint="t('routeSettings.imagesHint')"
            mono
            spellcheck="false"
          />
        </div>
        <div class="rs-row">
          <UiButton
            size="sm"
            variant="quiet"
            :aria-label="t('routeSettings.removeAuth', { name: a.name || i + 1 })"
            @click="form.auth.splice(i, 1)"
          >
            {{ t('machines.form.remove') }}
          </UiButton>
        </div>
      </fieldset>
      <div>
        <UiButton
          icon="plus"
          @click="addAuth"
        >
          {{ t('routeSettings.addAuth') }}
        </UiButton>
      </div>
    </fieldset>

    <UiNotice
      v-if="doubled"
      tone="warn"
      role="alert"
    >
      {{ t('routeSettings.twice', { name: doubled }) }}
    </UiNotice>
    <UiNotice
      v-if="state.error"
      tone="error"
      role="alert"
    >
      {{ errorText(state.error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="state.saved"
      tone="ok"
      role="status"
    >
      {{ t('routeSettings.saved') }}
    </UiNotice>
    <div class="rs-row">
      <UiButton
        variant="primary"
        type="submit"
        :busy="state.busy"
        :disabled="!!doubled"
      >
        {{ t('routeSettings.save') }}
      </UiButton>
    </div>
  </form>
</template>

<style scoped>
.rs-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: 56rem;
}

.rs-group {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.rs-group > legend {
  margin-bottom: var(--space-1);
  padding: 0;
  font-weight: var(--weight-strong);
}

.rs-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* One proxy or login service: its own frame, so that the fields of two do not run together. */
.rs-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
}

.rs-item > legend {
  padding: 0 var(--space-1);
  font-weight: var(--weight-medium);
}

.rs-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 14rem), 1fr));
  gap: var(--space-3);
}

.rs-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2);
}

.rs-end {
  margin-bottom: var(--space-1);
}
</style>
