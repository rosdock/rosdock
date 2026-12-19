<script setup lang="ts" generic="Row">
// Table (D-106): dense rows, head on a sunken background, numbers right-aligned, technical
// values in monospace. A cell is text by default; a slot "cell-<key>" takes anything else.
// A row can be marked as warning or error. Below 640 px every row becomes a card with the
// labels beside the values (prompt 9); the value of a cell stays one piece there, however many
// parts its slot has (a link and a VMID). The first column names the row: a row header for
// screen readers and the title of the card on phones. Columns
// size to their content; `wrap` lets long text break between words, never inside one.
// `fixed` gives the columns the widths of the columns list instead, so that several tables one
// below the other line up (the areas of the settings); a word then breaks only when it does not
// fit at all.
// `group` makes a block of the rows of the same group (D-142): a frame of its own, a tinted
// heading row that spans the table, and a gap to the next block, while the columns of all
// blocks line up under one table head. A button in the heading folds the rows away; at first
// all are open. The rows come sorted, each group in one piece; the slot "group" fills the
// heading, `groupLabel` names the block for the button. On phones the column marked `action`
// stands beside the title of the card.
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppIcon from '../AppIcon.vue'

export interface Column {
  key: string
  label: string
  align?: 'start' | 'end'
  mono?: boolean
  /** Long text: may break between words. Other columns stay on one line. */
  wrap?: boolean
  /** Hide the label in the head (actions); screen readers still read it. */
  hideLabel?: boolean
  /** Buttons of the row: at the end, and on phones beside the title of the card. */
  action?: boolean
  /** Width of the column in a fixed table, such as "28%" or "9.5rem"; the rest share the space. */
  width?: string
}

const props = withDefaults(
  defineProps<{
    columns: Column[]
    rows: Row[]
    rowKey: (row: Row) => string
    rowTone?: (row: Row) => 'warn' | 'error' | undefined
    /** Name of the table for screen readers. */
    caption: string
    /** Text when there are no rows. */
    empty?: string
    /** Columns of the given widths, the same in every table (from 640 px on). */
    fixed?: boolean
    /** The group of a row: rows one after the other with the same group stand under one heading. */
    group?: (row: Row) => string
    /** The name of the group of a row, for the button that folds it; else its key. */
    groupLabel?: (row: Row) => string
  }>(),
  { rowTone: undefined, empty: undefined, fixed: false, group: undefined, groupLabel: undefined },
)

const { t } = useI18n()

/** The groups folded away, by key. */
const folded = ref(new Set<string>())
function fold(key: string) {
  const next = new Set(folded.value)
  if (!next.delete(key)) {
    next.add(key)
  }
  folded.value = next
}
const isOpen = (key: string) => !props.group || !folded.value.has(key)
const labelOf = (sec: { key: string; rows: Row[] }) => (sec.rows[0] && props.groupLabel?.(sec.rows[0])) || sec.key

/** Cells get their row and value; the slot "group" gets the first row, all rows and the group. */
defineSlots<Record<string, (props: { row: Row; value: unknown; rows?: Row[] }) => unknown>>()

/** The rows cut into groups, in their order; without `group` one part without a heading. */
const sections = computed(() => {
  const out: { key: string; rows: Row[] }[] = []
  for (const row of props.rows) {
    const key = props.group?.(row) ?? ''
    const last = out[out.length - 1]
    if (last && last.key === key) {
      last.rows.push(row)
    } else {
      out.push({ key, rows: [row] })
    }
  }
  return out.length ? out : [{ key: '', rows: [] as Row[] }]
})

function value(row: Row, key: string): unknown {
  return (row as Record<string, unknown>)[key]
}

function tone(row: Row): string | undefined {
  const t = props.rowTone?.(row)
  return t ? `ui-table-row-${t}` : undefined
}
</script>

