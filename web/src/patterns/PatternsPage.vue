<script setup lang="ts">
// Pattern page of the design system (D-106, D-109): the host page of the approved draft
// built from the components, a list page, and every component on its own. Only the
// development server serves it (web/patterns.html); it never reaches dist/ or the image.
// The texts are sample data in German, like the draft.
import { computed, onMounted, ref } from 'vue'
import AppIcon from '../components/AppIcon.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCheckGroup from '../components/ui/UiCheckGroup.vue'
import UiChip from '../components/ui/UiChip.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiExternalLink from '../components/ui/UiExternalLink.vue'
import UiCommandDialog, { type CommandDialogHandle } from '../components/ui/UiCommandDialog.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFacts from '../components/ui/UiFacts.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiIconButton from '../components/ui/UiIconButton.vue'
import UiLegend from '../components/ui/UiLegend.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField from '../components/ui/UiSelectField.vue'
import UiStat from '../components/ui/UiStat.vue'
import UiSwitch from '../components/ui/UiSwitch.vue'
import UiTable from '../components/ui/UiTable.vue'
import UiTabs from '../components/ui/UiTabs.vue'
import UiRing from '../components/ui/UiRing.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import UiTip from '../components/ui/UiTip.vue'
import UiCodeField from '../components/ui/UiCodeField.vue'
import ContainerState from '../components/ContainerState.vue'
import StackHead from '../components/StackHead.vue'
import UpdateState from '../components/UpdateState.vue'
import FindingList from '../components/FindingList.vue'
import type { Finding } from '../findings'
import UiRangePicker from '../components/ui/UiRangePicker.vue'
import UiSparkline from '../components/ui/UiSparkline.vue'
import UiStateChart from '../components/ui/UiStateChart.vue'
import UiTimeChart from '../components/ui/UiTimeChart.vue'
import { bounds, custom, type StatePoint, type TimeRange } from '../charts'

const host = 'web-01'
const tabs = [
  { label: 'Container', to: `/hosts/${host}`, count: '15' },
  { label: 'Volumes', to: `/hosts/${host}/volumes`, count: '9' },
  { label: 'Images', to: `/hosts/${host}/images`, count: '23' },
  { label: 'Netze', to: `/hosts/${host}/networks`, count: '6' },
  { label: 'Routen', to: `/hosts/${host}/routes`, state: { tone: 'error' as const, icon: 'unlock' as const, label: '2 offen' } },
  { label: 'Netzplan', to: `/hosts/${host}/graph` },
  { label: 'IP-Plan', to: `/hosts/${host}/ip-plan` },
]

interface ContainerRow {
  name: string
  stack: string
  image: string
  tone: Tone
  state: string
  since: string
  reach: string
}
const containerColumns = [
  { key: 'name', label: 'Container' },
  { key: 'stack', label: 'Stack' },
  { key: 'image', label: 'Image', mono: true },
  { key: 'state', label: 'Zustand' },
  { key: 'since', label: 'Seit' },
  { key: 'reach', label: 'Erreichbar über' },
]
const containers: ContainerRow[] = [
  { name: 'nextcloud-app-1', stack: 'nextcloud', image: 'nextcloud:31-apache', tone: 'ok', state: 'Läuft, gesund', since: '3 Tagen', reach: 'Port 8080' },
  { name: 'nextcloud-db-1', stack: 'nextcloud', image: 'mariadb:11.8', tone: 'ok', state: 'Läuft', since: '3 Tagen', reach: 'nur intern' },
  { name: 'paperless-web-1', stack: 'paperless', image: 'paperless-ngx:2.18', tone: 'warn', state: 'Ungesund', since: '2 Stunden', reach: 'Port 8000' },
  { name: 'paperless-broker-1', stack: 'paperless', image: 'redis:8.2-alpine', tone: 'ok', state: 'Läuft', since: '2 Stunden', reach: 'nur intern' },
  { name: 'traefik', stack: 'proxy', image: 'traefik:v3.6', tone: 'ok', state: 'Läuft', since: '9 Tagen', reach: 'Ports 80, 443' },
  { name: 'backup-run-1', stack: 'backup', image: 'restic/restic:0.18', tone: 'error', state: 'Beendet mit Fehler', since: '5 Stunden', reach: 'nur intern' },
]
const rowTone = (r: ContainerRow) => (r.tone === 'warn' || r.tone === 'error' ? r.tone : undefined)
const filter = ref('')

const diskColumns = [
  { key: 'kind', label: 'Art' },
  { key: 'count', label: 'Anzahl', align: 'end' as const, mono: true },
  { key: 'size', label: 'Größe', align: 'end' as const, mono: true },
  { key: 'free', label: 'Freigebbar', align: 'end' as const, mono: true },
]
const disk = [
  { kind: 'Images', count: '23 (18 genutzt)', size: '4,1 GB', free: '1,2 GB' },
  { kind: 'Container', count: '15 (14 laufen)', size: '312 MB', free: '8 MB' },
  { kind: 'Volumes', count: '9 (7 genutzt)', size: '6,8 GB', free: '540 MB' },
  { kind: 'Build-Cache', count: '41', size: '1,9 GB', free: '1,9 GB' },
]

