<script setup lang="ts">
// One job (architecture 7.2): a deploy of a stack, while it waits and runs and after. The page
// shows its status, what the host reported at the end and its log, which it reads in parts as
// the events of the topic jobs name them (7.5). A deploy that stopped at files changed on the
// host offers the two actions of O-17 for them: take a file over from the host into the
// repository, or deploy again and overwrite the rest with the repository. Before that, each
// file can be compared with the repository, its secrets hidden; a file compared is overwritten
// only as it was shown, so that a change made after it is not overwritten unseen. A remove of
// a stack (D-189) shows what the person chose and what went from the host, and leads to the
// archive.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce } from '../agents'
import { ApiError } from '../api'
import StackAdopt from '../components/StackAdopt.vue'
import StackDeploy from '../components/StackDeploy.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTextDiff from '../components/ui/UiTextDiff.vue'
import WatchResult from '../components/WatchResult.vue'
import { blocked, compareFile, ended, getJob, getJobLog, jobLook, type Comparison, type Job, type JobEvent, type Overwrite } from '../deploy'
import { live, on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { canAdopt, canTake, getStack, scanStacks, type AdoptResult, type StackPage } from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const id = computed(() => String(route.params.id ?? ''))
const job = ref<Job | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
/** The log as shown: the parts read so far, one after the other, at most maxLog characters. */
const logText = ref('')
/** The beginning of the log was cut off to keep the page fast. */
const logCut = ref(false)
const maxLog = 2 << 20
/** The codes a job can end with (errors.<code>). */
const jobCodes = /^(deploy|job|stack|stacks|check|docker|server|agent|remove)\.[a-z0-9_.]+$/
let next = 0
/** Counts the jobs shown, so that a read for an earlier one, even of the same ID, lands nowhere. */
let shown = 0
let reading = false
let again = false

async function load() {
  const mine = shown
  try {
    const j = await getJob(id.value)
    if (mine !== shown) {
      return
    }
    job.value = j
    error.value = null
    missing.value = false
    if (j.log) {
      void readLog()
    }
    if (conflicts.value.length && !stackPage.value) {
      void loadStack()
    }
  } catch (e) {
    if (mine === shown) {
      missing.value = e instanceof ApiError && e.status === 404
      error.value = e
    }
  }
}

/** readLog fetches the parts after the last one shown, page by page; a call while it reads
 *  makes it read once more at the end. */
async function readLog() {
  if (reading) {
    again = true
    return
  }
  reading = true
  const mine = shown
  try {
    for (;;) {
      again = false
      const p = await getJobLog(id.value, next)
      if (mine !== shown) {
        return
      }
      // A page whose cursor does not move on brings nothing new: what it holds was shown, and
      // it ends the reading, so that a server that keeps saying "more" cannot keep the browser
      // asking; the next event reads again.
      const ahead = p.next > next
      if (ahead) {
        const text = logText.value + p.entries.map((e) => e.text).join('')
        logCut.value ||= text.length > maxLog
        logText.value = text.length > maxLog ? text.slice(-maxLog) : text
        next = p.next
      }
      if ((p.more && !ahead) || (!p.more && !again)) {
        break
      }
    }
  } catch {
    // The next event or the next visit reads again.
  } finally {
    reading = false
    // A call for another job came while this one read: read for it now.
    if (mine !== shown && again) {
      again = false
      void readLog()
    }
  }
}

const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('job', (d) => {
    const ev = d as JobEvent | null
    if (ev?.id !== id.value) {
      return
    }
    // A deploy that starts watching keeps its status: the event says so, and the job is read again.
    if (job.value && ev.status === job.value.status && !!ev.watching === !!job.value.watching && job.value.log) {
      void readLog()
    } else {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(id, () => {
  shown++
  job.value = null
  stackPage.value = null
  stackFailed.value = false
  taken.value = []
  ignored.value = []
  compared.clear()
  logText.value = ''
  logCut.value = false
  next = 0
  void load()
})
// Events missed while the stream was gone: read the job again once it is back.
watch(
  () => live.connected,
  (now, was) => {
    if (now && !was && job.value && !ended(job.value.status)) {
      later()
    }
  },
)

const stackPath = computed(() => {
  const j = job.value
  return j?.stack ? `/hosts/${encodeURIComponent(j.agent)}/stacks/${encodeURIComponent(j.stack)}` : ''
})
const path = computed(() => {
  const j = job.value
  if (!j) {
    return [{ label: t('jobs.job') }]
  }
  const host = `/hosts/${encodeURIComponent(j.agent)}`
  return [
    { label: t('nav.hosts'), to: '/hosts' },
    { label: j.agent, to: host },
    { label: t('host.tabs.stacks'), to: `${host}/stacks` },
    ...(j.stack ? [{ label: j.stack, to: stackPath.value }] : []),
    { label: t('jobs.job') },
  ]
})
/** The job removes a stack (D-189). */
const removing = computed(() => job.value?.kind === 'stack.remove')
const title = computed(() => (job.value?.stack ? t(removing.value ? 'jobs.removeTitle' : 'jobs.title', { stack: job.value.stack }) : t('jobs.job')))
const facts = computed<Fact[]>(() => {
  const j = job.value
  if (!j) {
    return []
  }
  return [
    { key: 'status', label: t('jobs.status'), value: t(`jobs.statuses.${j.watching ? 'watching' : j.status}`) },
    { key: 'host', label: t('jobs.host'), value: j.agent },
    { key: 'stack', label: t('jobs.stack'), value: j.stack },
    { key: 'commit', label: t('jobs.commit'), value: j.commit?.slice(0, 12), mono: true },
    ...(j.remove ? [{ key: 'choice', label: t('jobs.removed.choice'), value: choiceText(j.remove) }] : []),
    { key: 'actor', label: t('jobs.actor'), value: j.actor },
    { key: 'created', label: t('jobs.created'), value: j.created },
    { key: 'finished', label: t('jobs.finished'), value: j.finished },
  ]
})

const over = computed(() => !!job.value && ended(job.value.status))
const ok = computed(() => job.value?.status === 'succeeded')
/** Why the job failed, in words; the code with its params says it. */
const why = computed(() => {
  const j = job.value
  if (!j || ok.value || !over.value) {
    return ''
  }
  if (!j.code && j.status === 'cancelled') {
    return t('jobs.cancelled')
  }
  const code = j.code || (j.status === 'expired' ? 'job.expired' : j.status === 'interrupted' ? 'job.interrupted' : 'job.failed')
  // The host names the code: only those a job can end with are translated, so that an agent
  // cannot put any other text of the page into the box.
  if (!jobCodes.test(code)) {
    return t('errors.unknown', { code })
  }
  return errorText(new ApiError(0, code, j.params ?? {}), t, te, locale.value)
})
const data = computed(() => job.value?.data)

// Files changed on the host (O-17). Taking one over needs the stack as the host has it now;
// overwriting needs the checksum of what the host has, which only the result of the deploy names.
const conflicts = computed(() => (job.value?.code === 'deploy.changed_on_host' ? (data.value?.conflicts ?? []) : []))
const stackPage = ref<StackPage | null>(null)
/** The files taken over from the host on this page, and those ignored there. */
const taken = ref<string[]>([])
const ignored = ref<string[]>([])
const adopter = ref<InstanceType<typeof StackAdopt>>()
const deployer = ref<InstanceType<typeof StackDeploy>>()
/** The stack could not be loaded; without it the page offers neither action. */
const stackFailed = ref(false)
/** The files of the host were read after the deploy stopped: only then does the state of a file
 *  say what the host has now, not what it had before someone changed it. */
const readAfter = (p: StackPage, j: Job) => !!p.scan.at && !!j.finished && Date.parse(p.scan.at) >= Date.parse(j.finished)
const fresh = computed(() => !!stackPage.value && !!job.value && readAfter(stackPage.value, job.value))
/** The job shown (its count of shown) whose stack loads now: one loading at a time for a job,
 *  as it may let the host read its files; a job shown later loads its own at once. */
let stackLoading = -1
async function loadStack() {
  const j = job.value
  const mine = shown
  if (!j?.stack || stackLoading === mine) {
    return
  }
  stackLoading = mine
  stackFailed.value = false
  try {
    let p = await getStack(j.agent, j.stack)
    if (mine !== shown) {
      return
    }
    if (!readAfter(p, j)) {
      // The last reading of the files may be older than the change that stopped the deploy:
      // the host reads them again, and answers when it is done.
      await scanStacks(j.agent)
      p = await getStack(j.agent, j.stack)
      if (mine !== shown) {
        return
      }
    }
    stackPage.value = p
  } catch {
    if (mine === shown) {
      stackFailed.value = true
    }
  } finally {
    if (stackLoading === mine) {
      stackLoading = -1
    }
  }
}
/** The file of the conflict path can go into the repository as the host has it. */
function canTakeFromHost(path: string): boolean {
  const p = stackPage.value
  const f = p?.stack.files?.find((x) => x.path === path)
  return !!p && !!f && fresh.value && f.state === 'differs' && p.stack.state !== 'not-in-repo' && canAdopt(p.stack, p.scan) && canTake(f, p.env_mode)
}
/** The file is ignored on the host: on this page, or so as read after the deploy stopped. It
 *  is still in the repository, so the deploy still writes it: it stays one to overwrite. */
function ignoredOnHost(path: string): boolean {
  return ignored.value.includes(path) || (fresh.value && stackPage.value?.stack.files?.find((x) => x.path === path)?.state === 'ignored')
}
/** The file is settled: taken over on this page, or, as read after the deploy stopped, the
 *  repository holds what the host has now. */
function settled(path: string): boolean {
  return taken.value.includes(path) || (fresh.value && stackPage.value?.stack.files?.find((x) => x.path === path)?.state === 'same')
}
/** The files still to decide about: those not settled. */
const rest = computed(() => conflicts.value.filter((c) => !settled(c.path)))
const canDeploy = computed(() => {
  const p = stackPage.value
  return !!p?.deploy && !blocked(p.deploy) && p.stack.state !== 'not-in-repo'
})
function adopted(res: AdoptResult) {
  const mine = (paths: string[]) => paths.filter((p) => conflicts.value.some((c) => c.path === p))
  taken.value = [...new Set([...taken.value, ...mine(res.adopted)])]
  ignored.value = [...new Set([...ignored.value, ...mine(res.ignored)])]
  void loadStack()
}

/** The comparison of a file between the host and the repository, and whether it is shown. seen
 *  is what the last comparison that came found, kept when it is hidden or read again, as
 *  overwriting goes by what was last seen. A Map, as a path such as __proto__ is a valid file
 *  name. */
interface Compared {
  shown: boolean
  busy: boolean
  error: string
  comparison: Comparison | null
  seen: { sha256: string, commit: string } | null
}
const compared = reactive(new Map<string, Compared>())
/** The difference of a file is open: being read or shown. After an error it is not, so that the
 *  next click reads the file again. */
const diffOpen = (path: string) => {
  const f = compared.get(path)
  return !!f?.shown && (f.busy || !!f.comparison)
}
/** showDiff shows or hides the difference of a file; the host reads the file each time it is shown. */
async function showDiff(path: string) {
  const j = job.value
  const was = compared.get(path)
  if (was?.busy || !j?.stack) {
    return
  }
  if (was && diffOpen(path)) {
    was.shown = false
    return
  }
  compared.set(path, { shown: true, busy: true, error: '', comparison: null, seen: was?.seen ?? null })
  const f = compared.get(path)!
  try {
    const c = await compareFile(j.agent, j.stack, path)
    f.comparison = c
    f.seen = { sha256: c.sha256, commit: c.commit }
  } catch (e) {
    f.error = errorText(e, t, te, locale.value)
  } finally {
    f.busy = false
  }
}
/** The file changed again since the deploy stopped: what was compared is what the host has now. */
const changedSince = (c: Overwrite) => {
  const sum = compared.get(c.path)?.comparison?.sha256
  return !!sum && sum !== c.sha256
}
/** The files to overwrite: a file compared as it was shown, the others as the host named them. */
const toOverwrite = computed(() => rest.value.map((c) => ({ path: c.path, sha256: compared.get(c.path)?.seen?.sha256 ?? c.sha256 })))
/** The commits the files to overwrite were compared with. */
const comparedWith = computed(() => [...new Set(rest.value.flatMap((c) => compared.get(c.path)?.seen?.commit ?? []))])
/** A file is being read: what it is overwritten with is not settled until the answer came. */
const comparing = computed(() => rest.value.some((c) => compared.get(c.path)?.busy))
const summary = computed(() => {
  const d = data.value
  if (!d || !ok.value) {
    return []
  }
  const out = [t('jobs.done.files', { written: d.written ?? 0, removed: d.removed ?? 0 })]
  if (d.kept?.length) {
    out.push(t('jobs.done.kept', { files: d.kept.join(', ') }))
  }
  if (d.restarted?.length) {
    out.push(t('jobs.done.restarted', { services: d.restarted.join(', ') }))
  }
  if (d.stopped?.length) {
    out.push(t('jobs.done.stopped', { services: d.stopped.join(', ') }))
  }
  return out
})
const waiting = computed(() => {
  const j = job.value
  if (!j || over.value || j.watching) {
    return ''
  }
  return removing.value && j.status === 'acked' ? t('jobs.removed.acked') : t(`jobs.waiting.${j.status}`)
})

/** What the person chose for a remove, in words. */
function choiceText(c: { archive: boolean, volumes: boolean }): string {
  return t(c.archive ? 'jobs.removed.choiceArchive' : 'jobs.removed.choiceDelete') + ' ' + t(c.volumes ? 'jobs.removed.choiceVolumes' : 'jobs.removed.choiceKeep')
}
/** What a remove that succeeded did, line by line. */
const removedLines = computed(() => {
  const j = job.value
  if (!j || !ok.value || !removing.value) {
    return []
  }
  const r = j.removed ?? {}
  const out = [t(j.remove?.archive ? 'jobs.removed.archived' : 'jobs.removed.deleted')]
  out.push(t(j.remove?.volumes ? 'jobs.removed.volumesGone' : 'jobs.removed.volumesKept'))
  out.push(t('jobs.removed.files', { count: r.removed ?? 0 }))
  if (r.kept?.length) {
    out.push(t('jobs.removed.kept', { files: r.kept.join(', ') }))
  }
  out.push(t(r.folder ? 'jobs.removed.folderGone' : 'jobs.removed.folderStays'))
  return out
})
</script>

<template>
  <section class="page job">
    <UiPageHeader
      :title="title"
      variant="detail"
      icon="layers"
      :path="path"
    >
      <template
        v-if="job"
        #status
      >
        <UiBadge
          v-if="job.watching"
          tone="info"
          icon="eye"
          :label="t('jobs.statuses.watching')"
        />
        <UiBadge
          v-else
          :tone="jobLook[job.status].tone"
          :icon="jobLook[job.status].icon"
          :label="t(`jobs.statuses.${job.status}`)"
        />
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.job.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="job">
      <UiNotice
        v-if="waiting"
        tone="info"
        role="status"
      >
        {{ waiting }}
      </UiNotice>
      <UiNotice
        v-if="job.watching"
        tone="info"
        role="status"
        :title="t('jobs.watching.title')"
      >
        {{ t('jobs.watching.text') }}
      </UiNotice>
      <UiNotice
        v-if="ok"
        tone="ok"
        role="status"
        :title="t(removing ? 'jobs.removed.title' : 'jobs.done.title')"
      >
        <span class="lines">
          <span
            v-for="s in removing ? removedLines : summary"
            :key="s"
          >{{ s }}</span>
          <RouterLink
            v-if="removing && job.remove?.archive"
            to="/archive"
          >{{ t('jobs.removed.toArchive') }}</RouterLink>
        </span>
      </UiNotice>
      <UiBox
        v-if="data?.watch"
        :title="t('jobs.watched')"
      >
        <WatchResult :result="data.watch" />
      </UiBox>
      <UiNotice
        v-if="why"
        :tone="job.status === 'failed' || job.status === 'rejected' ? 'error' : 'warn'"
        role="alert"
        :title="t(removing ? 'jobs.removed.failedTitle' : 'jobs.failedTitle')"
      >
        <span class="lines">
          <span>{{ why }}</span>
          <span v-if="job.code === 'deploy.access_unconfirmed' && data?.access?.length">
            {{ t('jobs.unconfirmed', { list: data.access.map((a) => `${a.service}: ${a.kind}${a.detail ? ` ${a.detail}` : ''}`).join('; ') }) }}
          </span>
          <RouterLink
            v-if="stackPath"
            :to="stackPath"
          >{{ t('jobs.toStack') }}</RouterLink>
        </span>
        <pre
          v-if="data?.error"
          class="job-error"
        >{{ data.error }}</pre>
      </UiNotice>
      <UiBox
        v-if="conflicts.length"
        :title="t('jobs.changed.title')"
      >
        <p class="job-changed-intro">
          {{ t('jobs.changed.intro') }}
        </p>
        <UiNotice
          v-if="stackFailed || (stackPage && !fresh)"
          class="job-changed-intro"
          tone="warn"
        >
          {{ t('jobs.changed.unread') }}
          <template #action>
            <UiButton
              size="sm"
              icon="refresh"
              @click="loadStack()"
            >
              {{ t('jobs.changed.retry') }}
            </UiButton>
          </template>
        </UiNotice>
        <ul class="job-changed">
          <li
            v-for="c in conflicts"
            :key="c.path"
          >
            <code>{{ c.path }}</code>
            <span
              v-if="settled(c.path)"
              class="quiet"
            >{{ t('jobs.changed.taken') }}</span>
            <span
              v-else-if="ignoredOnHost(c.path)"
              class="quiet"
            >{{ t('jobs.changed.ignored') }}</span>
            <UiButton
              v-else-if="canTakeFromHost(c.path)"
              size="sm"
              icon="download"
              @click="adopter?.open({ path: c.path, choice: 'take' })"
            >
              {{ t('jobs.changed.take') }}
            </UiButton>
            <span
              v-else-if="fresh"
              class="quiet"
            >{{ t('jobs.changed.cannotTake') }}</span>
            <UiButton
              v-if="!settled(c.path)"
              size="sm"
              :icon="diffOpen(c.path) ? 'eyeOff' : 'eye'"
              :busy="compared.get(c.path)?.busy"
              :aria-expanded="diffOpen(c.path) ? 'true' : 'false'"
              @click="showDiff(c.path)"
            >
              {{ diffOpen(c.path) ? t('jobs.changed.hide') : t('jobs.changed.show') }}
            </UiButton>
            <div
              v-if="!settled(c.path) && compared.get(c.path)?.shown"
              class="job-changed-diff"
            >
              <p
                v-if="compared.get(c.path)?.busy"
                class="quiet"
                role="status"
              >
                {{ t('jobs.changed.reading', { host: job.agent }) }}
              </p>
              <UiNotice
                v-if="compared.get(c.path)?.error"
                tone="error"
                role="alert"
              >
                {{ compared.get(c.path)?.error }}
              </UiNotice>
              <p
                v-if="compared.get(c.path)?.error && compared.get(c.path)?.seen"
                class="quiet"
              >
                {{ t('jobs.changed.lastSeen', { commit: compared.get(c.path)!.seen!.commit.slice(0, 7) }) }}
              </p>
              <template v-if="compared.get(c.path)?.comparison">
                <UiNotice
                  v-if="changedSince(c)"
                  tone="warn"
                >
                  {{ t('jobs.changed.changedSince') }}
                </UiNotice>
                <UiTextDiff
                  :diff="compared.get(c.path)!.comparison!.diff"
                  :name="c.path"
                  :old-label="t('jobs.changed.onHost', { host: job.agent })"
                  :new-label="t('jobs.changed.inRepo', { commit: compared.get(c.path)!.comparison!.commit.slice(0, 7) })"
                />
              </template>
            </div>
          </li>
        </ul>
        <p
          v-if="canDeploy"
          class="job-changed-actions"
        >
          <UiButton
            v-if="rest.length"
            icon="refresh"
            :disabled="comparing"
            @click="deployer?.open(toOverwrite, comparedWith)"
          >
            {{ t('jobs.changed.overwrite', { count: rest.length }) }}
          </UiButton>
          <UiButton
            v-else
            variant="primary"
            icon="refresh"
            @click="deployer?.open()"
          >
            {{ t('jobs.changed.again') }}
          </UiButton>
        </p>
      </UiBox>
      <StackAdopt
        v-if="stackPage"
        ref="adopter"
        :host="job.agent"
        :stack="stackPage.stack"
        :env-mode="stackPage.env_mode"
        @done="adopted"
      />
      <StackDeploy
        v-if="stackPage && canDeploy && job.stack"
        ref="deployer"
        :host="job.agent"
        :stack="job.stack"
        :stacks-dir="stackPage.scan.stacks_dir"
      />
      <UiBox :title="t('jobs.about')">
        <UiFacts :facts="facts">
          <template #stack>
            <RouterLink
              v-if="stackPath"
              :to="stackPath"
            >
              {{ job.stack }}
            </RouterLink>
          </template>
          <template #created>
            <TimeText :iso="job.created" />
          </template>
          <template
            v-if="job.finished"
            #finished
          >
            <TimeText :iso="job.finished" />
          </template>
        </UiFacts>
      </UiBox>
      <UiBox :title="t('jobs.log')">
        <p
          v-if="logCut"
          class="quiet job-cut"
        >
          {{ t('jobs.logCut') }}
        </p>
        <pre
          v-if="logText"
          class="job-log"
          tabindex="0"
          :aria-label="t('jobs.log')"
        >{{ logText }}</pre>
        <UiEmpty
          v-else
          icon="terminal"
          :title="over ? t('jobs.noLog') : t('jobs.logSoon')"
        />
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.job {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.job-log,
.job-error {
  max-height: 32rem;
  margin: 0;
  overflow: auto;
  padding: var(--space-3);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface-sunken);
  font-family: var(--font-mono);
  font-size: var(--text-mono);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.job-changed-intro {
  margin: 0 0 var(--space-3);
}

.job-changed {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding-inline-start: var(--space-5);
}

.job-changed li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.job-changed-diff {
  display: flex;
  flex-basis: 100%;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.job-changed-actions {
  margin: var(--space-3) 0 0;
}

.job-cut {
  margin: 0 0 var(--space-2);
}

.job-error {
  max-height: 16rem;
  margin-top: var(--space-2);
}
</style>