<template>
  <div :class="['ui-table-scroll', { 'ui-table-blocks': group }]">
    <table :class="['ui-table', { 'ui-table-fixed': fixed, 'ui-table-actions': columns.some((c) => c.action) }]">
      <caption class="visually-hidden">
        {{ caption }}
      </caption>
      <thead>
        <tr>
          <th
            v-for="c in columns"
            :key="c.key"
            scope="col"
            :class="['ui-table-head', { 'ui-table-end': c.align === 'end' }]"
            :style="fixed && c.width ? { width: c.width } : undefined"
          >
            <span :class="{ 'visually-hidden': c.hideLabel }">{{ c.label }}</span>
          </th>
        </tr>
      </thead>
      <tbody
        v-for="(sec, n) in sections"
        :key="`${n}/${sec.key}`"
      >
        <tr
          v-if="group && sec.rows.length"
          class="ui-table-group"
        >
          <th
            :colspan="columns.length"
            scope="rowgroup"
            class="ui-table-group-cell"
          >
            <span class="ui-table-group-line">
              <button
                type="button"
                class="ui-table-fold"
                :aria-expanded="isOpen(sec.key)"
                :aria-label="t('common.fold', { name: labelOf(sec) })"
                @click="fold(sec.key)"
              >
                <AppIcon name="chevron" />
              </button>
              <span class="ui-table-group-body">
                <slot
                  name="group"
                  :row="sec.rows[0] as Row"
                  :rows="sec.rows"
                  :value="sec.key"
                >
                  {{ sec.key }}
                </slot>
              </span>
            </span>
          </th>
        </tr>
        <tr
          v-for="row in isOpen(sec.key) ? sec.rows : []"
          :key="rowKey(row)"
          :class="tone(row)"
        >
          <!-- [html-validate-disable-next element-permitted-content -- renders th for the first column and td for the others] -->
          <component
            :is="i === 0 ? 'th' : 'td'"
            v-for="(c, i) in columns"
            :key="c.key"
            :scope="i === 0 ? 'row' : undefined"
            :data-label="c.hideLabel ? undefined : c.label"
            :class="['ui-table-cell', { 'ui-table-end': c.align === 'end', mono: c.mono, 'ui-table-wrap': c.wrap, 'ui-table-action': c.action }]"
          >
            <span class="ui-table-value"><slot
              :name="`cell-${c.key}`"
              :row="row"
              :value="value(row, c.key)"
            >{{ value(row, c.key) ?? '–' }}</slot></span>
          </component>
        </tr>
        <tr
          v-if="rows.length === 0 && empty"
          class="ui-table-empty"
        >
          <td :colspan="columns.length">
            {{ empty }}
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
/* Positioned, so that absolutely positioned parts (hidden labels, the UTC tooltip of a time)
   stay inside the scroll area instead of widening the page. */
.ui-table-scroll {
  position: relative;
  overflow-x: auto;
}

.ui-table {
  width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  font-size: var(--text-md);
}

.ui-table-head {
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-line);
  background: var(--color-surface-sunken);
  color: var(--color-text-muted);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  text-align: left;
  white-space: nowrap;
}

.ui-table-cell {
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-line-soft);
  color: var(--color-text);
  font-weight: var(--weight-normal);
  text-align: left;
  white-space: nowrap;
  vertical-align: middle;
}

/* Fixed columns: a cell cannot grow, so a long value (a URL) breaks where it must. */
.ui-table-fixed {
  table-layout: fixed;
}

tbody tr:last-child .ui-table-cell {
  border-bottom: 0;
}

.ui-table-wrap {
  min-width: 12rem;
  white-space: normal;
  overflow-wrap: normal;
  word-break: normal;
}

.ui-table-fixed .ui-table-wrap {
  min-width: 0;
  overflow-wrap: break-word;
}

.ui-table-end {
  text-align: right;
}

.ui-table-action {
  width: 1%;
  text-align: right;
}

/* Blocks: the table stands on the colour of the page, each group in a frame of its own. A
   tbody can have no frame with round corners, so its outer cells draw it. */
.ui-table-blocks {
  padding: 0 var(--space-4) var(--space-4);
  background: var(--color-page);
}

.ui-table-blocks .ui-table-head {
  border-bottom: 0;
  background: transparent;
}

.ui-table-group-cell {
  padding: var(--space-2) var(--space-3) var(--space-2) var(--space-2);
  border: 1px solid var(--color-line-block);
  border-radius: var(--radius-lg) var(--radius-lg) 0 0;
  background: var(--color-navy-tint);
  color: var(--color-text);
  font-weight: var(--weight-normal);
  text-align: left;
  white-space: normal;
}

.ui-table-group:last-child .ui-table-group-cell {
  border-radius: var(--radius-lg);
}

.ui-table-group-line {
  display: flex;
  align-items: flex-start;
  gap: var(--space-1);
}

.ui-table-group-body {
  flex: 1 1 0;
  min-width: 0;
  align-self: center;
}

.ui-table-fold {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: var(--radius);
  background: transparent;
  color: var(--color-navy);
  cursor: pointer;
}

