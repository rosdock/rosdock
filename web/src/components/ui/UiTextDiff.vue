<script setup lang="ts">
// The difference between two versions of a text file (O-17), line by line: the lines only in
// the old one marked "−", those only in the new one "+", with a few unchanged lines around each
// change and the numbers of the lines on both sides. The sign and a hidden word name the side,
// not only the colour. A line the server left out, as it may hold a password, says so instead
// of its text. The block has its own scroll bar and takes the focus, so that it scrolls with the
// keyboard too. Its name holds the name of the file, as a page may show several of them.
import { useText } from '../../i18n'
import { MAX_DIFF_LINES, type TextDiff } from '../../deploy'

defineProps<{
  diff: TextDiff
  /** What is compared, such as the path of the file: names the block. */
  name: string
  /** Names of the two sides: "On the host", "In the repository". */
  oldLabel: string
  newLabel: string
}>()

const { t } = useText()
/** The signs of the two sides and of lines left out: marks, not words. */
const DEL = '−'
const ADD = '+'
const GAP = '⋯'
</script>

<template>
  <div class="ui-diff">
    <p
      v-if="!diff.hunks.length"
      class="ui-diff-equal"
    >
      {{ t('ui.diff.equal') }}
    </p>
    <template v-else>
      <p class="ui-diff-legend">
        <span class="ui-diff-key ui-diff-key-del"><span aria-hidden="true">{{ DEL }}</span> {{ oldLabel }}</span>
        <span class="ui-diff-key ui-diff-key-add"><span aria-hidden="true">{{ ADD }}</span> {{ newLabel }}</span>
      </p>
      <p
        v-if="diff.replaced"
        class="ui-diff-note"
      >
        {{ t('ui.diff.replaced') }}
      </p>
      <p
        v-if="diff.cut"
        class="ui-diff-note"
      >
        {{ t('ui.diff.cut', { count: MAX_DIFF_LINES }) }}
      </p>
      <section
        class="ui-diff-scroll"
        tabindex="0"
        :aria-label="t('ui.diff.label', { name })"
      >
        <table class="ui-diff-table">
          <caption class="visually-hidden">
            {{ t('ui.diff.label', { name }) }}
          </caption>
          <thead class="visually-hidden">
            <tr>
              <th scope="col">
                {{ oldLabel }}
              </th>
              <th scope="col">
                {{ newLabel }}
              </th>
              <th scope="col">
                {{ t('ui.diff.change') }}
              </th>
              <th scope="col">
                {{ t('ui.diff.text') }}
              </th>
            </tr>
          </thead>
          <tbody
            v-for="(h, i) in diff.hunks"
            :key="i"
          >
            <tr
              v-if="i > 0"
              class="ui-diff-gap"
            >
              <td colspan="4">
                <span aria-hidden="true">{{ GAP }}</span>
                <span class="visually-hidden">{{ t('ui.diff.gap') }}</span>
              </td>
            </tr>
            <tr
              v-for="(l, k) in h.lines"
              :key="k"
              :class="{ 'ui-diff-del': l.op === '-', 'ui-diff-add': l.op === '+' }"
            >
              <td class="ui-diff-num">
                {{ l.old ?? '' }}
              </td>
              <td class="ui-diff-num">
                {{ l.new ?? '' }}
              </td>
              <td class="ui-diff-sign">
                <span aria-hidden="true">{{ l.op === '-' ? DEL : l.op === '+' ? ADD : '' }}</span>
                <span
                  v-if="l.op !== ' '"
                  class="visually-hidden"
                >{{ l.op === '-' ? oldLabel : newLabel }}</span>
              </td>
              <td class="ui-diff-text">
                <span
                  v-if="l.hidden"
                  class="ui-diff-hidden"
                >{{ t('ui.diff.hidden') }}</span>
                <template v-else>
                  {{ l.text }}
                </template>
                <span
                  v-if="l.no_eol"
                  class="ui-diff-eol"
                >{{ t('ui.diff.noEol') }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </template>
  </div>
</template>

<style scoped>
.ui-diff {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.ui-diff-equal,
.ui-diff-note,
.ui-diff-legend {
  margin: 0;
}

.ui-diff-note {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.ui-diff-legend {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  font-size: var(--text-sm);
}

.ui-diff-key {
  padding: 0 var(--space-2);
  border-radius: var(--radius);
}

.ui-diff-key-del,
.ui-diff-del {
  background: var(--color-red-tint);
}

.ui-diff-key-add,
.ui-diff-add {
  background: var(--color-green-tint);
}

.ui-diff-scroll {
  max-height: 28rem;
  overflow: auto;
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
}

.ui-diff-table {
  width: 100%;
  border-collapse: collapse;
  font-family: var(--font-mono);
  font-size: var(--text-mono);
}

.ui-diff-table td {
  padding: 0 var(--space-2);
  vertical-align: top;
}

.ui-diff-num {
  width: 1%;
  color: var(--color-text-muted);
  text-align: end;
  white-space: nowrap;
  user-select: none;
}

.ui-diff-sign {
  width: 1%;
  font-weight: var(--weight-medium);
  user-select: none;
}

.ui-diff-text {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  tab-size: 4;
}

.ui-diff-hidden,
.ui-diff-eol {
  color: var(--color-text-muted);
  font-family: var(--font-sans);
  font-style: italic;
}

.ui-diff-eol {
  margin-inline-start: var(--space-2);
}

.ui-diff-gap td {
  padding-block: var(--space-1);
  background: var(--color-surface-sunken);
  color: var(--color-text-muted);
  text-align: center;
}
</style>