const placeFacts = [
  { key: 'site', label: 'Standort' },
  { key: 'machine', label: 'Maschine' },
]
const systemFacts = [
  { key: 'os', label: 'Betriebssystem', value: 'Debian 13 (trixie)' },
  { key: 'docker', label: 'Docker', value: '29.10.2', mono: true },
  { key: 'power', label: 'Leistung', value: '2 CPUs, 3,7 GB RAM' },
  { key: 'clock', label: 'Uhr', value: '11:42:08 UTC+01:00', mono: true },
]
const technicalFacts = [
  { key: 'hostname', label: 'Hostname', value: 'web-01.lan', mono: true },
  { key: 'kernel', label: 'Kernel', value: '6.12.48 x86_64', mono: true },
  { key: 'api', label: 'Docker-API', value: '1.57', mono: true },
  { key: 'driver', label: 'Speicher', value: 'overlay2', mono: true },
  { key: 'agent', label: 'Agent', value: '0.4.2, seit 3 Tagen', mono: true },
  { key: 'key', label: 'Schlüssel-ID', value: null },
]

interface AgentRow {
  name: string
  site: string
  tone: Tone
  state: string
  contact: string
  version: string
}
const agentColumns = [
  { key: 'name', label: 'Name' },
  { key: 'site', label: 'Standort' },
  { key: 'state', label: 'Zustand' },
  { key: 'contact', label: 'Letzter Kontakt' },
  { key: 'version', label: 'Version', mono: true },
  { key: 'actions', label: 'Aktionen', hideLabel: true },
]
const agents: AgentRow[] = [
  { name: 'media-01', site: 'zuhause', tone: 'ok', state: 'Verbunden', contact: 'vor 4 s', version: '0.4.2' },
  { name: 'nas', site: 'büro', tone: 'error', state: 'Nicht erreichbar', contact: 'vor 2 Stunden', version: '0.4.2' },
  { name: 'pi-garten', site: 'zuhause', tone: 'quiet', state: 'Stumm bis 18:00', contact: 'vor 1 Tag', version: '0.4.1' },
  { name: 'web-02', site: 'büro', tone: 'info', state: 'Wartet auf Einrichtung', contact: '–', version: '–' },
]
const agentSearch = ref('')
const agentSite = ref('')
const agentSort = ref('problems')

const colours = ['navy', 'blue', 'red', 'amber', 'green', 'grey'].map((c) => ({
  name: c,
  steps: [`--color-${c}`, c === 'navy' ? '--color-navy-dark' : `--color-${c}-text`, `--color-${c}-tint`],
}))
const values = ref<Record<string, string>>({})
onMounted(() => {
  const style = getComputedStyle(document.documentElement)
  for (const c of colours) {
    for (const s of c.steps) {
      values.value[s] = style.getPropertyValue(s).trim()
    }
  }
})

const tones: Tone[] = ['ok', 'warn', 'error', 'info', 'quiet']
const toneWords: Record<Tone, string> = { ok: 'Läuft', warn: 'Ungesund', error: 'Fehler', info: 'Wartet', quiet: 'Gestoppt' }
const typeSteps = [
  { token: '--text-2xl', sample: 'Seitentitel web-01', display: true },
  { token: '--text-xl', sample: '14 / 15', display: true },
  { token: '--text-lg', sample: 'Titel eines Kastens', display: true },
  { token: '--text-md', sample: 'Fließtext, Tabellen und Bedienelemente in Inter.' },
  { token: '--text-sm', sample: 'Hinweise und Beschriftungen.' },
  { token: '--text-mono', sample: 'nginx:1.29-alpine · 172.18.0.0/16', mono: true },
]
const nameValue = ref('web-01')
const purposesChosen = ref(['web', 'db'])
const scope = ref('host')
const notify = ref(true)
const sablier = ref(true)
const minutesAgo = new Date(Date.now() - 3 * 60_000).toISOString()
const lastWeek = new Date(Date.now() - 7 * 86_400_000).toISOString()
const snippet = `networks:
  nextcloud_web:
    external: true
  nextcloud_default:
    ipam:
      config:
        - subnet: 172.30.4.0/24`