.ui-table-fold:hover {
  background: var(--color-navy-selected);
}

.ui-table-fold[aria-expanded='false'] .icon {
  transform: rotate(-90deg);
}

/* From 640 px on; on phones the tbody draws the frame. */
@media (min-width: 640px) {
  .ui-table-blocks .ui-table-cell {
    background: var(--color-surface);
  }

  .ui-table-blocks .ui-table-cell:first-child {
    border-left: 1px solid var(--color-line-block);
  }

  .ui-table-blocks .ui-table-cell:last-child {
    border-right: 1px solid var(--color-line-block);
  }

  .ui-table-blocks tbody tr:last-child .ui-table-cell {
    border-bottom: 1px solid var(--color-line-block);
  }

  .ui-table-blocks tbody tr:last-child .ui-table-cell:first-child {
    border-bottom-left-radius: var(--radius-lg);
  }

  .ui-table-blocks tbody tr:last-child .ui-table-cell:last-child {
    border-bottom-right-radius: var(--radius-lg);
  }

  /* The gap between two blocks. */
  .ui-table-blocks tbody + tbody::before {
    content: '';
    display: table-row;
    height: var(--space-4);
  }
}

.ui-table-row-warn {
  background: var(--color-amber-row);
}

.ui-table-row-error {
  background: var(--color-red-row);
}

.ui-table-blocks .ui-table-row-warn .ui-table-cell {
  background: var(--color-amber-row);
}

.ui-table-blocks .ui-table-row-error .ui-table-cell {
  background: var(--color-red-row);
}

.ui-table-empty td {
  padding: var(--space-4) var(--space-3);
  color: var(--color-text-muted);
  white-space: normal;
}

@media (pointer: coarse) {
  .ui-table-cell {
    padding-top: var(--space-3);
    padding-bottom: var(--space-3);
  }
}

/* Phones: one card per row, label beside value. */
@media (max-width: 639.98px) {
  thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  .ui-table,
  tbody,
  tr,
  .ui-table-cell {
    display: block;
  }

  tbody tr {
    padding: var(--space-2) var(--space-3);
    border-bottom: 1px solid var(--color-line);
  }

  tbody tr:last-child {
    border-bottom: 0;
  }

  /* Blocks: the tbody is a box of its own here and draws the frame. */
  .ui-table-blocks {
    padding: var(--space-3);
  }

  .ui-table-blocks tbody {
    overflow: hidden;
    border: 1px solid var(--color-line-block);
    border-radius: var(--radius-lg);
    background: var(--color-surface);
  }

  .ui-table-blocks tbody + tbody {
    margin-top: var(--space-4);
  }

  .ui-table-blocks tbody + tbody::before {
    content: none;
  }

  .ui-table-blocks .ui-table-group {
    padding: 0;
    border-bottom: 1px solid var(--color-line-block);
  }

  .ui-table-blocks .ui-table-group:last-child {
    border-bottom: 0;
  }

  .ui-table-blocks .ui-table-group-cell {
    display: block;
    border: 0;
    border-radius: 0;
  }

  .ui-table-cell {
    display: grid;
    grid-template-columns: minmax(6rem, 35%) minmax(0, 1fr);
    gap: var(--space-3);
    padding: var(--space-1) 0;
    border: 0;
    white-space: normal;
    overflow-wrap: anywhere;
    text-align: left;
  }

  .ui-table-cell[data-label]::before {
    content: attr(data-label);
    color: var(--color-text-muted);
    font-family: var(--font-sans);
    font-size: var(--text-sm);
  }

  .ui-table-cell:not([data-label]),
  .ui-table-cell:first-child {
    grid-template-columns: minmax(0, 1fr);
  }

  /* The first column names the row: the title of the card, without its label. */
  .ui-table-cell:first-child {
    padding-bottom: var(--space-2);
    font-weight: var(--weight-strong);
  }

  .ui-table-cell:first-child::before {
    content: none;
  }

  .ui-table-end {
    text-align: left;
  }

  /* The buttons of the row beside its title, the other values below over the whole width. */
  .ui-table-actions tbody tr:not(.ui-table-group) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    column-gap: var(--space-3);
    align-items: center;
  }

  .ui-table-actions td {
    grid-column: 1 / -1;
  }

  .ui-table-actions .ui-table-action {
    grid-column: 2;
    grid-row: 1;
    width: auto;
  }

  .ui-table-wrap {
    min-width: 0;
  }
}
</style>