const legend = [
  { key: 'running', label: 'Läuft' },
  { key: 'stopped', label: 'Gestoppt' },
  { key: 'unknown', label: 'Unbekannt' },
]
// Sample values of a week for the charts (D-174), the same on every load: a day rhythm with
// noise, a gap of 40 minutes three hours ago (the host was not reached) and a value alone.
const chartNow = Math.floor(Date.now() / 60_000) * 60
const chartOldest = chartNow - 7 * 86_400
const wave = (i: number, period: number, seed: number) => Math.sin((i / period) * 2 * Math.PI + seed) * 0.5 + 0.5
const noise = (i: number) => ((Math.sin(i * 12.9898) * 43_758.5453) % 1 + 1) % 1
const gap = (t: number) => (t > chartNow - 3 * 3600 && t < chartNow - 3 * 3600 + 40 * 60) || (t > chartNow - 5 * 3600 - 600 && t < chartNow - 5 * 3600 + 600 && t !== chartNow - 5 * 3600)
const minuteTimes = Array.from({ length: 7 * 1440 }, (_, i) => chartOldest + (i + 1) * 60)
const fiveTimes = minuteTimes.filter((t) => t % 300 === 0)
const cpuValues = minuteTimes.map((t, i) => (gap(t) ? null : 18 + 30 * wave(i, 1440, 0) + 20 * noise(i)))
const gib = 1024 ** 3
const memMean = fiveTimes.map((t, i) => (gap(t) ? null : 1.1 * gib + 0.5 * gib * wave(i, 288, 1) + 0.1 * gib * noise(i)))
const memMax = memMean.map((v, i) => (v === null ? null : v + 0.25 * gib * noise(i + 7)))
const rx = fiveTimes.map((t, i) => (gap(t) ? null : 2e6 * wave(i, 288, 2) + 4e5 * noise(i)))
const tx = fiveTimes.map((t, i) => (gap(t) ? null : 6e5 * wave(i, 288, 3) + 2e5 * noise(i + 3)))
const statePoints: StatePoint[] = minuteTimes.map((t, i) =>
  gap(t)
    ? { time: t, counts: null }
    : {
        time: t,
        counts: {
          running: 11 - (i % 997 < 30 ? 1 : 0),
          unhealthy: i % 997 < 30 ? 1 : 0,
          restarting: i % 1601 < 4 ? 1 : 0,
          paused: 0,
          sleeping: 2,
          stopped: 1,
          failed: i > 9000 ? 1 : 0,
        },
      },
)
const chartRange = ref<TimeRange>({ span: 24 * 3600 })
const chartSpan = computed(() => bounds(chartRange.value, chartNow))
const inRange = (times: number[], values: (number | null)[]) => {
  const idx = times.flatMap((t, i) => (t >= chartSpan.value.from && t <= chartSpan.value.to ? [i] : []))
  return { x: idx.map((i) => times[i] ?? 0), values: idx.map((i) => values[i] ?? null) }
}
const cpuShown = computed(() => inRange(minuteTimes, cpuValues))
const memShown = computed(() => ({ ...inRange(fiveTimes, memMean), max: inRange(fiveTimes, memMax).values }))
const netShown = computed(() => ({ x: inRange(fiveTimes, rx).x, rx: inRange(fiveTimes, rx).values, tx: inRange(fiveTimes, tx).values }))
const stateShown = computed(() => statePoints.filter((p) => p.time >= chartSpan.value.from && p.time <= chartSpan.value.to))
const chartPicker = ref<{ move: (dir: -1 | 1) => void }>()
const sparkRows = [
  { name: 'web-01', values: cpuValues.slice(-1440).filter((_, i) => i % 30 === 0), now: '42 %' },
  { name: 'nas', values: cpuValues.slice(-1440).map((v, i) => (v === null ? null : 100 - v - (i % 7))).filter((_, i) => i % 30 === 0), now: '57 %' },
  { name: 'pi-garten', values: [...cpuValues.slice(-1440).filter((_, i) => i % 30 === 0).slice(0, 40), null, null, null, null, null, null, null, null], now: 'nicht erreichbar' },
]
const kindValue = ref('lxc')
const urlsValue = ref('https://rosdock.example.org\nhttps://192.0.2.10:8443')
const codeValue = ref('1234')
// Findings as on the page "Findings" (D-122): a warning to hide, a hidden hint.
const seen = '2026-12-15T08:00:00Z'
const findingSamples: Finding[] = [
  {
    agent: host, code: 'port.bypass', level: 'warning', kind: 'container', object: 'adminer', first_seen: seen, last_seen: seen,
    params: { ports: '8080 → 8080/tcp', expected: '', routed: 'false', reason: '' },
  },
  {
    agent: host, code: 'network.empty', level: 'info', kind: 'network', object: 'backup_net', first_seen: seen, last_seen: seen,
    params: {}, hidden: { by: 'agent', reason: 'Nur während der nächtlichen Sicherung in Gebrauch' },
  },
]
const dialog = ref<DialogHandle>()
const command = ref<CommandDialogHandle>()
function openCommand() {
  void command.value?.open({
    title: 'Stack nextcloud aktualisieren',
    command: "cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d",
    copied: 'Der Befehl ist in der Zwischenablage. Öffne auf dem Host web-01 ein Terminal und füge ihn dort ein.',
    text: 'Der Befehl lädt alle neuen Images des Stacks und startet die Container neu, deren Image sich geändert hat.',
  })
}
</script>

<template>
  <div class="patterns">
    <header class="patterns-top">
      <img
        src="../assets/signet.svg"
        alt=""
        width="32"
        height="32"
      >
      <strong>rosdock · Musterseite</strong>
      <span class="patterns-note">Nur im Entwicklungsserver (D-109). Rahmen mit Kopfzeile und Navigation folgt in G1.2 nach D-108.</span>
    </header>

    <section class="patterns-section">
      <h2 class="patterns-heading">
        Beispiel: Hostseite
      </h2>
      <div class="sample">
        <UiPageHeader
          :title="host"
          variant="detail"
          icon="box"
          :path="[{ label: 'Hosts', to: '/hosts' }, { label: host }]"
        >
          <template #status>
            <UiBadge
              tone="ok"
              label="Verbunden"
            />
            <span class="quiet">Daten von vor 12 s</span>
          </template>
          Läuft als LXC-Container 114 auf <a href="#">pve-01</a> am Standort <a href="#">Zuhause</a>. 14 von 15 Containern laufen, zwei brauchen Aufmerksamkeit.
          <template #actions>
            <UiButton
              variant="primary"
              to="/agents/web-01"
            >
              Agent ansehen
            </UiButton>
          </template>
        </UiPageHeader>

        <UiNotice
          tone="error"
          title="backup-run-1 ist mit einem Fehler beendet."
        >
          Der Container hat sich vor 5 Stunden mit Code 1 beendet. Im Log steht meist, warum.
          <template #action>
            <UiButton
              variant="danger"
              size="sm"
            >
              Log öffnen
            </UiButton>
          </template>
        </UiNotice>
        <UiNotice
          tone="warn"
          title="paperless-web-1 ist ungesund."
        >
          Der Container läuft, aber seine eigene Gesundheitsprüfung schlägt seit 2 Stunden fehl. Oft hilft ein Blick ins Log.
          <template #action>
            <UiButton size="sm">
              Log öffnen
            </UiButton>
          </template>
        </UiNotice>

        <div class="stats">
          <UiStat
            icon="box"
            value="14"
            of="15"
            label="Container laufen"
            to="/hosts/web-01"
          />
          <UiStat
            icon="layers"
            tone="blue"
            value="23"
            label="Images, 4,1 GB"
            to="/hosts/web-01/images"
          />
          <UiStat
            icon="database"
            tone="amber"
            value="9"
            label="Volumes, 2 ohne Container"
            to="/hosts/web-01/volumes"
          />
          <UiStat
            icon="network"
            value="6"
            label="Netze"
            to="/hosts/web-01/networks"
          />
        </div>

        <div class="columns">
          <div class="column-main">
            <UiBox flush>
              <UiTabs
                :tabs="tabs"
                label="Daten des Hosts"
              >
                <template #end>
                  <UiTextField
                    v-model="filter"
                    type="search"
                    label="Container filtern"
                    placeholder="Name, Stack, Image"
                    hide-label
                    width="13rem"
                  />
                </template>
              </UiTabs>
              <UiTable
                :columns="containerColumns"
                :rows="containers"
                :row-key="(r) => r.name"
                :row-tone="rowTone"
                caption="Container auf web-01"
                :group="(r) => r.stack"
              >
                <template #group="{ value }">
                  <StackHead :name="String(value)">
                    <span class="quiet">Stack auf web-01</span>
                    <template #actions>
                      <UiIconButton
                        icon="terminal"
                        :label="`Stack ${String(value)} aktualisieren`"
                      />
                    </template>
                  </StackHead>
                </template>
                <template #cell-name="{ row }">
                  <a href="#">{{ row.name }}</a>
                </template>
                <template #cell-state="{ row }">
                  <UiBadge
                    :tone="row.tone"
                    :label="row.state"
                    variant="plain"
                  />
                </template>
              </UiTable>
            </UiBox>

            <UiBox
              flush
              title="Speicherplatz für Docker"
              meta="gelesen vor 18 min"
            >
              <template #intro>
                „Freigebbar“ ist der Platz, den Docker beim Aufräumen zurückgeben kann.
              </template>
              <UiTable
                :columns="diskColumns"
                :rows="disk"
                :row-key="(r) => r.kind"
                caption="Speicherplatz für Docker"
              />
            </UiBox>
          </div>

          <div class="column-side">
            <UiBox title="Wo läuft dieser Host?">
              <UiFacts :facts="placeFacts">
                <template #site>
                  <a href="#">Zuhause</a>
                </template>
                <template #machine>
                  <a href="#">pve-01</a>, als LXC-Container 114
                </template>
              </UiFacts>
              <div>
                <UiButton size="sm">
                  Standort und Maschine ändern
                </UiButton>
              </div>
            </UiBox>
            <UiBox title="System">
              <UiFacts :facts="systemFacts" />
              <UiDetails summary="Technische Details">
                <UiFacts :facts="technicalFacts" />
              </UiDetails>
              <p>
                <UiExternalLink
                  href="https://github.com/rosdock/rosdock/releases"
                  new-tab="öffnet in einem neuen Tab"
                >
                  Changelog
                </UiExternalLink>
              </p>
            </UiBox>
          </div>
        </div>
      </div>
    </section>

    <section class="patterns-section">
      <h2 class="patterns-heading">
        Beispiel: Listenseite
      </h2>
      <div class="sample">
        <UiPageHeader title="Agenten">
          Ein Agent ist ein kleines Programm auf einem Docker-Host. Er meldet rosdock, welche Container dort laufen.
          <template #actions>
            <UiButton
              variant="primary"
              icon="plus"
            >
              Agent anlegen
            </UiButton>
          </template>
        </UiPageHeader>
        <UiFilterBar>
          <UiTextField
            v-model="agentSearch"
            type="search"
            label="Suche"
            placeholder="Name oder Standort"
          />
          <UiSelectField
            v-model="agentSite"
            label="Standort"
            :options="[{ value: '', label: 'Alle' }, { value: 'zuhause', label: 'zuhause' }, { value: 'buero', label: 'büro' }]"
          />
          <UiSelectField
            v-model="agentSort"
            label="Sortieren nach"
            :options="[{ value: 'problems', label: 'Probleme zuerst' }, { value: 'name', label: 'Name' }]"
          />
          <template #end>
            <UiButton variant="quiet">
              Zurücksetzen
            </UiButton>
          </template>
        </UiFilterBar>
        <UiBox flush>
          <UiTable
            :columns="agentColumns"
            :rows="agents"
            :row-key="(r) => r.name"
            caption="Agenten"
          >
            <template #cell-name="{ row }">
              <a href="#">{{ row.name }}</a>
            </template>
            <template #cell-state="{ row }">
              <UiBadge
                :tone="row.tone"
                :label="row.state"
                variant="plain"
              />
            </template>
            <template #cell-actions="{ row }">
              <UiButton
                variant="quiet"
                size="sm"
                icon="more"
                :label="`Aktionen für ${row.name}`"
              />
            </template>
          </UiTable>
        </UiBox>
        <UiBox>
          <UiEmpty
            icon="key"
            title="Noch keine API-Tokens"
          >
            Mit einem API-Token können Skripte rosdock nutzen, zum Beispiel Ansible beim Einrichten eines neuen Hosts.
            <template #action>
              <UiButton
                variant="primary"
                icon="plus"
              >
                Token anlegen
              </UiButton>
            </template>
          </UiEmpty>
        </UiBox>
      </div>
    </section>

    <section class="patterns-section">
      <h2 class="patterns-heading">
        Bausteine einzeln
      </h2>
      <div class="sample grid">
        <UiBox title="Farben aus dem Logo">
          <template #intro>
            Je Farbe: Zeichen, Text (mindestens 4,5:1) und Tönung (D-106).
          </template>
          <div class="swatches">
            <div
              v-for="c in colours"
              :key="c.name"
              class="swatch-row"
            >
              <span class="swatch-name">{{ c.name }}</span>
              <span
                v-for="s in c.steps"
                :key="s"
                class="swatch"
              >
                <span
                  class="swatch-chip"
                  :style="{ background: values[s] }"
                />
                <code>{{ values[s] }}</code>
              </span>
            </div>
          </div>
        </UiBox>

        <UiBox title="Schrift">
          <div
            v-for="s in typeSteps"
            :key="s.token"
            class="type-row"
          >
            <code class="quiet">{{ s.token }}</code>
            <span :class="['type-sample', { display: s.display, mono: s.mono }]">
              <span :class="`type-${s.token.slice(2)}`">{{ s.sample }}</span>
            </span>
          </div>
        </UiBox>

        <UiBox title="Knöpfe">
          <template #intro>
            Vier Arten; 32 px mit Maus, 44 px auf Touch-Geräten.
          </template>
          <div class="row">
            <UiButton variant="primary">
              Speichern
            </UiButton>
            <UiButton>Bearbeiten</UiButton>
            <UiButton variant="quiet">
              Abbrechen
            </UiButton>
            <UiButton variant="danger">
              Sperren
            </UiButton>
          </div>
          <div class="row">
            <UiButton
              variant="primary"
              icon="plus"
              size="sm"
            >
              Anlegen
            </UiButton>
            <UiButton
              icon="refresh"
              size="sm"
            >
              Jetzt abrufen
            </UiButton>
            <UiButton
              variant="primary"
              busy
            >
              Speichert …
            </UiButton>
            <UiButton disabled>
              Gesperrt
            </UiButton>
            <UiButton
              icon="copy"
              label="Kopieren"
            />
          </div>
        </UiBox>

        <UiBox title="Zustände">
          <template #intro>
            Immer Symbol und Wort, nie Farbe allein.
          </template>
          <div class="row">
            <UiBadge
              v-for="tone in tones"
              :key="tone"
              :tone="tone"
              :label="toneWords[tone]"
            />
          </div>
          <div class="row">
            <UiBadge
              v-for="tone in tones"
              :key="tone"
              :tone="tone"
              :label="toneWords[tone]"
              variant="plain"
            />
          </div>
        </UiBox>

        <UiBox title="Update-Zustände">
          <template #intro>
            Zustand eines Images (D-129): was zu tun ist zuerst, Symbol und Wort wie jedes Abzeichen; mit „reason“ der Grund einer fehlgeschlagenen Prüfung darunter.
          </template>
          <div class="row">
            <UpdateState :status="{ state: 'update' }" />
            <UpdateState :status="{ state: 'update', newer: '2.0' }" />
            <UpdateState :status="{ state: 'update', base: 'python:3.13-slim' }" />
            <UpdateState :status="{ state: 'moved' }" />
            <UpdateState :status="{ state: 'newer', newer: '1.27' }" />
          </div>
          <div class="row">
            <UpdateState :status="{ state: 'ok' }" />
            <UpdateState :status="{ state: 'pending' }" />
            <UpdateState :status="{ state: 'local' }" />
            <UpdateState :status="{ state: 'skip' }" />
            <UpdateState
              :status="{ state: 'error', error: 'rate_limited' }"
              reason
            />
          </div>
        </UiBox>

        <UiBox title="Dichte Tabellen">
          <template #intro>
            Ab 640 px dürfen Wörter in den Hinweistext wandern, wenn jedes Symbol eigen ist; auf dem Handy steht das Wort da (D-114).
          </template>
          <div class="row">
            <ContainerState
              state="running"
              health="healthy"
            />
            <ContainerState
              state="running"
              health="unhealthy"
            />
            <ContainerState
              state="running"
              health="starting"
            />
            <ContainerState state="exited" />
            <ContainerState state="restarting" />
            <ContainerState state="paused" />
          </div>
          <div class="row">
            <UiTip text="25 Container: 23 laufen · 1 ungesund · 1 läuft nicht">
              <UiRing
                center="25"
                :parts="[{ key: 'running', value: 23, tone: 'ok' }, { key: 'unhealthy', value: 1, tone: 'error' }, { key: 'stopped', value: 1, tone: 'quiet' }]"
              />
            </UiTip>
            <UiTip text="3 Container: 3 laufen">
              <UiRing
                center="3"
                :parts="[{ key: 'running', value: 3, tone: 'ok' }]"
              />
            </UiTip>
            <UiTip text="128 Container: 100 laufen · 28 laufen nicht">
              <UiRing
                center="128"
                :parts="[{ key: 'running', value: 100, tone: 'ok' }, { key: 'stopped', value: 28, tone: 'quiet' }]"
              />
            </UiTip>
            <UiTip text="Auf diesem Host läuft rosdock selbst.">
              <UiBadge
                tone="info"
                icon="server"
                label="Server"
              />
            </UiTip>
          </div>
        </UiBox>

        <UiBox title="Funde">
          <template #intro>
            Stufe mit Symbol und Wort, Linie in der Farbe der Stufe, was zu tun ist, Ausblenden nur mit Grund (D-118, D-122).
          </template>
          <FindingList :items="findingSamples" />
        </UiBox>

        <UiBox title="Hinweise">
          <UiNotice title="Kein Git-Remote eingerichtet.">
            rosdock speichert jede Änderung trotzdem in seinem eigenen Repo.
          </UiNotice>
          <UiNotice
            tone="ok"
            title="Gespeichert."
          >
            Die Änderung steht als Commit im Repo.
          </UiNotice>
          <UiNotice
            tone="warn"
            title="Die Uhr des Hosts geht 4 Minuten vor."
          >
            Mit <code>timedatectl set-ntp true</code> stellt sich die Uhr selbst.
          </UiNotice>
          <UiNotice
            tone="error"
            title="Der Agent ist seit 2 Stunden nicht erreichbar."
          >
            Läuft der Host noch? Sonst hilft ein Blick ins Log des Agenten.
            <template #action>
              <UiButton
                variant="danger"
                size="sm"
              >
                Agent ansehen
              </UiButton>
            </template>
          </UiNotice>
        </UiBox>

        <UiBox title="Felder">
          <UiTextField
            v-model="nameValue"
            label="Name"
            hint="Kleinbuchstaben, Ziffern und Bindestriche, wie ein Hostname."
          />
          <UiTextField
            label="VMID"
            type="number"
            error="Die VMID 114 hat schon homeassistant."
          />
          <UiSelectField
            v-model="kindValue"
            label="Läuft als"
            :options="[{ value: 'lxc', label: 'LXC-Container' }, { value: 'vm', label: 'VM' }, { value: 'bare-metal', label: 'Physischer Rechner' }]"
          />
          <UiTextField
            type="search"
            label="Suche"
            placeholder="Host, Container oder Stack suchen"
            hide-label
          />
          <UiCodeField
            v-model="codeValue"
            label="Einmalcode"
            hint="Der sechsstellige Code aus der Authenticator-App."
          />
          <UiTextArea
            v-model="urlsValue"
            label="Adressen des Servers"
            hint="Eine Adresse je Zeile. Der Agent versucht sie der Reihe nach."
            mono
          />
        </UiBox>

        <UiBox title="Dialog">
          <p class="quiet">
            Ein Dialog liegt über der Seite. Titel und Schließen stehen oben, die Knöpfe unten, der wichtigste rechts.
          </p>
          <UiButton
            variant="secondary"
            @click="dialog?.open()"
          >
            Dialog öffnen
          </UiButton>
          <UiDialog
            ref="dialog"
            title="Agent sperren?"
            @close="dialog?.close()"
          >
            <p>Der Agent auf web-01 kann sich danach nicht mehr melden. Für einen neuen Agenten braucht der Host eine neue Einladung.</p>
            <template #actions>
              <UiButton
                variant="quiet"
                @click="dialog?.close()"
              >
                Abbrechen
              </UiButton>
              <UiButton
                variant="danger"
                @click="dialog?.close()"
              >
                Sperren
              </UiButton>
            </template>
          </UiDialog>
        </UiBox>

        <UiBox title="Befehls-Fenster">
          <p class="quiet">
            Ein kleines Fenster mit einem Befehl für das Terminal. Es kopiert ihn beim Öffnen und sagt, wo er hingehört.
          </p>
          <UiButton
            icon="terminal"
            @click="openCommand"
          >
            Stack aktualisieren
          </UiButton>
          <UiCommandDialog ref="command" />
        </UiBox>

        <UiBox title="Auswahl">
          <UiCheckGroup
            label="Netze für"
            inline
          >
            <UiCheck
              v-model="purposesChosen"
              value="web"
              label="Web (Traefik)"
            />
            <UiCheck
              v-model="purposesChosen"
              value="db"
              label="Datenbank"
            />
            <UiCheck
              v-model="purposesChosen"
              value="backup"
              label="Backup"
              disabled
            />
          </UiCheckGroup>
          <UiCheckGroup label="Farbe gilt für">
            <UiCheck
              v-model="scope"
              type="radio"
              name="scope"
              value="host"
              label="nur diesen Host"
            />
            <UiCheck
              v-model="scope"
              type="radio"
              name="scope"
              value="all"
              label="alle Hosts"
            />
          </UiCheckGroup>
          <UiCheck
            v-model="notify"
            label="Bei Problemen melden"
            hint="Ein Eintrag im Protokoll, sobald der Host nicht mehr erreichbar ist."
          />
          <UiSwitch
            v-model="sablier"
            label="Labels auswerten"
            :tip="sablier ? 'Sablier-Integration ausschalten' : 'Sablier-Integration einschalten'"
            hint="Schalter für ein oder aus, mit einem Hinweis beim Darüberfahren, was ein Klick tut."
          />
        </UiBox>

        <UiBox title="Zeiten">
          <p class="quiet">
            Unter 24 Stunden steht, wie lange es her ist, sonst das Datum. Die Uhr zeigt, dass es mehr gibt: die genaue Zeit und UTC im Hinweis. Im Satz ohne Uhr.
          </p>
          <p>Stand der Daten: <TimeText :iso="minutesAgo" /></p>
          <p>Erstellt: <TimeText :iso="lastWeek" /></p>
          <p>
            Zuletzt gelesen: <TimeText
              :iso="minutesAgo"
              :icon="false"
            />
          </p>
        </UiBox>

        <UiBox title="Netze, Code und Legende">
          <div class="row">
            <UiChip
              label="nextcloud_web"
              color="#2E86AB"
              text-color="#FFFFFF"
            />
            <UiChip label="nextcloud_default" />
            <UiChip
              label="paperless_web"
              color="#2E86AB"
              planned
            />
            <UiChip
              label="proxy"
              color="#1B4F72"
              text-color="#FFFFFF"
              button
            />
          </div>
          <UiCode
            :code="snippet"
            copy-label="Ausschnitt kopieren"
            copied-label="Kopiert"
          />
          <UiLegend :items="legend">
            <template #swatch="{ item }">
              <span :class="['legend-swatch', `legend-${item.key}`]" />
            </template>
          </UiLegend>
          <UiDetails summary="2 Container noch verbunden">
            nextcloud-app-1, paperless-web-1
          </UiDetails>
        </UiBox>

        <UiBox title="Diagramme: Zeitraum, CPU und Verlauf">
          <UiRangePicker
            ref="chartPicker"
            v-model="chartRange"
            :oldest="chartOldest"
          />
          <UiTimeChart
            :x="cpuShown.x"
            :series="[{ key: 'cpu', label: 'CPU durch Container', values: cpuShown.values }]"
            unit="percent"
            :from="chartSpan.from"
            :to="chartSpan.to"
            :step="60"
            label="CPU durch Container"
            @select="(r) => (chartRange = custom(r.from, r.to, chartNow, chartOldest) ?? chartRange)"
            @shift="(d) => chartPicker?.move(d)"
          />
          <ul class="sparks">
            <li
              v-for="r in sparkRows"
              :key="r.name"
            >
              <span class="sparks-name">{{ r.name }}</span>
              <UiSparkline
                :values="r.values"
                :max="100"
                :label="`CPU von ${r.name} in den letzten 24 Stunden`"
              />
              <span class="quiet">{{ r.now }}</span>
            </li>
          </ul>
        </UiBox>

        <UiBox title="Diagramme: Speicher, Netz und Zustände">
          <UiTimeChart
            :x="memShown.x"
            :series="[{ key: 'mem', label: 'Speicher von nextcloud-app-1', values: memShown.values, max: memShown.max }]"
            :limits="[{ key: 'limit', label: 'Grenze', value: 2 * gib }]"
            unit="bytes"
            :from="chartSpan.from"
            :to="chartSpan.to"
            :step="300"
            label="Speicher von nextcloud-app-1, 5-Minuten-Mittel und Spitze"
          />
          <UiTimeChart
            :x="netShown.x"
            :series="[
              { key: 'rx', label: 'Empfangen', values: netShown.rx },
              { key: 'tx', label: 'Gesendet', values: netShown.tx },
            ]"
            unit="bytesPerSecond"
            :from="chartSpan.from"
            :to="chartSpan.to"
            :step="300"
            :height="160"
            label="Netz durch Container"
          />
          <UiStateChart
            :points="stateShown"
            :from="chartSpan.from"
            :to="chartSpan.to"
            label="Zustände der Container"
          />
        </UiBox>

        <UiBox title="Symbole">
          <div class="row icons">
            <AppIcon
              v-for="name in ['home', 'box', 'machine', 'server', 'git', 'key', 'list', 'settings', 'database', 'layers', 'network', 'site', 'search', 'more']"
              :key="name"
              :name="name as 'home'"
            />
          </div>
        </UiBox>
      </div>
    </section>
  </div>
</template>

<style scoped>
.patterns {
  display: flex;
  flex-direction: column;
  gap: var(--space-8);
  padding: 0 var(--space-5) var(--space-8);
}

.patterns-top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-3);
  padding: var(--space-3) 0;
  border-bottom: 1px solid var(--color-line);
  font-family: var(--font-display);
  font-size: var(--text-lg);
  color: var(--color-navy);
}

.patterns-note {
  font-family: var(--font-sans);
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.patterns-section {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.patterns-heading {
  font-size: var(--text-sm);
  font-family: var(--font-sans);
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--color-text-muted);
}

.sample {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 26rem), 1fr));
  align-items: start;
}

.quiet {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.sparks {
  display: grid;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.sparks li {
  display: grid;
  grid-template-columns: 6rem auto 1fr;
  gap: var(--space-3);
  align-items: center;
}

.sparks-name {
  font-family: var(--font-mono);
  font-size: var(--text-mono);
}

.stats {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
}

.columns {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-3);
}

.column-main {
  display: flex;
  flex: 999 1 35rem;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
}

.column-side {
  display: flex;
  flex: 1 1 17.5rem;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.legend-swatch {
  display: inline-block;
  width: 1rem;
  height: 1rem;
  border-radius: 2px;
}

.legend-running {
  background: var(--color-green);
}

.legend-stopped {
  background: var(--color-grey);
}

.legend-unknown {
  background: repeating-linear-gradient(45deg, var(--color-amber-text) 0 2px, var(--color-surface) 2px 4px);
}

.icons {
  color: var(--color-navy);
}

.swatches {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.swatch-row {
  display: grid;
  grid-template-columns: 3.5rem repeat(3, minmax(0, 1fr));
  align-items: center;
  gap: var(--space-2);
}

.swatch-name {
  font-weight: var(--weight-medium);
}

.swatch {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.swatch-chip {
  flex: none;
  width: 1.5rem;
  height: 1.5rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
}

.type-row {
  display: grid;
  grid-template-columns: 7rem minmax(0, 1fr);
  align-items: baseline;
  gap: var(--space-3);
}

.display {
  font-family: var(--font-display);
  font-weight: var(--weight-strong);
}

.type-text-2xl {
  font-size: var(--text-2xl);
}

.type-text-xl {
  font-size: var(--text-xl);
}

.type-text-lg {
  font-size: var(--text-lg);
}

.type-text-md {
  font-size: var(--text-md);
}

.type-text-sm {
  font-size: var(--text-sm);
}

.type-text-mono {
  font-size: var(--text-mono);
}
</style>
